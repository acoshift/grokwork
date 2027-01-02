package bot

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/agentapi"
	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/messages"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// Messages between people (internal/messages). Every conversation belongs to a project,
// and everybody in it needs access to that project, asked again on every call.
//
// An agent writes in the name of the person whose message started its turn. It reads
// text that strangers wrote, which may ask it to send something, so what limits it is
// here and not in its prompt.

const (
	agentMessagePeople = 5  // in one message
	agentMessagesTurn  = 5  // in one turn
	agentMessagesHour  = 30 // of one person, by all agents
)

// ErrNoConversation is also the answer for one that the caller is not in.
var ErrNoConversation = errors.New("conversation not found")

// Messages is the store (nil if it could not be opened).
func (b *Bot) Messages() *messages.Store {
	if b == nil {
		return nil
	}
	return b.messages
}

// SetPersonNames installs how an account is called. Only the web server knows.
func (b *Bot) SetPersonNames(name func(actorID string) string) { b.personNames = name }

// PersonName is how an account is called, or its id.
func (b *Bot) PersonName(actorID string) string {
	if b.personNames != nil {
		if name := strings.Join(strings.Fields(b.personNames(actorID)), " "); name != "" {
			return name
		}
	}
	return actorID
}

// MayReadMessages reports whether an account may take part in a project's messages.
func (b *Bot) MayReadMessages(project, actorID string) bool {
	role, ok := b.cfg.ResolveWebRoleForConfig(actorID)
	return ok && actorID != "" && b.cfg.WebAuthEnabled() && b.cfg.CanAccessProject(project, actorID, role)
}

// MayWriteMessages also needs the web role member.
func (b *Bot) MayWriteMessages(project, actorID string) bool {
	role, _ := b.cfg.ResolveWebRoleForConfig(actorID)
	return config.RoleAtLeast(role, config.WebRoleMember) && b.MayReadMessages(project, actorID)
}

// Person is somebody who can get a message about a project.
type Person struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// CanAnswer is false for a viewer, who can only read.
	CanAnswer bool `json:"canAnswer"`
}

// MessagePeople lists who can get a message about project, by name.
func (b *Bot) MessagePeople(project string) []Person {
	var out []Person
	for _, id := range slices.Concat(b.cfg.ProjectActorIDs(project), b.cfg.WebAuthAdminIDs()) {
		id = wireActorID(b.canonicalActorID(id))
		if !b.MayReadMessages(project, id) || slices.ContainsFunc(out, func(p Person) bool { return p.ID == id }) {
			continue
		}
		out = append(out, Person{ID: id, Name: b.PersonName(id), CanAnswer: b.MayWriteMessages(project, id)})
	}
	slices.SortFunc(out, func(x, y Person) int {
		return cmp.Or(cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)), cmp.Compare(x.ID, y.ID))
	})
	return out
}

// wireActorID is the form that accounts have everywhere: a Discord id without a prefix.
func wireActorID(id string) string {
	id = strings.TrimSpace(id)
	if config.IsDiscordActor(id) {
		return config.ActorSubject(id)
	}
	return id
}

// MessageDraft is a message to send: a reply when ConversationID is set, else the first
// one of a new conversation.
type MessageDraft struct {
	ConversationID string

	Project string
	To      []string
	Subject string
	// At most one of these says what it is about.
	SessionID, CaseKey, PR, Issue string
	// HandOver offers the session or case to the one person in To.
	HandOver bool

	Text string
	// Files are staged files. They are copied, and stay with the caller.
	Files []string
	// RemindDays is after how many days From is told that nobody has answered (0 for no
	// reminder, and then one that waits already stays).
	RemindDays int
	From       Actor
	Via        messages.Via
	// ViaSession is the session whose agent wrote it.
	ViaSession string
}

func cleanMessageText(text string, files int) (string, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	switch n := len([]rune(text)); {
	case n == 0 && files == 0:
		return "", errors.New("write a message")
	case n > messages.MaxText:
		return "", fmt.Errorf("the message is too long: %d characters is the limit", messages.MaxText)
	}
	return text, nil
}

