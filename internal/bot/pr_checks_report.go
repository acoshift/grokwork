package bot

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

// The results of checks on this machine, as commit statuses on GitHub. Each check has
// its own, and serverChecksContext sums them up: that is the one to require in GitHub's
// branch protection, because it is there whatever the checks are called.

const (
	serverChecksContext = "grokwork"
	// checksReportFor is how long GitHub is told what it did not take before.
	checksReportFor     = 7 * 24 * time.Hour
	checksReportTimeout = 30 * time.Second
)

func isServerCheck(name string) bool {
	return name == serverChecksContext || strings.HasPrefix(name, serverChecksContext+"/")
}

// ServerChecks is how a commit does in the checks on this machine.
type ServerChecks string

const (
	// ServerChecksNone means that GitHub does not hear of them, or that the commit has
	// none. What GitHub says is all there is.
	ServerChecksNone    ServerChecks = ""
	ServerChecksMissing ServerChecks = "missing" // not started
	ServerChecksRunning ServerChecks = "running"
	ServerChecksPassed  ServerChecks = "passed"
	ServerChecksFailed  ServerChecks = "failed"
	ServerChecksStopped ServerChecks = "stopped" // by a person
)

// serverChecks is asked before a merge, because what is known from GitHub can be from
// before the checks started.
func (b *Bot) serverChecks(pr checks.PR, sha string) ServerChecks {
	if b.prChecks == nil || !b.cfg.ProjectChecksReport(pr.Project) {
		return ServerChecksNone
	}
	r, ok := b.reportedRun(pr.Owner, pr.Repo, sha)
	if !ok {
		return ServerChecksMissing
	}
	switch r.Status {
	case checks.Passed:
		return ServerChecksPassed
	case checks.Skipped:
		return ServerChecksNone
	case checks.Failed:
		return ServerChecksFailed
	case checks.Cancelled:
		return ServerChecksStopped
	case checks.Interrupted:
		return ServerChecksMissing
	default:
		return ServerChecksRunning
	}
}

// reportedRun is the newest run of a commit, in any project that reports. A commit has
// one set of results on GitHub, whatever pull requests and projects it is in.
func (b *Bot) reportedRun(owner, repo, sha string) (checks.Run, bool) {
	list := b.prChecks.Store().List(func(r checks.Run) bool {
		return r.Session == "" && strings.EqualFold(r.SHA, sha) && strings.EqualFold(r.Owner, owner) && strings.EqualFold(r.Repo, repo) && b.cfg.ProjectChecksReport(r.Project)
	})
	if len(list) == 0 {
		return checks.Run{}, false
	}
	return list[0], true
}

// restartPRChecks starts checks that a merge needs, also when somebody stopped them.
func (b *Bot) restartPRChecks(pr checks.PR, c PRCommit, state ServerChecks) {
	if state == ServerChecksMissing {
		b.ensurePRChecks(pr, c, time.Now())
		return
	}
	b.prChecksStart.Lock()
	defer b.prChecksStart.Unlock()
	if b.serverChecks(pr, c.SHA) != ServerChecksStopped {
		return
	}
	if _, err := b.runPRChecks(pr, c, "", true); err != nil {
		log.Printf("warn: checks: %s/%s#%d project=%s: %v", pr.Owner, pr.Repo, pr.Number, pr.Project, err)
	}
}

// queueChecksReport tells GitHub in the background what it does not know yet. One that
// waits already will see everything.
func (b *Bot) queueChecksReport() {
	if b.stopping.Load() || !b.prReportQueued.CompareAndSwap(false, true) {
		return
	}
	b.drainWG.Go(func() {
		b.prReportMu.Lock()
		defer b.prReportMu.Unlock()
		b.prReportQueued.Store(false)
		b.reportPRChecks(b.bgContext(), time.Now())
		b.tellPREvents()
	})
}

// reportPRChecks compares what GitHub was told with what is true now. A status that it
// did not take is sent again, so no commit waits for ever.
func (b *Bot) reportPRChecks(ctx context.Context, now time.Time) {
	seen := map[string]bool{}
	// Turned off meanwhile, GitHub still hears the end of what it was told about.
	for _, r := range b.prChecks.Store().List(func(r checks.Run) bool {
		return r.Session == "" && now.Sub(r.QueuedAt) < checksReportFor && (b.cfg.ProjectChecksReport(r.Project) || len(r.Reported) > 0)
	}) {
		key := strings.ToLower(r.Owner + "/" + r.Repo + "@" + r.SHA)
		// Newest first. An older run of the same commit has nothing to say any more.
		if seen[key] {
			continue
		}
		seen[key] = true
		b.reportRun(ctx, r)
		if ctx.Err() != nil {
			return
		}
	}
}

