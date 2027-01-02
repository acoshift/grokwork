package bot

import (
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/grokbuild"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// Who follows a session also hears what happens to its pull requests after it went
// idle: the project-agent chats that work on it, its Grok Build agent, and its webhook.
//
// Each tracked pull request remembers what its followers know (TrackedPR.Told), and
// tellPREvents sends the difference. What changes while the session runs is not sent:
// the followers read it when the session goes idle, which they hear of anyway.

// The kinds of news. They are also the events of a webhook, and part of its contract.
const (
	prMerged           = "merged"
	prClosed           = "closed"
	prChecksPassed     = "checks_passed"
	prChecksFailed     = "checks_failed"
	prApproved         = "approved"
	prChangesRequested = "changes_requested"
	prConflict         = "conflict"
	prMergeFailed      = "merge_failed"
	prDeployed         = "deployed"
)

var prEventText = map[string]string{
	prMerged: "merged", prClosed: "closed without a merge", prChecksPassed: "checks passed", prChecksFailed: "checks failed",
	prApproved: "approved", prChangesRequested: "changes requested", prConflict: "conflicts with its base branch", prMergeFailed: "could not be merged",
}

// newHeadGrace is how long "passed" on a new commit is not believed: its checks do not
// all appear at once, and the first ones can pass before the last ones start.
const newHeadGrace = time.Minute

// PRNews is something that happened to a pull request.
type PRNews struct {
	Kind string
	Env  string // of prDeployed
}

func (n PRNews) text() string {
	if n.Kind == prDeployed {
		return "deployed to " + n.Env
	}
	return prEventText[n.Kind]
}

func newsText(news []PRNews) string {
	out := make([]string, len(news))
	for i, n := range news {
		out[i] = n.text()
	}
	return strings.Join(out, ", ")
}

// PRSignal is the state of a pull request, as far as it is known now.
type PRSignal struct {
	sessionstore.PRTold
	// Merging means that the merge queue has it, and deals with failing checks and
	// conflicts by itself.
	Merging bool
	// conflictKnown is false while GitHub calculates.
	conflictKnown bool
}

func (b *Bot) prSignal(project string, pr sessionstore.TrackedPR, now time.Time) PRSignal {
	pr.FillOwnerRepoFromURL()
	s := PRSignal{PRTold: sessionstore.PRTold{Seen: true, State: strings.ToUpper(strings.TrimSpace(pr.State)), SHA: pr.HeadSHA}}
	if ghpr.IsTerminal(s.State) {
		return s
	}
	s.State = "OPEN"
	server := b.serverChecks(checks.PR{Project: project, Owner: pr.Owner, Repo: pr.Repo, Number: pr.Number}, pr.HeadSHA)
	switch {
	case ghpr.ChecksFailing(pr.Checks) || server == ServerChecksFailed:
		s.Checks = "failed"
	case server != ServerChecksNone && server != ServerChecksPassed:
	case ghpr.ChecksReadyToMerge(pr.Checks) && (server == ServerChecksPassed || ghpr.ChecksAllGreen(pr.Checks)) &&
		(pr.HeadAt.IsZero() || now.Sub(pr.HeadAt) >= newHeadGrace):
		s.Checks = "passed"
	}
	if r := strings.ToUpper(strings.TrimSpace(pr.Review)); r == "APPROVED" || r == "CHANGES_REQUESTED" {
		s.Review = r
	}
	row := ShipPRRow{Project: project, GHOwner: pr.Owner, GHRepo: pr.Repo, Number: pr.Number, RawState: s.State, HeadSHA: pr.HeadSHA, BaseSHA: pr.BaseSHA}
	b.attachShipMergeStatus(&row)
	switch row.MergeState {
	case "", "calculating", "UNKNOWN":
	default:
		s.conflictKnown = true
		s.Conflict = row.MergeState == "DIRTY" || row.MergeState == "CONFLICTING"
	}
	if job, ok := b.MergeJobFor(pr.Owner, pr.Repo, pr.Number); ok {
		s.Merging = job.Active()
		if job.Status == MergeJobFailed {
			s.MergeFailed = job.StartedAt.UTC().Format(time.RFC3339Nano)
		}
	}
	return s
}

// PRSignalFor is prSignal for a pull request that some session tracks.
func (b *Bot) PRSignalFor(project, owner, repo string, number int) (PRSignal, bool) {
	pr, ok := b.trackedMergePR(project, owner, repo, number)
	if !ok {
		return PRSignal{}, false
	}
	return b.prSignal(project, pr, time.Now()), true
}

// Since returns what is new for somebody who knows told, and what they know then.
func (s PRSignal) Since(told sessionstore.PRTold) (news []PRNews, next sessionstore.PRTold) {
	add := func(kind string) { news = append(news, PRNews{Kind: kind}) }
	if s.State != "OPEN" {
		next = told
		next.Seen, next.State = true, s.State
		if told.State != s.State {
			add(map[bool]string{true: prMerged, false: prClosed}[s.State == "MERGED"])
		}
		return news, next
	}
	next = s.PRTold
	next.Deployed = told.Deployed
	if !s.conflictKnown {
		next.Conflict = told.Conflict
	}
	switch {
	case s.Merging:
		next.SHA, next.Checks, next.Conflict = told.SHA, told.Checks, told.Conflict
	case next.SHA == told.SHA && next.Checks == "":
		next.Checks = told.Checks // they run again, and only another result is news
	}
	if next.Checks != "" && (next.Checks != told.Checks || next.SHA != told.SHA) {
		add(map[bool]string{true: prChecksPassed, false: prChecksFailed}[next.Checks == "passed"])
	}
	if next.Review != "" && next.Review != told.Review {
		add(map[bool]string{true: prApproved, false: prChangesRequested}[next.Review == "APPROVED"])
	}
	if next.Conflict && !told.Conflict {
		add(prConflict)
	}
	if next.MergeFailed != "" && next.MergeFailed != told.MergeFailed {
		add(prMergeFailed)
	}
	return news, next
}

func followed(e sessionstore.Entry) bool {
	return (e.WakeAgentID != "" || e.WebhookURL != "" || len(e.AgentUnits) > 0) && !e.OwnerOnly()
}

// prNews is the news of one pull request of a session.
type prNews struct {
	pr   sessionstore.TrackedPR
	news []PRNews
}

func (n prNews) name() string { return fmt.Sprintf("%s/%s#%d", n.pr.Owner, n.pr.Repo, n.pr.Number) }

// tellPREvents tells the followers of every idle session what is new.
func (b *Bot) tellPREvents() {
	if b == nil || b.sessions == nil || b.stopping.Load() {
		return
	}
	b.KickNextSteps()
	var out []sessionNews
	b.prEventsMu.Lock()
	for _, l := range b.sessions.List() {
		if !followed(l.Entry) || b.threadBusy(l.ThreadID) {
			continue
		}
		if news := b.updateToldLocked(l.ThreadID, l.Entry); len(news) > 0 {
			out = append(out, sessionNews{l.ThreadID, l.Entry, news})
		}
	}
	b.prEventsMu.Unlock()
	b.sendNews(out)
}

type sessionNews struct {
	threadID string
	e        sessionstore.Entry
	all      []prNews
}

// sendNews tells the followers of each session. What several sessions have for one
// chat's agent shares a turn.
func (b *Bot) sendNews(list []sessionNews) {
	lines := map[string][]string{}
	for _, n := range list {
		b.tellFollowers(n.threadID, n.e, n.all, lines)
	}
	b.reportToChats(lines)
}

// notePRsSeen marks the pull requests of a session as known to its followers, who are
// reading it now.
func (b *Bot) notePRsSeen(threadID string) {
	if b == nil || b.sessions == nil || b.stopping.Load() && b.resumeEnabled() {
		return
	}
	b.prEventsMu.Lock()
	defer b.prEventsMu.Unlock()
	if e, ok := b.sessions.Get(threadID); ok && followed(e) {
		b.updateToldLocked(threadID, e)
	}
}

// updateToldLocked stores what the followers of a session know from now on, and returns
// what is new to them. It is stored before anything is sent, so a restart in between
// loses a message and never repeats one.
func (b *Bot) updateToldLocked(threadID string, e sessionstore.Entry) []prNews {
	e.NormalizePRs()
	now := time.Now()
	var out []prNews
	told := map[string]sessionstore.PRTold{}
	for _, pr := range e.PRs {
		pr.FillOwnerRepoFromURL()
		news, next := b.prSignal(e.Project, pr, now).Since(pr.Told)
		if next == pr.Told {
			continue
		}
		told[pr.PRKey()] = next
		if pr.Told.Seen && len(news) > 0 {
			out = append(out, prNews{pr, news})
		}
	}
	if len(told) == 0 || !b.storeTold(threadID, told) {
		return nil
	}
	return out
}

func (b *Bot) storeTold(threadID string, told map[string]sessionstore.PRTold) bool {
	if _, _, err := b.sessions.Patch(threadID, func(e *sessionstore.Entry) {
		for key, t := range told {
			e.PatchPR(key, func(p *sessionstore.TrackedPR) { p.Told = t })
		}
	}); err != nil {
		log.Printf("error: pr events thread=%s: %v", threadID, err)
		return false
	}
	return true
}

// TellDeployed tells the followers of the given pull requests that they are live in an
// environment, once for each.
func (b *Bot) TellDeployed(project, env string, prs []sessionstore.TrackedPR) {
	if b == nil || b.sessions == nil || env == "" || len(prs) == 0 {
		return
	}
	var tell []sessionNews
	b.prEventsMu.Lock()
	for _, l := range b.sessions.List() {
		if !followed(l.Entry) || !strings.EqualFold(l.Project, project) {
			continue
		}
		e := l.Entry
		e.NormalizePRs()
		told := map[string]sessionstore.PRTold{}
		var out []prNews
		for _, pr := range e.PRs {
			pr.FillOwnerRepoFromURL()
			envs := strings.Fields(pr.Told.Deployed)
			if slices.Contains(envs, env) || !slices.ContainsFunc(prs, func(d sessionstore.TrackedPR) bool { return prMatches(pr, d.Owner, d.Repo, d.Number) }) {
				continue
			}
			next := pr.Told
			next.Deployed = strings.Join(append(envs, env), " ")
			told[pr.PRKey()] = next
			out = append(out, prNews{pr, []PRNews{{Kind: prDeployed, Env: env}}})
		}
		if len(told) > 0 && b.storeTold(l.ThreadID, told) {
			tell = append(tell, sessionNews{l.ThreadID, e, out})
		}
	}
	b.prEventsMu.Unlock()
	b.sendNews(tell)
}

// FollowsPRs reports whether somebody would hear of a deploy in the project.
func (b *Bot) FollowsPRs(project string) bool {
	return b != nil && b.sessions != nil && slices.ContainsFunc(b.sessions.List(), func(l sessionstore.Listed) bool {
		return strings.EqualFold(l.Project, project) && followed(l.Entry) && l.HasAnyPR()
	})
}

// tellFollowers sends the news of one session. What it has for a chat's agent goes to
// lines.
func (b *Bot) tellFollowers(threadID string, e sessionstore.Entry, all []prNews, lines map[string][]string) {
	for _, chat := range e.AgentUnits {
		if !b.isProjectAgentUnit(chat) {
			continue
		}
		for _, n := range all {
			line, notice := prChatLines(n)
			b.appendChatNotice(chat, notice)
			lines[chat] = append(lines[chat], line)
		}
	}
	if e.WakeAgentID != "" && b.GrokBuildWakeAllowed(e.WakeActorID) && b.mayFollowSession(e, e.WakeActorID) {
		client := &grokbuild.Client{APIKey: b.CursorKeys().Key(e.WakeActorID), Endpoint: b.wakeEndpoint}
		text := prWakeText(threadID, e, all)
		b.drainWG.Go(func() { b.sendGrokBuildWake(client, threadID, e.WakeAgentID, text) })
	}
	b.sendPRWebhooks(threadID, e, all)
}

// prChatLines are the words for the agent, and the notice in the chat.
func prChatLines(n prNews) (line, notice string) {
	title := truncateRunes(strings.Join(strings.Fields(n.pr.Title), " "), agentTaskMaxTitle)
	line = fmt.Sprintf("Pull request %s: %s", n.name(), newsText(n.news))
	notice = fmt.Sprintf("Pull request [#%d](%s): %s", n.pr.Number, n.pr.PRKey(), escapeMarkdown(newsText(n.news)))
	if title != "" {
		line += fmt.Sprintf(". Its title: %q", title)
		notice += ", " + escapeMarkdown(title)
	}
	return line, notice
}

// prWakeText holds facts and never content, as grokBuildWakeText does.
func prWakeText(threadID string, e sessionstore.Entry, all []prNews) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Automatic message from grokwork: there is news about a session you follow.\n\nSession: %s\nProject: %s\n", threadID, e.Project)
	for _, n := range all {
		fmt.Fprintf(&sb, "Pull request %s: %s\n", n.name(), newsText(n.news))
	}
	sb.WriteString("\nRead it with pr_get on the grokwork MCP. If your user gave you a next step for this, take it. Otherwise tell them.")
	return sb.String()
}