// SendMessage stores a message and then tells the others.
func (b *Bot) SendMessage(ctx context.Context, d MessageDraft) (messages.Conversation, messages.Message, error) {
	none := func(err error) (messages.Conversation, messages.Message, error) {
		return messages.Conversation{}, messages.Message{}, err
	}
	text, err := cleanMessageText(d.Text, len(d.Files))
	switch {
	case err != nil:
		return none(err)
	case len(d.Files) > messages.MaxFiles:
		return none(fmt.Errorf("a message can have at most %d files", messages.MaxFiles))
	case d.RemindDays < 0 || d.RemindDays > maxRemindDays:
		return none(errRemindDays)
	}
	m := messages.Message{ID: messages.NewID(), At: time.Now().UTC(), From: d.From.ID, Text: text, Via: d.Via, SessionID: d.ViaSession}
	var c messages.Conversation
	if d.ConversationID != "" {
		c, m, err = b.reply(d, m)
	} else {
		c, m, err = b.startConversation(ctx, d, m)
	}
	if err != nil {
		return none(err)
	}
	b.tellMessage(c, m)
	return c, m, nil
}

func (b *Bot) reply(d MessageDraft, m messages.Message) (messages.Conversation, messages.Message, error) {
	none := func(err error) (messages.Conversation, messages.Message, error) {
		return messages.Conversation{}, m, err
	}
	if d.HandOver || len(d.To) > 0 {
		return none(errors.New("a reply goes to everyone in the conversation: leave out the people, or start a new one"))
	}
	if err := b.agentMessageRoom(d); err != nil {
		return none(err)
	}
	may := func(c *messages.Conversation) error {
		switch {
		case d.Project != "" && !strings.EqualFold(c.Project, d.Project):
			return ErrNoConversation
		case !b.MayWriteMessages(c.Project, d.From.ID):
			return errors.New("your role can read messages, but not write them")
		case d.Via != messages.ByPerson && len(c.People)-1 > agentMessagePeople:
			return fmt.Errorf("an agent can write to at most %d people: ask the person to answer here", agentMessagePeople)
		}
		return nil
	}
	// Files take a while to store, so not while the store is locked. Somebody who may not
	// write here leaves none.
	c, err := b.Conversation(d.ConversationID, d.From.ID)
	if err == nil {
		err = may(&c)
	}
	if err != nil {
		return none(err)
	}
	files, discard, err := b.messages.SaveFiles(c.ID, d.Files)
	if err != nil {
		return none(err)
	}
	m.Files = files
	c, err = b.changeConversation(c.ID, d.From.ID, func(c *messages.Conversation) error {
		if err := may(c); err != nil {
			return err
		}
		if err := c.Add(m); err != nil {
			return err
		}
		if d.RemindDays > 0 {
			c.SetReminder(d.From.ID, b.newReminder(*c, d.From.ID, d.RemindDays))
		}
		return nil
	})
	if err != nil {
		discard()
	}
	return c, m, err
}

func (b *Bot) startConversation(ctx context.Context, d MessageDraft, m messages.Message) (messages.Conversation, messages.Message, error) {
	none := func(err error) (messages.Conversation, messages.Message, error) {
		return messages.Conversation{}, m, err
	}
	if !b.MayWriteMessages(d.Project, d.From.ID) {
		return none(errors.New("your role on this project cannot write messages"))
	}
	link, e, err := b.messageLink(ctx, d)
	if err != nil {
		return none(err)
	}
	subject := strings.Join(strings.Fields(d.Subject), " ")
	if subject == "" && link.SessionID != "" {
		subject = truncateRunes(sessionSubject(e), 120)
	}
	switch {
	case subject == "":
		return none(errors.New("give the message a subject"))
	case len([]rune(subject)) > messages.MaxSubject:
		return none(fmt.Errorf("the subject is too long: %d characters is the limit", messages.MaxSubject))
	}
	people := []string{d.From.ID}
	for _, id := range d.To {
		if id = wireActorID(b.canonicalActorID(strings.TrimSpace(id))); id == "" || slices.Contains(people, id) {
			continue
		}
		if !b.MayReadMessages(d.Project, id) {
			return none(b.notInProject(d.Project, id))
		}
		people = append(people, id)
	}
	most := messages.MaxPeople
	if d.Via != messages.ByPerson {
		most = agentMessagePeople
	}
	switch n := len(people) - 1; {
	case n == 0:
		return none(errors.New("choose somebody else to write to"))
	case n > most:
		return none(fmt.Errorf("a message can go to at most %d people", most))
	case d.HandOver && n != 1:
		return none(errors.New("hand over to one person"))
	}
	if d.HandOver {
		if m.Offer, err = b.newOffer(link.SessionID, e, d.Project, d.From.ID, people[1]); err != nil {
			return none(err)
		}
	}
	if err := b.agentMessageRoom(d); err != nil {
		return none(err)
	}
	c := messages.Conversation{ID: messages.NewID(), Project: b.projectName(d.Project), Subject: subject, People: people, Link: link}
	files, discard, err := b.messages.SaveFiles(c.ID, d.Files)
	if err != nil {
		return none(err)
	}
	m.Files = files
	if err := c.Add(m); err != nil {
		discard()
		return none(err)
	}
	if d.RemindDays > 0 {
		c.SetReminder(d.From.ID, b.newReminder(c, d.From.ID, d.RemindDays))
	}
	err = b.messages.Create(c, func(all map[string]messages.Conversation) error {
		if m.Offer == nil {
			return nil
		}
		for _, other := range all {
			for _, x := range other.Messages {
				if x.Offer != nil && x.Offer.SessionID == m.Offer.SessionID && b.OfferState(x) == OfferOpen {
					return errors.New("this is offered to somebody already: take that offer back first")
				}
			}
		}
		return nil
	})
	if err != nil {
		discard()
	}
	return c, m, err
}