func (b *Bot) reportRun(ctx context.Context, r checks.Run) {
	told, why := map[string]string{}, ""
	for _, st := range b.runStatuses(r) {
		now := st.State + ": " + st.Description
		if r.Reported[st.Context] == now {
			continue
		}
		dir := b.checksRepoDir(ctx, r)
		cctx, cancel := context.WithTimeout(ctx, checksReportTimeout)
		err := ghpr.SetCommitStatusWith(cctx, b.ghRun(), dir, r.Owner, r.Repo, r.SHA, st)
		cancel()
		if err != nil {
			why = truncateRunes(audit.ScrubPaths(err.Error()), 300)
			log.Printf("warn: checks: tell GitHub about %s of %s/%s@%.7s: %v", st.Context, r.Owner, r.Repo, r.SHA, err)
			break // the others would fail too
		}
		told[st.Context] = now
	}
	if len(told) == 0 && why == r.ReportError {
		return
	}
	if err := b.prChecks.Store().Reported(r.ID, told, why); err != nil {
		log.Printf("warn: checks: record what GitHub was told about %s: %v", r.ID, err)
	}
	if len(told) > 0 {
		b.forgetChecksFetched(r.Owner, r.Repo, r.Number)
	}
}

func (b *Bot) checksRepoDir(ctx context.Context, r checks.Run) string {
	root, _ := b.cfg.ProjectPath(r.Project)
	if dir, err := gitworktree.ResolveLocalRepo(ctx, root, r.Owner, r.Repo); err == nil {
		return dir
	}
	return root
}

// runStatuses is what GitHub should show for a run. The sum comes last, so it is never
// green before the checks are.
func (b *Bot) runStatuses(r checks.Run) []ghpr.CommitStatus {
	if r.Status == checks.Skipped {
		return nil // no checks, so nothing to say
	}
	link := ""
	if base := strings.TrimRight(b.cfg.WebPublicBaseURLValue(), "/"); base != "" {
		link = base + "/projects/" + url.PathEscape(r.Project) + "/checks/" + r.ID
	}
	var out []ghpr.CommitStatus
	add := func(name, state, text string) {
		out = append(out, ghpr.CommitStatus{Context: name, State: state, Description: audit.ScrubPaths(text), URL: link})
	}
	passed, skipped := 0, 0
	var failed []string
	for _, c := range r.Checks {
		name := serverChecksContext + "/" + c.Name
		switch c.Status {
		case checks.Passed:
			passed++
			text := "Passed in "
			if c.From != "" {
				text = "Passed on the same files before, in "
			}
			add(name, "success", text+formatElapsed(c.EndedAt.Sub(c.StartedAt)))
		case checks.Skipped:
			skipped++
			add(name, "success", "Not needed for this change")
		case checks.Failed:
			failed = append(failed, c.Name)
			text := "Failed"
			if c.Error != "" {
				text += ": " + c.Error
			} else if c.ExitCode != 0 {
				text += fmt.Sprintf(" with exit code %d", c.ExitCode)
			}
			add(name, "failure", text)
		default:
			add(name, "pending", waitingText(r))
		}
	}
	own := ""
	if r.OwnFile {
		own = " This pull request changes its own checks."
	}
	if r.Conflict {
		own += " It conflicts with " + r.Base + ", so only the branch itself was checked."
	}
	switch r.Status {
	case checks.Passed:
		text := fmt.Sprintf("%d passed", passed)
		if skipped > 0 {
			text += fmt.Sprintf(", %d not needed", skipped)
		}
		add(serverChecksContext, "success", text+"."+own)
	case checks.Failed:
		text := r.Note
		if len(failed) > 0 {
			text = "Failed: " + strings.Join(failed, ", ") + "."
		}
		add(serverChecksContext, "failure", text+own)
	default:
		add(serverChecksContext, "pending", waitingText(r))
	}
	return out
}

// waitingText is for checks without a result. A stopped one is no failure, or an agent
// would be sent to fix it.
func waitingText(r checks.Run) string {
	if r.Status == checks.Cancelled {
		return "Stopped. Run the checks again in Grok Work."
	}
	return "Waiting for the Grok Work server"
}

// serverChecksLog is the end of the logs of the checks that failed for a commit, in at
// most limit characters.
func (b *Bot) serverChecksLog(owner, repo, sha string, limit int) (string, []ghpr.Check) {
	if b.prChecks == nil || sha == "" {
		return "", nil
	}
	r, ok := b.reportedRun(owner, repo, sha)
	if !ok || r.Status != checks.Failed {
		return "", nil
	}
	if len(r.Checks) == 0 {
		return r.Note, []ghpr.Check{{Name: serverChecksContext, Bucket: "fail"}}
	}
	var failed []ghpr.Check
	var names []string
	for _, c := range r.Checks {
		if c.Status == checks.Failed {
			names = append(names, c.Name)
			failed = append(failed, ghpr.Check{Name: serverChecksContext + "/" + c.Name, Bucket: "fail"})
		}
	}
	var sb strings.Builder
	if r.Commit != "" {
		// Otherwise the agent looks for the failure in code that it does not have.
		fmt.Fprintf(&sb, "These checks ran on the branch merged with origin/%s at %.7s, which has newer changes. Merge that into the branch first.\n\n", r.Base, r.BaseSHA)
	}
	for _, name := range names {
		text, _, err := b.prChecks.Store().ReadLog(r.ID, name, 16<<10)
		if err != nil {
			continue
		}
		tail := []rune(strings.TrimSpace(strings.ToValidUTF8(string(text), "")))
		tail = tail[max(0, len(tail)-limit/len(names)):]
		// The log goes into a fenced block.
		fmt.Fprintf(&sb, "=== %s/%s\n%s\n", serverChecksContext, name, strings.ReplaceAll(string(tail), "```", "'''"))
	}
	return strings.TrimSpace(sb.String()), failed
}
