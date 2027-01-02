package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// live domain event names. webapp/src/lib/live.ts listens for them.
const (
	sseEventDashboard = "dashboard"
	sseEventShip      = "ship"
	sseEventCases     = "cases"
	sseEventHistory   = "history"
	sseEventWorktrees = "worktrees"
	sseEventConfig    = "config"
	sseEventDeploy    = "deploy"
	sseEventInbox     = "inbox"
	sseEventMemory    = "memory"
	sseEventMessages  = "messages"
	sseEventSchedules = "schedules"
	sseEventChecks    = "checks"
	sseEventChats     = "chats"
)

// liveRevs are content fingerprints for each live domain.
// Empty string means "unknown / not computed".
type liveRevs struct {
	Dashboard string `json:"dashboard"`
	Ship      string `json:"ship"`
	Cases     string `json:"cases"`
	History   string `json:"history"`
	Worktrees string `json:"worktrees"`
	Config    string `json:"config"`
	Deploy    string `json:"deploy"`
	Inbox     string `json:"inbox,omitempty"`
	Memory    string `json:"memory"`
	Messages  string `json:"messages"`
	Schedules string `json:"schedules"`
	Checks    string `json:"checks"`
	Chats     string `json:"chats,omitempty"`
}

// viewerID is the account behind this connection, or "".
func (s *Server) viewerID(r *http.Request) string {
	if r == nil || s == nil || s.bot == nil {
		return ""
	}
	if s.cfg != nil && !s.cfg.WebAuthEnabled() {
		return ""
	}
	sess := sessionFromContext(r.Context())
	if sess == nil {
		sess = s.sessionFromRequest(r)
	}
	if sess == nil {
		return ""
	}
	return strings.TrimSpace(sess.DiscordUserID)
}

// fpChats moves when this viewer has read one of their project-agent chats, on
// whatever device. New messages are in the history fingerprint. Like fpInbox it is
// not for everyone: with the history one, each open page would read again. It answers
// from what computeLiveRevs found last.
func (s *Server) fpChats(r *http.Request) string {
	id := s.viewerID(r)
	s.liveMu.Lock()
	defer s.liveMu.Unlock()
	return hashFingerprint(s.liveCache.chats[id])
}

// chatReadMarks writes down by owner how far each chat has been read.
func (s *Server) chatReadMarks() map[string]string {
	marks := map[string]string{}
	for _, e := range s.sessions.List() {
		if e.IsProjectAgent() && e.AgentRead != nil {
			marks[strings.TrimSpace(e.OwnerID)] += fmt.Sprintf("%s=%d\n", e.ThreadID, *e.AgentRead)
		}
	}
	return marks
}

// fpInbox is this connection's inbox fingerprint. computeLiveRevs stays
// host-wide; stuffing a per-viewer value in there would make
// TestLiveRevsStableAndChange compare two users' feeds.
func (s *Server) fpInbox(r *http.Request) string {
	id := s.viewerID(r)
	if id == "" {
		return ""
	}
	store := s.bot.Inbox()
	if store == nil {
		return ""
	}
	cur := store.ReadCursor(id)
	return hashFingerprint(fmt.Sprintf("%d:%d:%v", store.LastSeq(id), cur.Through, cur.Read))
}