// projectName is project as it is written in the settings.
func (b *Bot) projectName(project string) string {
	for _, name := range b.cfg.ProjectNames() {
		if strings.EqualFold(name, project) {
			return name
		}
	}
	return project
}

func (b *Bot) notInProject(project, id string) error {
	var people []string
	for _, p := range b.MessagePeople(project) {
		people = append(people, fmt.Sprintf("%s (%s)", p.ID, p.Name))
	}
	return fmt.Errorf("%q is nobody on this project. Use the id of one of: %s", truncateRunes(id, 80), strings.Join(people, ", "))
}

// agentMessageRoom is the limit on everything that the agents of one person send.
func (b *Bot) agentMessageRoom(d MessageDraft) error {
	if d.Via == messages.ByPerson {
		return nil
	}
	since, n := time.Now().Add(-time.Hour), 0
	b.messages.List(func(c messages.Conversation) bool {
		for _, m := range c.Messages {
			if m.From == d.From.ID && m.Via != messages.ByPerson && m.At.After(since) {
				n++
			}
		}
		return false
	})
	if n >= agentMessagesHour {
		return fmt.Errorf("agents sent %d messages for this person in the last hour, which is the limit", n)
	}
	return nil
}

// agentMessageTurn counts what an agent sends in one turn.
type agentMessageTurn struct {
	cred string
	n    int
}

// TakeAgentMessage takes one of a turn's messages. Give it back when nothing was sent.
func (b *Bot) TakeAgentMessage(cred agentauth.Cred) (giveBack func(), err error) {
	b.agentMessagesMu.Lock()
	defer b.agentMessagesMu.Unlock()
	t := b.agentMessageTurns[cred.ThreadID]
	if t.cred != cred.ID {
		t = agentMessageTurn{cred: cred.ID}
	}
	if t.n >= agentMessagesTurn {
		return nil, fmt.Errorf("at most %d messages in one turn: tell the person what you would still send", agentMessagesTurn)
	}
	t.n++
	if b.agentMessageTurns == nil {
		b.agentMessageTurns = map[string]agentMessageTurn{}
	}
	b.agentMessageTurns[cred.ThreadID] = t
	return func() {
		b.agentMessagesMu.Lock()
		defer b.agentMessagesMu.Unlock()
		if t := b.agentMessageTurns[cred.ThreadID]; t.cred == cred.ID && t.n > 0 {
			t.n--
			b.agentMessageTurns[cred.ThreadID] = t
		}
	}, nil
}

var repoNumberRe = regexp.MustCompile(`^([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)#([1-9][0-9]{0,9})$`)

// SplitRepoNumber reads owner/repo#number.
func SplitRepoNumber(s string) (owner, repo string, number int, ok bool) {
	p := repoNumberRe.FindStringSubmatch(strings.TrimSpace(s))
	if p == nil {
		return "", "", 0, false
	}
	n, err := strconv.Atoi(p[3])
	return p[1], p[2], n, err == nil
}