// reportToChats gives the agent of each chat one turn for all its lines.
func (b *Bot) reportToChats(lines map[string][]string) {
	for chat, l := range lines {
		if err := b.startAgentReport(chat, strings.Join(l, "\n")); err != nil {
			log.Printf("warn: chat report thread=%s: %v", chat, err)
		}
	}
}

// TellAgentChat writes a notice in a project-agent chat and gives its agent a turn to
// report on it. line is for the agent.
func (b *Bot) TellAgentChat(chatID, line, notice string) {
	if b == nil || !b.isProjectAgentUnit(chatID) || b.stopping.Load() {
		return
	}
	b.appendChatNotice(chatID, notice)
	b.reportToChats(map[string][]string{chatID: {line}})
}

// FollowMerge tells a project-agent chat how the merge it asked for ends.
func (b *Bot) FollowMerge(owner, repo string, number int, chatID string) {
	if b == nil || !b.isProjectAgentUnit(chatID) {
		return
	}
	b.mergeJobsMu.Lock()
	rt, ok := b.mergeJobs[mergeRequestKey(owner, repo, number)]
	if !ok {
		b.mergeJobsMu.Unlock()
		return
	}
	job, active := rt.job, rt.job.Active()
	if active {
		rt.job.AgentUnit = chatID
	}
	b.mergeJobsMu.Unlock()
	if active {
		b.persistMergeJobs()
		return
	}
	job.AgentUnit = chatID // it ended before this call
	b.tellMergeAsker(job)
}

