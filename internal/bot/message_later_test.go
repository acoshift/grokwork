package bot

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/messages"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func stagedFile(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// filesOnDisk counts the files of all messages.
func filesOnDisk(t *testing.T, b *Bot) int {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(b.cfg.DataDir, "messages", "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	return len(files)
}

func TestMessageFilesReachOnlyItsPeople(t *testing.T) {
	b, _ := messageBot(t)
	d := draft(mAlice, mBob)
	d.Text, d.Files = "", []string{stagedFile(t, "shot.png", "png")} // no text is needed
	c, m := send(t, b, d)
	if len(m.Files) != 1 || m.Files[0].Name != "shot.png" || m.Files[0].Size != 3 {
		t.Fatalf("%+v", m)
	}
	if _, err := os.Stat(d.Files[0]); err != nil {
		t.Errorf("the caller's own file is gone: %v", err)
	}
	read := func(actor string) error {
		f, _, err := b.OpenMessageFile(c.ID, m.Files[0].ID, actor)
		if err == nil {
			f.Close()
		}
		return err
	}
	for actor, want := range map[string]error{mAlice: nil, mBob: nil, mCarol: ErrNoConversation, mOther: ErrNoConversation, mBoss: ErrNoConversation, "": ErrNoConversation} {
		if err := read(actor); err != want {
			t.Errorf("%q: %v", actor, err)
		}
	}
	// A file of another conversation is not in this one.
	d.Files = []string{stagedFile(t, "other.png", "x")}
	_, other := send(t, b, d)
	if _, _, err := b.OpenMessageFile(c.ID, other.Files[0].ID, mAlice); err != ErrNoConversation {
		t.Errorf("another conversation's file: %v", err)
	}
	b.cfg.Projects["app"] = withPeople(b.cfg.Projects["app"], mAlice)
	if err := read(mBob); err != ErrNoConversation {
		t.Errorf("after losing access: %v", err)
	}
	if items, _ := b.inbox.List(mBob); strings.Contains(items[0].Subject+items[0].Body, "shot") {
		t.Errorf("the notice has the name of the file: %+v", items[0])
	}
}

func TestAFailedSendLeavesNoFile(t *testing.T) {
	b, _ := messageBot(t)
	c, _ := send(t, b, draft(mAlice, mBob))
	file := []string{stagedFile(t, "a.txt", "x")}
	reply := MessageDraft{ConversationID: c.ID, From: Actor{ID: mAlice}, Text: "x", Files: file}
	refused := func(name string, d MessageDraft) {
		t.Helper()
		if _, _, err := b.SendMessage(t.Context(), d); err == nil {
			t.Errorf("%s: sent", name)
		}
		if n := filesOnDisk(t, b); n != 0 {
			t.Errorf("%s: %d files left", name, n)
		}
	}
	outside := reply
	outside.From = Actor{ID: mCarol}
	refused("somebody outside", outside)
	nobody := draft(mAlice, mOther)
	nobody.Files = file
	refused("to somebody outside the project", nobody)
	many := reply
	many.Files = slices.Repeat(file, messages.MaxFiles+1)
	refused("too many", many)
	gone := reply
	gone.Files = append(slices.Clone(file), filepath.Join(t.TempDir(), "gone"))
	refused("a file that cannot be read", gone)
	if err := b.sessions.Set("w_1", sessionstore.Entry{Project: "app", Goal: "Fees", OwnerID: mAlice}); err != nil {
		t.Fatal(err)
	}
	offerTo(t, b, "w_1", mAlice, mBob)
	refused("offered already", MessageDraft{Project: "app", From: Actor{ID: mAlice}, To: []string{mCarol}, SessionID: "w_1", HandOver: true, Files: file})
	if _, err := b.messages.Update(c.ID, func(c *messages.Conversation) error {
		for len(c.Messages) < messages.MaxMessages {
			if err := c.Add(messages.Message{ID: messages.NewID(), From: mBob}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	refused("full", reply)
}

func TestSearchMessages(t *testing.T) {
	b, _ := messageBot(t)
	file := draft(mAlice, mBob)
	file.Subject, file.Text, file.Files = "Report", "See the numbers", []string{stagedFile(t, "Revenue-Q4.pdf", "x")}
	first, _ := send(t, b, file)
	long := draft(mBob, mAlice, mCarol)
	long.Subject, long.Text = "Retry queue", strings.Repeat("before ", 60)+"the ÉCLAIR order "+strings.Repeat("after ", 60)
	second, _ := send(t, b, long)
	send(t, b, MessageDraft{ConversationID: second.ID, From: Actor{ID: mAlice}, Text: "fine"})
	hidden := draft(mBob, mCarol)
	hidden.Subject, hidden.Text = "Private eclair", "éclair revenue retry"
	send(t, b, hidden)
	shop := draft(mAlice, mOther)
	shop.Project, shop.Text = "shop", "éclair in the shop"
	third, _ := send(t, b, shop)
	if _, err := b.SetConversationArchived(first.ID, mAlice, true); err != nil {
		t.Fatal(err)
	}

	find := func(actor, project, q string) (ids []string, hits []MessageHit) {
		t.Helper()
		hits, err := b.SearchMessages(actor, project, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range hits {
			ids = append(ids, h.ID)
		}
		return ids, hits
	}
	for _, c := range []struct {
		actor, project, q string
		want              []string
	}{
		{mAlice, "", "éclair", []string{third.ID, second.ID}},
		{mAlice, "app", "éclair", []string{second.ID}},
		{mAlice, "", "ÉCLAIR  fine RETRY", []string{second.ID}}, // spread over messages
		{mAlice, "", "éclair revenue", nil},                     // never in one conversation of hers
		{mAlice, "", "q4.PDF numbers", []string{first.ID}},      // archived, and the name of a file
		{mAlice, "", "carol retry", []string{second.ID}},
		{mAlice, "", "alice", nil}, // she is in all of them
		{mBoss, "", "éclair", nil},
		{mOther, "", "éclair", []string{third.ID}},
	} {
		if got, _ := find(c.actor, c.project, c.q); !slices.Equal(got, c.want) {
			t.Errorf("%s in %q for %q: %v, want %v", c.actor, c.project, c.q, got, c.want)
		}
	}
	_, hits := find(mAlice, "app", "éclair")
	if h := hits[0]; h.At == nil || h.At.ID != second.Messages[0].ID || !strings.Contains(h.Text, "the ÉCLAIR order") || !strings.HasPrefix(h.Text, "…before") || !strings.HasSuffix(h.Text, "…") || len([]rune(h.Text)) > messageMatchLen+1 {
		t.Errorf("around the match: %+v", h)
	}
	if _, hits = find(mAlice, "", "q4.pdf"); hits[0].File != "Revenue-Q4.pdf" || hits[0].Text != "" {
		t.Errorf("a file: %+v", hits[0])
	}
	if _, hits = find(mAlice, "", "report"); hits[0].At != nil {
		t.Errorf("only the subject has it: %+v", hits[0])
	}
	for _, q := range []string{" ", strings.Repeat("x", maxMessageSearch+1)} {
		if _, err := b.SearchMessages(mAlice, "", q); err == nil {
			t.Errorf("searched for %q", q)
		}
	}
	b.cfg.Projects["app"] = withPeople(b.cfg.Projects["app"], mBob)
	if got, _ := find(mAlice, "", "éclair"); !slices.Equal(got, []string{third.ID}) {
		t.Errorf("after losing access: %v", got)
	}
}

// reminded are the subjects of what actor was reminded of.
func reminded(t *testing.T, b *Bot, actor string) (out []string) {
	t.Helper()
	items, err := b.inbox.List(actor)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range items {
		if strings.HasPrefix(i.Subject, "Nobody") {
			if i.Kind != inbox.KindMessage || i.Body != "" {
				t.Errorf("%+v", i)
			}
			out = append(out, i.Subject)
		}
	}
	return out
}

func TestReminder(t *testing.T) {
	b, sent := messageBot(t)
	day := func(n float64) time.Time { return time.Now().Add(time.Duration(n * float64(24*time.Hour))) }
	d := draft(mAlice, mBob, mCarol)
	d.RemindDays = 2
	c, _ := send(t, b, d)
	if r, ok := b.Reminder(c, mAlice); !ok || r.Sent || time.Until(r.At).Round(time.Hour) != 48*time.Hour {
		t.Fatalf("%+v %v", r, ok)
	}
	if _, ok := b.Reminder(c, mBob); ok {
		t.Error("Bob has it too")
	}
	if _, err := b.SetConversationArchived(c.ID, mAlice, true); err != nil {
		t.Fatal(err)
	}
	dms := len(sent())
	b.sendMessageReminders(day(1.9))
	if got := reminded(t, b, mAlice); got != nil {
		t.Fatalf("too early: %v", got)
	}
	// It fell due while the server was down, and one that restarts again tells it once.
	for range 2 {
		ms, err := messages.New(b.cfg.DataDir)
		if err != nil {
			t.Fatal(err)
		}
		b.messages = ms
		b.sendMessageReminders(day(5))
		b.sendMessageReminders(day(5))
	}
	if got := reminded(t, b, mAlice); !slices.Equal(got, []string{"Nobody has answered: Fees"}) {
		t.Fatalf("%v", got)
	}
	for _, id := range []string{mBob, mCarol} {
		if got := reminded(t, b, id); got != nil {
			t.Errorf("%s is told: %v", id, got)
		}
	}
	if len(sent()) != dms {
		t.Error("Discord is told")
	}
	c, _ = b.Conversation(c.ID, mAlice)
	if r, ok := b.Reminder(c, mAlice); !ok || !r.Sent || !c.Unread(mAlice) || c.Archived(mAlice) {
		t.Errorf("the conversation does not say it: %+v", c.State)
	}
	if _, err := b.SetConversationRead(c.ID, mAlice, true); err != nil {
		t.Fatal(err)
	}
	if items, _ := b.inbox.List(mAlice); b.inbox.UnreadCount(mAlice) != 0 {
		t.Errorf("opening it does not read the notice: %+v", items)
	}

	// Again, and then an answer of one of the two.
	if c, err := b.SetReminder(c.ID, mAlice, 1); err != nil || c.State[mAlice].Remind.Sent {
		t.Fatal(err, c.State)
	}
	send(t, b, MessageDraft{ConversationID: c.ID, From: Actor{ID: mCarol}, Text: "yes"})
	b.sendMessageReminders(day(9))
	if got := reminded(t, b, mAlice); len(got) != 1 {
		t.Errorf("told after an answer: %v", got)
	}
	if _, err := b.SetReminder(c.ID, mAlice, 1); err == nil {
		t.Error("set by somebody who did not write last")
	}
	if _, err := b.SetReminder(c.ID, mBoss, 1); err != ErrNoConversation {
		t.Errorf("set by somebody outside: %v", err)
	}

	// Writing more is no answer. Without a new choice, the reminder stays as it was.
	reply := MessageDraft{ConversationID: c.ID, From: Actor{ID: mAlice}, Text: "and?", RemindDays: 3}
	send(t, b, reply)
	reply.RemindDays = 0
	c, _ = send(t, b, reply)
	if r, ok := b.Reminder(c, mAlice); !ok || time.Until(r.At).Round(time.Hour) != 72*time.Hour {
		t.Errorf("after an own message: %+v", r)
	}
	if c, err := b.SetReminder(c.ID, mAlice, 0); err != nil || c.State[mAlice].Remind != (messages.Reminder{}) {
		t.Errorf("turned off: %v %+v", err, c.State)
	}
	for _, days := range []int{-1, maxRemindDays + 1} {
		if _, err := b.SetReminder(c.ID, mAlice, days); !errors.Is(err, errRemindDays) {
			t.Errorf("%d days: %v", days, err)
		}
		reply.RemindDays = days
		if _, _, err := b.SendMessage(t.Context(), reply); !errors.Is(err, errRemindDays) {
			t.Errorf("sent with %d days: %v", days, err)
		}
	}
}

func withPeople(p config.ProjectConfig, ids ...string) config.ProjectConfig {
	p.AllowedUserIDs = ids
	return p
}

func TestReminderWithoutAccess(t *testing.T) {
	b, _ := messageBot(t)
	d := draft(mAlice, mBob)
	d.RemindDays = 1
	c, _ := send(t, b, d)
	app := b.cfg.Projects["app"]
	b.cfg.Projects["app"] = withPeople(app, mBob)
	later := time.Now().Add(48 * time.Hour)
	b.sendMessageReminders(later)
	b.cfg.Projects["app"] = withPeople(app, mAlice, mBob)
	b.sendMessageReminders(later)
	c, _ = b.messages.Get(c.ID)
	if got := reminded(t, b, mAlice); got != nil || c.State[mAlice].Remind != (messages.Reminder{}) {
		t.Errorf("told=%v state=%+v", got, c.State)
	}
}

func TestReminderOfAnOffer(t *testing.T) {
	later := time.Now().Add(48 * time.Hour)
	for name, end := range map[string]func(t *testing.T, b *Bot, c messages.Conversation, m messages.Message){
		"open": nil,
		"accepted": func(t *testing.T, b *Bot, c messages.Conversation, m messages.Message) {
			if _, _, err := b.AnswerOffer(c.ID, m.ID, mBob, messages.Accepted, ""); err != nil {
				t.Fatal(err)
			}
		},
		"declined": func(t *testing.T, b *Bot, c messages.Conversation, m messages.Message) {
			if _, _, err := b.AnswerOffer(c.ID, m.ID, mBob, messages.Declined, "away"); err != nil {
				t.Fatal(err)
			}
		},
		"taken back": func(t *testing.T, b *Bot, c messages.Conversation, m messages.Message) {
			if _, _, err := b.AnswerOffer(c.ID, m.ID, mAlice, messages.Withdrawn, ""); err != nil {
				t.Fatal(err)
			}
		},
		"out of date": func(t *testing.T, b *Bot, c messages.Conversation, m messages.Message) {
			if err := b.HandOffSession("w_1", Actor{ID: mAlice}, Actor{ID: mCarol}); err != nil {
				t.Fatal(err)
			}
			if b.CanRemind(c, mAlice) {
				t.Error("can be reminded of an offer that is over")
			}
		},
		"out of date, after one more message": func(t *testing.T, b *Bot, c messages.Conversation, m messages.Message) {
			send(t, b, MessageDraft{ConversationID: c.ID, From: Actor{ID: mAlice}, Text: "it is urgent"})
			if err := b.HandOffSession("w_1", Actor{ID: mAlice}, Actor{ID: mCarol}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			b, _ := messageBot(t)
			if err := b.sessions.Set("w_1", sessionstore.Entry{Project: "app", Goal: "Fees", OwnerID: mAlice}); err != nil {
				t.Fatal(err)
			}
			c, m := send(t, b, MessageDraft{Project: "app", From: Actor{ID: mAlice}, To: []string{mBob}, SessionID: "w_1", Text: "please", HandOver: true, RemindDays: 1})
			if end != nil {
				end(t, b, c, m)
			}
			b.sendMessageReminders(later)
			if got := reminded(t, b, mAlice); (len(got) == 1) != (end == nil) {
				t.Errorf("told %v", got)
			}
			if end == nil {
				return
			}
			// What is written after the offer is over can wait for an answer of its own.
			send(t, b, MessageDraft{ConversationID: c.ID, From: Actor{ID: mAlice}, Text: "one more thing", RemindDays: 1})
			b.sendMessageReminders(later)
			if got := reminded(t, b, mAlice); len(got) != 1 {
				t.Errorf("a question after the offer: %v", got)
			}
		})
	}
}
