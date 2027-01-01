package bot

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/messages"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const (
	mAlice = "111111111111111111"
	mBob   = "222222222222222222"
	mCarol = "google:carol" // an operator, without Discord
	mView  = "444444444444444444"
	mOther = "555555555555555555" // on another project only
	mBoss  = "666666666666666666" // web admin
)

type sentDM struct{ to, text string }

func messageBot(t *testing.T) (*Bot, func() []sentDM) {
	t.Helper()
	b, _ := testAddressBot(t)
	b.cfg.WebPublicBaseURL = "https://gw.example"
	b.cfg.WebAuth = &config.WebAuthConfig{Enabled: true, AdminDiscordIDs: []string{mBoss}, MemberDiscordIDs: []string{mAlice, mBob, mCarol, mOther}, ViewerDiscordIDs: []string{mView}}
	app := b.cfg.Projects["app"]
	app.AllowedUserIDs = []string{mAlice, mBob, mCarol, mView}
	app.CapabilityByUser = map[string]string{mAlice: "builder", mBob: "builder", mCarol: "operator"}
	b.cfg.Projects["app"] = app
	b.cfg.Projects["shop"] = config.ProjectConfig{Path: t.TempDir(), AllowedUserIDs: []string{mAlice, mOther}}
	b.SetPersonNames(func(id string) string {
		return map[string]string{mAlice: "Alice", mBob: "Bob", mCarol: "Carol", mView: "Vic", mBoss: "Boss"}[id]
	})
	var mu sync.Mutex
	var sent []sentDM
	b.messageDM = func(to, text string) error {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, sentDM{to, text})
		return nil
	}
	return b, func() []sentDM {
		b.drainWG.Wait()
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(sent)
	}
}