// tellMergeAsker is for the chat of a job that ended. A chat that follows a session of
// the pull request hears of it with the news of that session.
func (b *Bot) tellMergeAsker(job MergeJob) {
	if job.AgentUnit == "" || job.Status != MergeJobMerged && job.Status != MergeJobFailed {
		return
	}
	if slices.ContainsFunc(b.sessions.List(), func(l sessionstore.Listed) bool {
		return slices.Contains(l.AgentUnits, job.AgentUnit) && !b.threadBusy(l.ThreadID) && slices.ContainsFunc(l.PRs, func(pr sessionstore.TrackedPR) bool {
			return pr.Told.Seen && prMatches(pr, job.Owner, job.Repo, job.Number)
		})
	}) {
		return
	}
	kind := prMerged
	if job.Status == MergeJobFailed {
		kind = prMergeFailed
	}
	line, notice := prChatLines(prNews{
		pr:   sessionstore.TrackedPR{Owner: job.Owner, Repo: job.Repo, Number: job.Number, Title: job.Title, URL: job.URL},
		news: []PRNews{{Kind: kind}},
	})
	b.TellAgentChat(job.AgentUnit, line, notice)
}

// mergeEnded passes on the end of a merge job.
func (b *Bot) mergeEnded(key string) {
	b.mergeJobsMu.Lock()
	rt := b.mergeJobs[key]
	if rt == nil {
		b.mergeJobsMu.Unlock()
		return
	}
	job := rt.job
	b.mergeJobsMu.Unlock()
	b.tellMergeAsker(job)
	b.tellPREvents()
}