// messageLink checks what a new conversation is about. Everybody on the project may see
// it, so a private chat cannot be linked, and neither can anything of another project.
func (b *Bot) messageLink(ctx context.Context, d MessageDraft) (messages.Link, sessionstore.Entry, error) {
	var none sessionstore.Entry
	given := slices.DeleteFunc([]string{d.SessionID, d.CaseKey, d.PR, d.Issue}, func(s string) bool { return strings.TrimSpace(s) == "" })
	if len(given) > 1 {
		return messages.Link{}, none, errors.New("link one thing: a session, a case, a pull request, or an issue")
	}
	if len(given) == 0 {
		if d.HandOver {
			return messages.Link{}, none, errors.New("name the session or case to hand over")
		}
		return messages.Link{}, none, nil
	}
	if ref := strings.TrimSpace(d.PR + d.Issue); ref != "" {
		owner, repo, n, ok := SplitRepoNumber(ref)
		if !ok || d.HandOver {
			return messages.Link{}, none, errors.New("name a pull request or issue as owner/repo#12")
		}
		at, err := b.agentGitHubRepo(ctx, d.Project, owner, repo)
		if err != nil {
			return messages.Link{}, none, err
		}
		ref = fmt.Sprintf("%s/%s#%d", at.Owner, at.Repo, n)
		link := messages.Link{Title: b.trackedTitle(d.PR != "", at.Owner, at.Repo, n)}
		if d.PR != "" {
			link.PR = ref
		} else {
			link.Issue = ref
		}
		return link, none, nil
	}
	id, e, ok := strings.TrimSpace(d.SessionID), none, false
	if id != "" {
		e, ok = b.sessions.Get(id)
	} else {
		id, e, ok = b.FindCaseByKey(d.CaseKey)
	}
	if !ok || e.OwnerOnly() || !strings.EqualFold(e.Project, d.Project) {
		return messages.Link{}, none, errors.New("no such session or case in this project")
	}
	return messages.Link{SessionID: id}, e, nil
}

// trackedTitle is the title of a pull request or issue that some session works on.
func (b *Bot) trackedTitle(pr bool, owner, repo string, n int) string {
	same := func(o, r string, x int) bool {
		return x == n && strings.EqualFold(o, owner) && strings.EqualFold(r, repo)
	}
	for _, l := range b.sessions.List() {
		if pr {
			for _, p := range l.PRs {
				if same(p.Owner, p.Repo, p.Number) && p.Title != "" {
					return p.Title
				}
			}
			continue
		}
		for _, i := range l.Issues {
			if same(i.Owner, i.Repo, i.Number) && i.Title != "" {
				return i.Title
			}
		}
	}
	return ""
}

// sessionSubject names a session or case for people.
func sessionSubject(e sessionstore.Entry) string {
	title := strings.Join(strings.Fields(cmp.Or(e.CustomerTitle, e.Goal)), " ")
	return strings.TrimSpace(cmp.Or(e.CaseKey+" "+title, "Session"))
}

// Conversation returns one that actorID is in, and may still see.
func (b *Bot) Conversation(id, actorID string) (messages.Conversation, error) {
	c, err := b.messages.Get(id)
	switch {
	case errors.Is(err, messages.ErrUnreadable):
		return messages.Conversation{}, err
	case err != nil || !c.Has(actorID) || !b.MayReadMessages(c.Project, actorID):
		return messages.Conversation{}, ErrNoConversation
	}
	return c, nil
}

// OpenMessageFile opens a file of a conversation that actorID is in, and may still see.
func (b *Bot) OpenMessageFile(id, fileID, actorID string) (*os.File, messages.File, error) {
	c, err := b.Conversation(id, actorID)
	if err != nil {
		return nil, messages.File{}, err
	}
	for _, m := range c.Messages {
		for _, f := range m.Files {
			if f.ID != fileID {
				continue
			}
			file, err := b.messages.OpenFile(c.ID, f.ID)
			if err != nil {
				log.Printf("error: messages: %v", err)
				return nil, f, ErrNoConversation
			}
			return file, f, nil
		}
	}
	return nil, messages.File{}, ErrNoConversation
}

// changeConversation is Conversation and a change in one step.
func (b *Bot) changeConversation(id, actorID string, change func(*messages.Conversation) error) (messages.Conversation, error) {
	c, err := b.messages.Update(id, func(c *messages.Conversation) error {
		if !c.Has(actorID) || !b.MayReadMessages(c.Project, actorID) {
			return ErrNoConversation
		}
		return change(c)
	})
	if errors.Is(err, messages.ErrNotFound) {
		err = ErrNoConversation
	}
	return c, err
}

// Conversations lists the ones of actorID, newest first. Project narrows it.
func (b *Bot) Conversations(actorID, project string) []messages.Conversation {
	may := map[string]bool{}
	return b.messages.List(func(c messages.Conversation) bool {
		if !c.Has(actorID) || project != "" && !strings.EqualFold(c.Project, project) {
			return false
		}
		ok, known := may[c.Project]
		if !known {
			ok = b.MayReadMessages(c.Project, actorID)
			may[c.Project] = ok
		}
		return ok
	})
}