func send(t *testing.T, b *Bot, d MessageDraft) (messages.Conversation, messages.Message) {
	t.Helper()
	c, m, err := b.SendMessage(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	return c, m
}

func draft(from string, to ...string) MessageDraft {
	return MessageDraft{Project: "app", From: Actor{ID: from}, To: to, Subject: "Fees", Text: "Secret text"}
}

func TestMessageReachesOnlyItsPeople(t *testing.T) {
	b, dms := messageBot(t)
	c, _ := send(t, b, draft(mAlice, mBob, "discord:"+mView, mBob, mAlice))
	if !slices.Equal(c.People, []string{mAlice, mBob, mView}) {
		t.Fatalf("people=%q", c.People)
	}
	for _, id := range []string{mCarol, mBoss, mOther, ""} { // the admin too
		if _, err := b.Conversation(c.ID, id); err != ErrNoConversation {
			t.Errorf("%q opened it: %v", id, err)
		}
		if got := b.Conversations(id, ""); len(got) != 0 {
			t.Errorf("%q is shown %d", id, len(got))
		}
		if _, err := b.SetConversationRead(c.ID, id, true); err == nil {
			t.Errorf("%q marked it", id)
		}
	}
	items, _ := b.inbox.List(mBob)
	if len(items) != 1 || items[0].Kind != inbox.KindMessage || items[0].Subject != "Alice: Fees" || items[0].Body != "" || items[0].URL != "/messages/"+c.ID {
		t.Fatalf("notice=%+v", items)
	}
	if got := dms(); len(got) != 2 || strings.Contains(fmt.Sprint(got), "Fees") || strings.Contains(fmt.Sprint(got), "Secret") || !strings.Contains(got[0].text, "https://gw.example/messages/"+c.ID) {
		t.Fatalf("discord=%+v", got)
	}
	if b.inbox.Count(mAlice) != 0 {
		t.Error("the author was told")
	}

	if _, err := b.SetConversationRead(c.ID, mBob, true); err != nil || b.inbox.UnreadCount(mBob) != 0 {
		t.Errorf("reading it leaves the notice unread: %v", err)
	}
	if err := b.messages.SetWantsDiscord(mBob, false); err != nil {
		t.Fatal(err)
	}
	send(t, b, MessageDraft{ConversationID: c.ID, From: Actor{ID: mAlice}, Text: "again"})
	if got := dms(); len(got) != 3 || got[2].to != mView {
		t.Errorf("discord after Bob turned it off: %+v", got)
	}
	if _, _, err := b.SendMessage(t.Context(), MessageDraft{ConversationID: c.ID, From: Actor{ID: mView}, Text: "x"}); err == nil {
		t.Error("a viewer answered")
	}

	// Without access to the project the conversation is gone, and back with it.
	app := b.cfg.Projects["app"]
	app.AllowedUserIDs = []string{mAlice, mView}
	b.cfg.Projects["app"] = app
	if _, err := b.Conversation(c.ID, mBob); err != ErrNoConversation {
		t.Errorf("Bob left the project and still reads: %v", err)
	}
	n := b.inbox.Count(mBob)
	send(t, b, MessageDraft{ConversationID: c.ID, From: Actor{ID: mAlice}, Text: "without Bob"})
	if b.inbox.Count(mBob) != n {
		t.Error("Bob is told of what he may not read")
	}
}

func TestMessageRefusals(t *testing.T) {
	b, _ := messageBot(t)
	for id, e := range map[string]sessionstore.Entry{
		"w_app":  {Project: "app", Goal: "Fees", OwnerID: mAlice},
		"w_shop": {Project: "shop", Goal: "Shop", OwnerID: mAlice},
		"w_chat": {Project: "app", OwnerID: mAlice, SessionKind: sessionstore.SessionKindProjectAgent},
	} {
		if err := b.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	for name, edit := range map[string]func(*MessageDraft){
		"nobody":              func(d *MessageDraft) { d.To = nil },
		"only oneself":        func(d *MessageDraft) { d.To = []string{mAlice} },
		"another project":     func(d *MessageDraft) { d.To = []string{mBob, mOther} },
		"no subject":          func(d *MessageDraft) { d.Subject = " \n" },
		"no text":             func(d *MessageDraft) { d.Text = "\n" },
		"long text":           func(d *MessageDraft) { d.Text = strings.Repeat("ก", messages.MaxText+1) },
		"from a viewer":       func(d *MessageDraft) { d.From.ID = mView },
		"from outside":        func(d *MessageDraft) { d.From.ID = mOther },
		"session elsewhere":   func(d *MessageDraft) { d.SessionID = "w_shop" },
		"a private chat":      func(d *MessageDraft) { d.SessionID = "w_chat" },
		"two links":           func(d *MessageDraft) { d.SessionID, d.CaseKey = "w_app", "APP-1" },
		"bad pull request":    func(d *MessageDraft) { d.PR = "12" },
		"repository unlisted": func(d *MessageDraft) { d.PR = "evil/repo#1" },
	} {
		d := draft(mAlice, mBob)
		edit(&d)
		if _, _, err := b.SendMessage(t.Context(), d); err == nil {
			t.Errorf("%s: sent", name)
		}
	}
	if n := len(b.messages.List(func(messages.Conversation) bool { return true })); n != 0 {
		t.Errorf("%d conversations were stored", n)
	}
	// The refusal says who there is, because nobody knows ids.
	d := draft(mAlice, "nobody")
	if _, _, err := b.SendMessage(t.Context(), d); err == nil || !strings.Contains(err.Error(), mBob+" (Bob)") {
		t.Errorf("err=%v", err)
	}
	c, _ := send(t, b, MessageDraft{Project: "app", From: Actor{ID: mAlice}, To: []string{mBob}, SessionID: "w_app", Text: "look"})
	if c.Subject != "Fees" || c.Link.SessionID != "w_app" {
		t.Errorf("%+v", c)
	}
}

func TestAgentMessageLimits(t *testing.T) {
	b, _ := messageBot(t)
	if err := b.sessions.Set("w_1", sessionstore.Entry{Project: "app", Goal: "Fees", OwnerID: mAlice}); err != nil {
		t.Fatal(err)
	}
	cred := agentauth.Cred{ID: "turn1", ThreadID: "w_1", Project: "app", ActorID: mAlice}
	ask := func() error {
		_, err := b.AgentSendMessage(t.Context(), cred, []string{mBob}, "s", "t", false)
		return err
	}
	if _, err := b.AgentSendMessage(t.Context(), cred, []string{mOther}, "s", "t", false); err == nil {
		t.Error("wrote to somebody outside the project")
	}
	for i := range agentMessagesTurn { // the refused one does not count
		if err := ask(); err != nil {
			t.Fatalf("message %d: %v", i+1, err)
		}
	}
	if err := ask(); err == nil || !strings.Contains(err.Error(), "one turn") {
		t.Errorf("over the limit of a turn: %v", err)
	}
	for turn := 2; turn <= agentMessagesHour/agentMessagesTurn; turn++ {
		cred.ID = fmt.Sprint("turn", turn)
		for range agentMessagesTurn {
			if err := ask(); err != nil {
				t.Fatal(err)
			}
		}
	}
	cred.ID = "last"
	if err := ask(); err == nil || !strings.Contains(err.Error(), "last hour") {
		t.Errorf("over the limit of an hour: %v", err)
	}
	send(t, b, draft(mAlice, mBob)) // the person is not limited by it

	m := b.Conversations(mAlice, "")[1].Messages[0]
	if m.From != mAlice || m.Via != messages.BySessionAgent || m.SessionID != "w_1" {
		t.Errorf("not marked as an agent's: %+v", m)
	}
	var many []string
	for i := range agentMessagePeople + 1 {
		many = append(many, fmt.Sprint("google:p", i))
	}
	app := b.cfg.Projects["app"]
	app.AllowedUserIDs = append(app.AllowedUserIDs, many...)
	b.cfg.Projects["app"] = app
	d := draft(mBob, many...)
	d.Via = messages.ByProjectAgent
	if _, _, err := b.SendMessage(t.Context(), d); err == nil {
		t.Error("an agent wrote to too many people")
	}
	d.Via = messages.ByPerson
	c, _ := send(t, b, d)
	if _, _, err := b.SendMessage(t.Context(), MessageDraft{ConversationID: c.ID, From: Actor{ID: mBob}, Text: "x", Via: messages.ByProjectAgent}); err == nil {
		t.Error("an agent answered too many people")
	}
}

// A run that nobody asked for, or that reads what strangers wrote, cannot write to people.
func TestWhichRunsCanWriteToPeople(t *testing.T) {
	b, _ := messageBot(t)
	for _, c := range []struct {
		name  string
		actor Actor
		entry sessionstore.Entry
		want  bool
	}{
		{"a person", Actor{ID: mAlice}, sessionstore.Entry{}, true},
		{"a person on the user MCP", Actor{ID: mAlice, Via: ViaMCP}, sessionstore.Entry{}, true},
		{"an imported pull request", Actor{ID: mAlice}, sessionstore.Entry{SessionKind: sessionstore.SessionKindImportedPR}, true},
		{"a schedule", Actor{ID: mAlice, Via: ViaSchedule}, sessionstore.Entry{}, false},
		{"the error watch", Actor{ID: mAlice, Via: ViaErrorWatch}, sessionstore.Entry{}, false},
		{"the merge queue", Actor{ID: mAlice, Via: ViaMergeQueue}, sessionstore.Entry{}, false},
		{"a CI fix", Actor{ID: "0"}, sessionstore.Entry{}, false},
		{"a review", Actor{ID: mAlice}, sessionstore.Entry{SessionKind: sessionstore.SessionKindPRReview}, false},
		{"a question on a pull request", Actor{ID: mAlice}, sessionstore.Entry{SessionKind: sessionstore.SessionKindPRAsk}, false},
		{"files only", Actor{ID: mAlice}, sessionstore.Entry{FilesOnly: true}, false},
		{"a viewer", Actor{ID: mView}, sessionstore.Entry{}, false},
	} {
		c.entry.Project = "app"
		if err := b.sessions.Set("w_x", c.entry); err != nil {
			t.Fatal(err)
		}
		_, tok, ok := b.prepareAgentMCP("w_x", "app", c.actor.ID, grokrun.AgentClaude, RunPolicy{Mode: ModeFix, Unattended: !c.actor.asked()})
		if !ok {
			t.Fatalf("%s: no tools", c.name)
		}
		cred, err := b.agent.Auth.Verify(tok)
		if err != nil {
			t.Fatal(err)
		}
		if cred.Caps.MessageSend != c.want {
			t.Errorf("%s: can write=%v", c.name, cred.Caps.MessageSend)
		}
		if _, err := b.agent.API.SendMessage(t.Context(), tok, []string{mBob}, "s", "t", false); (err == nil) != c.want {
			t.Errorf("%s: err=%v", c.name, err)
		}
	}
}

func offerTo(t *testing.T, b *Bot, session, from, to string) (messages.Conversation, messages.Message) {
	t.Helper()
	return send(t, b, MessageDraft{Project: "app", From: Actor{ID: from}, To: []string{to}, SessionID: session, Text: "please", HandOver: true})
}

func TestHandOver(t *testing.T) {
	b, _ := messageBot(t)
	set := func(e sessionstore.Entry) {
		t.Helper()
		e.Project, e.Goal = "app", "Fees"
		if err := b.sessions.Set("w_1", e); err != nil {
			t.Fatal(err)
		}
	}
	entry := func() sessionstore.Entry { e, _ := b.sessions.Get("w_1"); return e }
	set(sessionstore.Entry{OwnerID: mAlice})
	c, m := offerTo(t, b, "w_1", mAlice, mBob)
	if entry().OwnerID != mAlice || b.OfferState(m) != OfferOpen {
		t.Fatal("it moved before the answer")
	}
	if _, _, err := b.SendMessage(t.Context(), MessageDraft{Project: "app", From: Actor{ID: mAlice}, To: []string{mCarol}, SessionID: "w_1", Text: "x", HandOver: true}); err == nil {
		t.Error("offered to two people")
	}
	if _, _, err := b.AnswerOffer(c.ID, m.ID, mAlice, messages.Accepted, ""); err == nil {
		t.Error("the person who offered it accepted")
	}
	if _, _, err := b.AnswerOffer(c.ID, m.ID, mBob, messages.Withdrawn, ""); err == nil {
		t.Error("somebody else took it back")
	}
	c, _, err := b.AnswerOffer(c.ID, m.ID, mBob, messages.Accepted, "")
	if err != nil {
		t.Fatal(err)
	}
	if e := entry(); e.OwnerID != mBob || e.OwnerName != "Bob" || !e.IsCoOwner(mAlice) {
		t.Errorf("owner=%q co=%q", e.OwnerID, e.CoOwnerIDs)
	}
	if b.OfferState(c.Messages[0]) != string(messages.Accepted) || c.Messages[1].Event != messages.Accepted {
		t.Errorf("%+v", c.Messages)
	}
	if items, _ := b.inbox.List(mAlice); len(items) != 1 || items[0].Subject != "Bob accepted: Fees" {
		t.Errorf("Alice is not told: %+v", items)
	}
	if _, _, err := b.AnswerOffer(c.ID, m.ID, mBob, messages.Declined, ""); err == nil {
		t.Error("answered twice")
	}

	// Declined, with a reason.
	c, m = offerTo(t, b, "w_1", mBob, mAlice)
	if c, _, err = b.AnswerOffer(c.ID, m.ID, mAlice, messages.Declined, "I am away"); err != nil || entry().OwnerID != mBob || c.Messages[1].Text != "I am away" {
		t.Errorf("declined: %v owner=%s", err, entry().OwnerID)
	}
	// Taken back.
	c, m = offerTo(t, b, "w_1", mBob, mAlice)
	if _, _, err := b.AnswerOffer(c.ID, m.ID, mBob, messages.Withdrawn, ""); err != nil {
		t.Error(err)
	}
	if _, _, err := b.AnswerOffer(c.ID, m.ID, mAlice, messages.Accepted, ""); err != errOfferOver {
		t.Errorf("accepted after it was taken back: %v", err)
	}
	// Somebody else took the session over in the meantime.
	c, m = offerTo(t, b, "w_1", mBob, mAlice)
	if err := b.HandOffSession("w_1", Actor{ID: mBob}, Actor{ID: mCarol}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.AnswerOffer(c.ID, m.ID, mAlice, messages.Accepted, ""); err != errOfferOver || entry().OwnerID != mCarol {
		t.Errorf("out of date: %v owner=%s", err, entry().OwnerID)
	}
	// Bob lost access, and a viewer cannot take work.
	set(sessionstore.Entry{OwnerID: mAlice})
	c, m = offerTo(t, b, "w_1", mAlice, mBob)
	b.cfg.WebAuth.MemberDiscordIDs, b.cfg.WebAuth.ViewerDiscordIDs = []string{mAlice, mCarol}, []string{mView, mBob}
	if _, _, err := b.AnswerOffer(c.ID, m.ID, mBob, messages.Accepted, ""); err == nil || entry().OwnerID != mAlice {
		t.Errorf("a viewer took it over: %v", err)
	}
	// Not theirs to give, nobody who can only read, and nothing that is closed.
	for name, c := range map[string]struct {
		from, to string
		e        sessionstore.Entry
	}{
		"not the owner": {mCarol, mAlice, sessionstore.Entry{OwnerID: mAlice}},
		"to a viewer":   {mAlice, mView, sessionstore.Entry{OwnerID: mAlice}},
		"abandoned":     {mAlice, mCarol, sessionstore.Entry{OwnerID: mAlice, Label: sessionstore.LabelAbandoned}},
	} {
		set(c.e)
		if _, _, err := b.SendMessage(t.Context(), MessageDraft{Project: "app", From: Actor{ID: c.from}, To: []string{c.to}, SessionID: "w_1", Text: "x", HandOver: true}); err == nil {
			t.Errorf("%s: offered", name)
		}
	}
}

func TestHandOverOfACase(t *testing.T) {
	b, _ := messageBot(t)
	entry := func() sessionstore.Entry { e, _ := b.sessions.Get("w_c"); return e }
	// Carol in support owns the case, and Alice fixes it.
	if err := b.sessions.Set("w_c", sessionstore.Entry{Project: "app", Mode: "case", Phase: sessionstore.PhaseFixing, CaseKey: "APP-1", CustomerTitle: "Wrong fee", OwnerID: mCarol, EngineerID: mAlice}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.SendMessage(t.Context(), MessageDraft{Project: "app", From: Actor{ID: mAlice}, To: []string{mBoss, mBob}, SessionID: "w_c", Text: "x", HandOver: true}); err == nil {
		t.Error("offered to two people at once")
	}
	c, m := offerTo(t, b, "w_c", mAlice, mBob)
	if c.Subject != "APP-1 Wrong fee" || !m.Offer.AsEngineer {
		t.Errorf("%q %+v", c.Subject, m.Offer)
	}
	if _, _, err := b.AnswerOffer(c.ID, m.ID, mBob, messages.Accepted, ""); err != nil {
		t.Fatal(err)
	}
	if e := entry(); e.EngineerID != mBob || e.EngineerName != "Bob" || e.OwnerID != mCarol || !e.CanControl(mBob) {
		t.Errorf("engineer=%s owner=%s", e.EngineerID, e.OwnerID)
	}
	// The owner hands over the case, and its engineer stays.
	c, m = offerTo(t, b, "w_c", mCarol, mAlice)
	if _, _, err := b.AnswerOffer(c.ID, m.ID, mAlice, messages.Accepted, ""); err != nil {
		t.Fatal(err)
	}
	if e := entry(); e.OwnerID != mAlice || e.EngineerID != mBob {
		t.Errorf("engineer=%s owner=%s", e.EngineerID, e.OwnerID)
	}
}

// Two answers at once: the session changes hands once, or not at all.
func TestHandOverRace(t *testing.T) {
	b, _ := messageBot(t)
	for i := range 20 {
		id := fmt.Sprint("w_", i)
		if err := b.sessions.Set(id, sessionstore.Entry{Project: "app", Goal: "x", OwnerID: mAlice}); err != nil {
			t.Fatal(err)
		}
		c, m := offerTo(t, b, id, mAlice, mBob)
		var wg sync.WaitGroup
		var errs [2]error
		wg.Go(func() { _, _, errs[0] = b.AnswerOffer(c.ID, m.ID, mBob, messages.Accepted, "") })
		wg.Go(func() { _, _, errs[1] = b.AnswerOffer(c.ID, m.ID, mAlice, messages.Withdrawn, "") })
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("both or neither worked: %v", errs)
		}
		e, _ := b.sessions.Get(id)
		if (e.OwnerID == mBob) != (errs[0] == nil) {
			t.Fatalf("owner=%s errs=%v", e.OwnerID, errs)
		}
	}
}