func hashFingerprint(parts ...string) string {
	h := sha256.New()
	for i, p := range parts {
		if i > 0 {
			h.Write([]byte{0})
		}
		h.Write([]byte(p))
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// liveTextFingerprint is a compact rev input for streaming assistant text.
func liveTextFingerprint(text string) string {
	n := len(text)
	if n == 0 {
		return "0"
	}
	// Tail sample catches appends even when length is briefly stable across encodings.
	start := n - 64
	if start < 0 {
		start = 0
	}
	return fmt.Sprintf("%d:%s", n, hashFingerprint(text[start:]))
}

// liveRevCache is the last host-wide domain fingerprint set. Dashboard/config/
// deploy are cheap and always refreshed; the rest are reused until a store
// generation, busy-set, SLA deadline, idle-duration bucket, or merge-status
// cache revision moves.
type liveRevCache struct {
	have       bool
	revs       liveRevs
	sessionRev uint64
	historyRev uint64
	mergeRev   uint64
	jobRev     uint64
	quickRev   uint64
	overlapRev uint64
	stepRev    uint64
	wtRev      uint64
	busyKey    string
	wtBucket   int64
	casesUntil time.Time
	chats      map[string]string // by account
}

func (s *Server) computeLiveRevs() liveRevs {
	now := time.Now()
	var sessionRev, historyRev uint64
	if s.sessions != nil {
		sessionRev = s.sessions.Rev()
	}
	if s.history != nil {
		historyRev = s.history.Rev()
	}
	busyKey := ""
	var mergeRev, jobRev, quickRev uint64
	if s.bot != nil {
		quickRev = s.bot.QuickReviewRev()
		busyKey = s.bot.LiveBusyKey()
		mergeRev = s.bot.MergeStatusRev()
		jobRev = s.bot.MergeJobRev()
	}
	wtBucket := now.Unix() / 60
	overlapRev := s.bot.OverlapRev()
	stepRev := s.bot.NextSteps().Rev()
	wtRev := s.bot.WorktreeFactsRev()

	s.liveMu.Lock()
	defer s.liveMu.Unlock()

	revs := liveRevs{
		Dashboard: s.fpDashboard(),
		Config:    s.fpConfig(),
		Deploy:    s.fpDeploys(),
		Memory:    s.fpMemory(),
		Messages:  hashFingerprint(strconv.FormatInt(s.bot.Messages().Rev(), 10)),
		Schedules: hashFingerprint(strconv.FormatUint(s.bot.Schedules().Rev(), 10)),
		Checks:    hashFingerprint(strconv.FormatUint(s.bot.PRChecks().Store().Rev(), 10)),
	}
	if s.liveCache.have &&
		s.liveCache.sessionRev == sessionRev &&
		s.liveCache.historyRev == historyRev &&
		s.liveCache.mergeRev == mergeRev &&
		s.liveCache.jobRev == jobRev &&
		s.liveCache.quickRev == quickRev &&
		s.liveCache.overlapRev == overlapRev &&
		s.liveCache.stepRev == stepRev &&
		s.liveCache.wtRev == wtRev &&
		s.liveCache.busyKey == busyKey &&
		s.liveCache.wtBucket == wtBucket &&
		now.Before(s.liveCache.casesUntil) {
		revs.Ship = s.liveCache.revs.Ship
		revs.Cases = s.liveCache.revs.Cases
		revs.History = s.liveCache.revs.History
		revs.Worktrees = s.liveCache.revs.Worktrees
		return revs
	}

	cases, casesUntil := s.fpCases()
	revs.Ship = s.fpShip()
	revs.Cases = cases
	revs.History = hashFingerprint(s.fpHistory(), strconv.FormatUint(overlapRev, 10), strconv.FormatUint(stepRev, 10))
	revs.Worktrees = s.fpWorktrees()
	s.liveCache = liveRevCache{
		have:       true,
		revs:       revs,
		sessionRev: sessionRev,
		historyRev: historyRev,
		mergeRev:   mergeRev,
		jobRev:     jobRev,
		quickRev:   quickRev,
		overlapRev: overlapRev,
		stepRev:    stepRev,
		wtRev:      wtRev,
		busyKey:    busyKey,
		wtBucket:   wtBucket,
		casesUntil: casesUntil,
		chats:      s.chatReadMarks(),
	}
	return revs
}

// fpDeploys folds the engine's monotonic revision in with the active count.
//
// The rev is load-bearing: a lane claimed, run and released inside one 2s tick
// produces an identical RAM-derived fingerprint before and after, so a passive
// viewer's board would never refresh for that deploy.
func (s *Server) fpDeploys() string {
	if s.deploys == nil {
		return ""
	}
	return hashFingerprint(fmt.Sprintf("rev=%d active=%d", s.deploys.Rev(), s.deploys.ActiveCount()))
}

// fpMemory reads one counter, so an idle tick opens no file.
func (s *Server) fpMemory() string {
	return hashFingerprint(strconv.FormatInt(s.bot.Memory().Rev(), 10))
}

func (s *Server) fpDashboard() string {
	snap := s.bot.StatusSnapshot()
	var b strings.Builder
	fmt.Fprintf(&b, "a=%d q=%d s=%d p=%d empty=%d\n",
		snap.ActiveCount, snap.QueuedTotal, snap.SessionCount,
		snap.ProjectCount, snap.EmptyMemberProjects)
	for _, r := range snap.ActiveRuns {
		// Elapsed is recomputed each snapshot — include it so the UI ticks while runs are active.
		// LiveText/activity drive session-detail streaming; fingerprint length + a short tail hash
		// so the domain rev moves as the reply grows without hashing multi-100k bodies.
		liveFP := liveTextFingerprint(r.LiveText)
		fmt.Fprintf(&b, "%s|%s|%s|%d|%s|%s|%s",
			r.ThreadID, r.Project, r.Elapsed, r.QueueLen, r.Activity, r.Phases, liveFP)
		for _, a := range r.Artifacts {
			fmt.Fprintf(&b, "|a|%s", a.Name)
		}
		b.WriteByte('\n')
	}
	return hashFingerprint(b.String())
}

func (s *Server) fpShip() string {
	// Unfiltered board fingerprint: any PR/session/run state change notifies ship listeners.
	// Clients apply their own project/state filters when they fetch.
	board := s.bot.ListShipBoard("", "all")
	var b strings.Builder
	mergeRev := uint64(0)
	jobRev := uint64(0)
	if s.bot != nil {
		mergeRev = s.bot.MergeStatusRev()
		jobRev = s.bot.MergeJobRev()
	}
	fmt.Fprintf(&b, "total=%d open=%d draft=%d fail=%d chg=%d appr=%d m=%d c=%d merge=%d job=%d quick=%d\n",
		board.Total, board.Open, board.Draft, board.ChecksFailing,
		board.ChangesRequested, board.Approved, board.Merged, board.Closed, mergeRev, jobRev, s.bot.QuickReviewRev())
	for _, r := range board.Rows {
		created := ""
		if !r.CreatedAt.IsZero() {
			created = r.CreatedAt.UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(&b, "%s|%d|%s|%s|%s|%s|%v|%v|%d|%s|%s|%s\n",
			r.ThreadID, r.Number, r.State, r.Checks, r.Review, r.Label,
			r.Running, r.ChecksFailing, r.Queue, r.UpdatedAt, created, r.MergeState)
	}
	return hashFingerprint(b.String())
}

func (s *Server) fpCases() (string, time.Time) {
	// Unfiltered board fingerprint: any case change notifies cases listeners.
	// Clients apply their own project/phase/severity filters when they fetch.
	board := s.bot.ListCaseBoard("", "", "", "all")
	var b strings.Builder
	fmt.Fprintf(&b, "total=%d open=%d closed=%d\n", board.Total, board.OpenTotal, board.Closed)
	for _, g := range board.Groups {
		for _, r := range g.Rows {
			// SLA standing rides along even though nothing wrote it: a case
			// crossing its deadline changes no stored byte, so without this the
			// badge would only appear on the next navigation or store write.
			fmt.Fprintf(&b, "%s|%s|%s|%s|%s|%v|%d|%s|%s|%s|%v|%v|%v\n",
				r.ThreadID, r.Project, r.Phase, r.Severity, r.Title,
				r.Running, r.Queue, r.UpdatedAt, r.PRState, r.Resolution, r.PRChecksFailing,
				r.SLABreached, r.SLAHeld)
		}
	}
	return hashFingerprint(b.String()), nextSLARecompute(board, time.Now())
}

// nextSLARecompute is when an unbreached, running SLA clock will next change
// standing. With no such clock the cases fingerprint is stable until a store
// write, so the idle SSE tick can skip the board walk until then.
func nextSLARecompute(board bot.CaseBoard, now time.Time) time.Time {
	var soonest time.Duration
	found := false
	for _, g := range board.Groups {
		for _, r := range g.Rows {
			for _, c := range []bot.SLAClock{r.SLA.FirstResponse, r.SLA.Resolution} {
				if !c.Active || c.Stopped || c.Held || c.Breached {
					continue
				}
				rem := c.Remaining()
				if rem <= 0 {
					continue
				}
				if !found || rem < soonest {
					soonest = rem
					found = true
				}
			}
		}
	}
	if !found {
		return now.Add(24 * time.Hour)
	}
	return now.Add(soonest)
}

func (s *Server) fpHistory() string {
	threads, err := s.history.List()
	if err != nil {
		return hashFingerprint("err", err.Error())
	}
	var sessions []sessionstore.Listed
	if s.sessions != nil {
		sessions = s.sessions.List()
	}
	threads = mergeSessionRows(threads, sessions)
	// Running is the idle/busy edge. history.Append lands before refreshPR /
	// postCompletion / finishRun, and Patch does not stamp UpdatedAt, so a
	// TurnCount-only fingerprint fires too early (or not again) and the
	// session page keeps stale Work unit / completion / case chrome.
	annotateSessionRunning(threads, s.bot)
	var b strings.Builder
	for _, t := range threads {
		// Goal is patched without stamping UpdatedAt (title summarize, /goal).
		// The session page listens on history, so omitting it would leave
		// the generated title invisible until the next navigation.
		fmt.Fprintf(&b, "%s|%s|%d|%s|%s|%s|%s|%v\n",
			t.ThreadID, t.Project, t.TurnCount, t.UpdatedAt, t.LastUser, t.LastStatus, t.Goal, t.Running)
	}
	appendSessionLiveChrome(&b, sessions)
	return hashFingerprint(b.String())
}

// appendSessionLiveChrome folds the session-detail record region into the
// history fingerprint: Work unit (label, PRs, issues, branch), case dossier,
// last verify. None of these stamp UpdatedAt (Patch never invents it).
func appendSessionLiveChrome(b *strings.Builder, sessions []sessionstore.Listed) {
	for _, se := range sessions {
		e := se.Entry
		e.NormalizePRs()
		fmt.Fprintf(b, "s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s",
			se.ThreadID, e.EffectiveLabel(), e.Mode, e.CasePhase(), e.Resolution, e.ResolutionNote,
			e.WorktreeBranch, e.OwnerName, e.CustomerTitle, e.CustomerUpdate)
		for _, id := range e.AgentUnits {
			fmt.Fprintf(b, "|a|%s", id)
		}
		for _, key := range e.RelatedCases {
			fmt.Fprintf(b, "|r|%s", key)
		}
		for _, pr := range e.PRs {
			fmt.Fprintf(b, "|p|%d|%s|%s|%v", pr.Number, pr.State, pr.Title, pr.IsDraft)
		}
		for _, iss := range e.Issues {
			fmt.Fprintf(b, "|i|%s|%s", iss.DisplayRef(), iss.EffectiveKeyword())
		}
		if e.ShipBlocked != "" {
			fmt.Fprintf(b, "|sb|%s", e.ShipBlocked)
		}
		for _, f := range e.SecretFinds {
			fmt.Fprintf(b, "|sf|%s|%s|%s", f.Name, f.File, f.Commit)
		}
		if e.LastVerify != nil {
			fmt.Fprintf(b, "|v|%s|%v|%s", e.LastVerify.At, e.LastVerify.OK, e.LastVerify.Name)
		}
		if e.Dossier != nil {
			fmt.Fprintf(b, "|d|%s|%s", e.Dossier.UpdatedAt, e.Dossier.Summary)
			for _, a := range e.Dossier.NextActions {
				fmt.Fprintf(b, "|n|%s", a)
			}
		}
		for _, q := range e.OpenQuestions {
			status := strings.TrimSpace(q.Status)
			if status == "" {
				status = "open"
			}
			fmt.Fprintf(b, "|q|%s|%s", q.ID, status)
		}
		b.WriteByte('\n')
	}
}

func (s *Server) fpWorktrees() string {
	list := s.bot.ListWorktrees()
	var b strings.Builder
	fmt.Fprintf(&b, "ttl=%d n=%d\n", s.cfg.WorktreeIdleTTLDaysValue(), len(list))
	for _, w := range list {
		fmt.Fprintf(&b, "%s|%s|%s|%s|%s|%v|%v|%v|%v|%s|%s\n",
			w.ThreadID, w.Project, w.Branch, w.LastActiveAt, w.IdleFor,
			w.Busy, w.OnDisk, w.HasSession, w.IdlePastTTL, known(w.SizeBytes), known(w.Unsaved))
	}
	return hashFingerprint(b.String())
}

func known[T any](v *T) string {
	if v == nil {
		return "?"
	}
	return fmt.Sprint(*v)
}

func (s *Server) fpConfig() string {
	snap := s.cfg.Snapshot()
	var b strings.Builder
	fmt.Fprintf(&b, "ttl=%d af=%v max=%d riskyDef=%v turns=%d timeoutMs=%d\n",
		snap.WorktreeIdleTTLDays, snap.AutoFixCI, snap.AutoFixCIMax, snap.RiskyPathUseDefault,
		snap.MaxTurns, snap.TimeoutMs)
	fmt.Fprintf(&b, "%s\n", s.repoJobs.fingerprint())
	// Who sees whose picture depends on the members below, so both are one event.
	fmt.Fprintf(&b, "pictures=%d\n", s.avatars.rev.Load())
	fmt.Fprintf(&b, "deployPath=%q\n", s.cfg.DeployPathValue())
	if s.bot != nil {
		fmt.Fprintf(&b, "quotas=%d\n", s.bot.ProjectQuotaRev())
	}
	fmt.Fprintf(&b, "models=%q off=%q\n", s.cfg.ModelNames(), s.cfg.DisabledModelNames())
	fmt.Fprintf(&b, "risky=%s\n", snap.RiskyPathGlobsText)
	fmt.Fprintf(&b, "invite=%s|%s\n", snap.ClientID, snap.InviteURL)
	for _, p := range snap.Projects {
		// MemberIDs is a deduped union of direct members and every team's members,
		// so it is not sufficient on its own: moving someone from one team to
		// another leaves the union byte-identical, and the Access tab — which
		// renders per-team rosters, and is the audit surface for adminProject now
		// that the Discord mod bypass is gone — would keep showing the old
		// assignment to every other viewer. Each team therefore contributes its own
		// member list, not just its key/label/template.
		fmt.Fprintf(&b, "p|%s|%s|%v\n", p.Name, p.Path, p.MemberIDs)
		if usd := p.SpendLimit.MonthlyUSD; usd != nil {
			fmt.Fprintf(&b, "spend|%g|%s\n", *usd, p.SpendLimit.AtLimit)
		}
		for _, t := range p.Teams {
			fmt.Fprintf(&b, "t|%s|%s|%s|%s|%v\n", p.Name, t.Key, t.Label, t.Capabilities, t.Members)
		}
	}
	for _, c := range snap.Channels {
		fmt.Fprintf(&b, "c|%s|%s\n", c.ChannelID, c.Project)
	}
	return hashFingerprint(b.String())
}

// sseEvent is a domain change notification for the web app.
type sseEvent struct {
	Domain string `json:"domain"`
	Rev    string `json:"rev,omitempty"`
	// Revs is set on the initial hello event so mid-session reconnects can
	// refresh only domains that changed while the socket was down.
	Revs *liveRevs `json:"revs,omitempty"`
	// StatusSnapshot is included on the initial "message" event for tests/compat.
	*bot.StatusSnapshot
	Tick int64 `json:"tick,omitempty"`
}

// sse streams domain change events. Clients listen by domain name and only
// fetch the data that depends on it.
//
// First event is unnamed ("message") hello: StatusSnapshot + full liveRevs.
// The browser keeps last-seen revs; on reconnect it compares and re-fetches
// only changed domains (webapp/src/lib/live.ts). Later ticks emit only domains whose
// fingerprint changed since this connection's baseline.
func (s *Server) sse(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	writeEvent := func(event string, payload any) bool {
		raw, err := json.Marshal(payload)
		if err != nil {
			log.Printf("web sse marshal: %v", err)
			return false
		}
		if event != "" {
			if _, err := fmt.Fprintf(w, "event: %s\n", event); err != nil {
				return false
			}
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", raw); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	// Immediate hello so clients and tests do not wait on the ticker.
	// Include full revs for reconnect catch-up (client compares to last seen).
	// StatusSnapshot is ACL-filtered so members do not learn other projects' runs.
	prev := s.computeLiveRevs()
	prev.Inbox, prev.Chats = s.fpInbox(r), s.fpChats(r)
	snap := s.statusVisibleHTTP(r)
	if !writeEvent("", sseEvent{
		Domain:         "hello",
		Revs:           &prev,
		StatusSnapshot: &snap,
		Tick:           1,
	}) {
		return
	}

	var tick int64 = 1

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			tick++
			curr := s.computeLiveRevs()
			curr.Inbox, curr.Chats = s.fpInbox(r), s.fpChats(r)
			type pair struct {
				name string
				rev  string
				prev string
			}
			for _, p := range []pair{
				{sseEventDashboard, curr.Dashboard, prev.Dashboard},
				{sseEventShip, curr.Ship, prev.Ship},
				{sseEventCases, curr.Cases, prev.Cases},
				{sseEventHistory, curr.History, prev.History},
				{sseEventWorktrees, curr.Worktrees, prev.Worktrees},
				{sseEventConfig, curr.Config, prev.Config},
				{sseEventDeploy, curr.Deploy, prev.Deploy},
				{sseEventInbox, curr.Inbox, prev.Inbox},
				{sseEventMemory, curr.Memory, prev.Memory},
				{sseEventMessages, curr.Messages, prev.Messages},
				{sseEventSchedules, curr.Schedules, prev.Schedules},
				{sseEventChecks, curr.Checks, prev.Checks},
				{sseEventChats, curr.Chats, prev.Chats},
			} {
				if p.rev == p.prev {
					continue
				}
				if !writeEvent(p.name, sseEvent{
					Domain: p.name,
					Rev:    p.rev,
					Tick:   tick,
				}) {
					return
				}
			}
			prev = curr
		}
	}
}