// SetConversationRead and SetConversationArchived change only what actorID sees.
func (b *Bot) SetConversationRead(id, actorID string, read bool) (messages.Conversation, error) {
	c, err := b.Conversation(id, actorID)
	if err != nil {
		return c, err
	}
	if c.Unread(actorID) == read {
		c, err = b.changeConversation(id, actorID, func(c *messages.Conversation) error {
			c.SetRead(actorID, read)
			return nil
		})
	}
	if err == nil && read && b.inbox != nil {
		if err := b.inbox.MarkLinkRead(actorID, inbox.KindMessage, messagePath(id)); err != nil {
			log.Printf("warn: messages: mark the notice read: %v", err)
		}
	}
	return c, err
}

func (b *Bot) SetConversationArchived(id, actorID string, on bool) (messages.Conversation, error) {
	return b.changeConversation(id, actorID, func(c *messages.Conversation) error {
		c.SetArchived(actorID, on)
		return nil
	})
}

func messagePath(id string) string { return "/messages/" + id }

// tellMessage tells everybody but the author. The message is stored already, so nothing
// here can lose it. The notice has the subject and never the text, because it is also
// shown on a lock screen.
func (b *Bot) tellMessage(c messages.Conversation, m messages.Message) {
	who := b.PersonName(m.From)
	head := who + ": "
	switch {
	case m.Event != "":
		head = who + " " + map[messages.Event]string{messages.Accepted: "accepted", messages.Declined: "declined", messages.Withdrawn: "took back"}[m.Event] + ": "
	case m.Offer != nil:
		head = who + " wants to hand over: "
	}
	for _, id := range c.People {
		if id == m.From || !b.MayReadMessages(c.Project, id) {
			continue
		}
		if err := b.QueueInbox(id, inbox.KindMessage, truncateRunes(head+c.Subject, 200), "", messagePath(c.ID), "", c.Project); err != nil {
			log.Printf("warn: messages: notice: %v", err)
		}
		if b.messages.WantsDiscord(id) {
			b.tellMessageOnDiscord(id, who, c.ID)
		}
	}
}

// CanMessageOnDiscord reports whether the account has a Discord login to write to.
func (b *Bot) CanMessageOnDiscord(actorID string) bool {
	if !b.cfg.DiscordEnabled() && b.messageDM == nil {
		return false
	}
	_, ok := b.discordDMTarget(actorID)
	return ok
}

// tellMessageOnDiscord names only the sender: Discord is another company's server.
func (b *Bot) tellMessageOnDiscord(actorID, who, conversationID string) {
	to, ok := b.discordDMTarget(actorID)
	if !ok {
		return
	}
	dm := b.messageDM
	if dm == nil {
		s := b.Discord()
		if s == nil {
			return
		}
		dm = discordDMSend(s)
	}
	text := "**" + escapeMarkdown(who) + "** sent you a message in Grok Work."
	if base := strings.TrimRight(b.cfg.WebPublicBaseURLValue(), "/"); base != "" {
		text += "\n" + base + messagePath(conversationID)
	}
	b.drainWG.Go(func() {
		if err := dm(to, text); err != nil {
			log.Printf("warn: messages: discord: %v", err)
		}
	})
}

// --- the tools of a session's agent (agentapi.MessageHost) ---

// AgentPeople lists who the agent of a session may write to.
func (b *Bot) AgentPeople(cred agentauth.Cred) []agentapi.PersonRow {
	out := []agentapi.PersonRow{}
	for _, p := range b.MessagePeople(cred.Project) {
		if p.ID != cred.ActorID {
			out = append(out, agentapi.PersonRow{ID: p.ID, Name: p.Name})
		}
	}
	return out
}

// AgentSendMessage sends in the name of the person whose message started the turn. The
// conversation is about the agent's own session.
func (b *Bot) AgentSendMessage(ctx context.Context, cred agentauth.Cred, to []string, subject, text string, handOver bool) (string, error) {
	giveBack, err := b.TakeAgentMessage(cred)
	if err != nil {
		return "", err
	}
	c, _, err := b.SendMessage(ctx, MessageDraft{
		Project: cred.Project, To: to, Subject: subject, Text: text, SessionID: cred.ThreadID, HandOver: handOver,
		From: Actor{ID: cred.ActorID}, Via: messages.BySessionAgent, ViaSession: cred.ThreadID,
	})
	if err != nil {
		giveBack()
		return "", err
	}
	return c.ID, nil
}
