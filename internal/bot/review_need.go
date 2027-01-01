package bot

import (
	"context"
	"log"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/codetree"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/quickreview"
)

// How closely a person has to read a pull request before they merge it. It is part of
// the quick review, and information only: nothing merges because of it.

const (
	maxWorkflowFiles = 50
	maxWorkflowBytes = 256 << 10
)

// ReviewNeed is the answer for one commit, with its reasons, the strictest first.
type ReviewNeed struct {
	// Need is one of the quickreview.Need values. Empty when the commit has no result.
	Need    string
	Reasons []quickreview.Reason
}

// ReviewNeedFor is the answer for head. checksNow is GitHub's summary of its checks, and
// changesRequested says that a person on GitHub or in the team asked for changes.
func (b *Bot) ReviewNeedFor(project, owner, repo string, number int, head, checksNow string, changesRequested bool) ReviewNeed {
	if b == nil {
		return ReviewNeed{}
	}
	q := b.QuickReviewFor(project, owner, repo, number)
	if q.HeadSHA == "" || !strings.EqualFold(q.HeadSHA, head) || !q.Rules.Rated() {
		return ReviewNeed{}
	}
	add := func(need, text string, files ...string) quickreview.Reason {
		return quickreview.Reason{Need: need, Text: text, Files: files}
	}
	var now []quickreview.Reason
	if changesRequested {
		now = append(now, add(quickreview.NeedFull, "A reviewer asked for changes"))
	}
	pr := checks.PR{Project: project, Owner: owner, Repo: repo, Number: number}
	server := b.serverChecks(pr, head)
	ownStatus, own := b.ownChecks(pr, head)
	waiting := false
	switch {
	case ghpr.ChecksFailing(checksNow) || server == ServerChecksFailed || server == ServerChecksStopped || ownStatus == checks.Failed || ownStatus == checks.Cancelled:
		now = append(now, add(quickreview.NeedFull, "Its checks did not pass"))
	case strings.TrimSpace(checksNow) == "" || ghpr.ChecksPending(checksNow) || server == ServerChecksRunning || server == ServerChecksMissing || ownStatus != "" && !ownStatus.Ended():
		waiting = true
	case strings.EqualFold(strings.TrimSpace(checksNow), "none") && !slices.ContainsFunc(own, func(c quickreview.CheckResult) bool { return c.Passed }):
		now = append(now, add(quickreview.NeedLook, "No checks ran"))
	default:
		passed := slices.Concat(q.Passed, q.Rules.PassedTests(own))
		if files := q.Rules.Unproven(passed); len(files) > 0 {
			now = append(now, add(quickreview.NeedLook, "No check that tests these files has passed", files...))
		}
	}
	out := ReviewNeed{Reasons: quickreview.SortReasons(slices.Concat(now, q.Reasons()))}
	if out.Need = quickreview.Worst(out.Reasons); out.Need == quickreview.NeedNone && waiting {
		out.Need = quickreview.NeedWait
	}
	return out
}

// RowReviewNeed is ReviewNeedFor a row of the ship board.
func (b *Bot) RowReviewNeed(r ShipPRRow) ReviewNeed {
	if ghpr.IsTerminal(r.RawState) {
		return ReviewNeed{}
	}
	return b.ReviewNeedFor(r.Project, r.GHOwner, r.GHRepo, r.Number, r.HeadSHA, r.Checks, r.ChangesRequested)
}

// reviewNeedText is for a notice, where color cannot help.
func reviewNeedText(need string) string {
	switch need {
	case quickreview.NeedNone:
		return "No review needed"
	case quickreview.NeedLook:
		return "Quick look"
	case quickreview.NeedFull:
		return "Needs a review"
	default:
		return ""
	}
}

// ownChecks are the checks that this machine ran on a commit, also when GitHub does not
// hear of them. Only the engine knows which of them really ran: GitHub is told that a
// skipped one is a success.
func (b *Bot) ownChecks(pr checks.PR, sha string) (checks.Status, []quickreview.CheckResult) {
	if b.prChecks == nil || sha == "" {
		return "", nil
	}
	runs := b.prChecks.Store().List(func(r checks.Run) bool {
		return r.Session == "" && r.Number == pr.Number && strings.EqualFold(r.SHA, sha) &&
			strings.EqualFold(r.Owner, pr.Owner) && strings.EqualFold(r.Repo, pr.Repo) && strings.EqualFold(r.Project, pr.Project)
	})
	if len(runs) == 0 {
		return "", nil
	}
	var out []quickreview.CheckResult
	for _, c := range runs[0].Checks {
		out = append(out, quickreview.CheckResult{Name: serverChecksContext + "/" + c.Name, Passed: c.Status == checks.Passed})
	}
	return runs[0].Status, out
}

// noteTestChecks records which tests of a commit passed on GitHub.
func (b *Bot) noteTestChecks(owner, repo string, number int, head string, list []ghpr.Check) {
	if b.quickReviews == nil {
		return
	}
	results := make([]quickreview.CheckResult, 0, len(list))
	for _, c := range list {
		if !isServerCheck(c.Name) {
			results = append(results, quickreview.CheckResult{Name: c.Name, Passed: strings.EqualFold(c.Bucket, "pass")})
		}
	}
	changed, err := b.quickReviews.NoteChecks(owner, repo, number, head, time.Now(), results)
	if err != nil {
		log.Printf("warn: quick review record: %v", err)
	}
	if changed {
		b.quickRev.Add(1)
	}
}

// ruleInput collects what the fixed rules ask of this project and repository. What it
// cannot find leaves the change untested, which asks for a person.
func (b *Bot) ruleInput(ctx context.Context, project string, detail ghpr.PRDetail, owner, repoName string) quickreview.RuleInput {
	in := quickreview.RuleInput{Fork: detail.Fork}
	root, ok := b.cfg.ProjectPath(project)
	if !ok {
		return in
	}
	repo, err := gitworktree.ResolveLocalRepo(ctx, root, owner, repoName)
	if err != nil {
		log.Printf("warn: quick review: %s/%s has no checkout here, so its tests are not known", owner, repoName)
		return in
	}
	main := gitworktree.PrimaryStartRef(ctx, repo, b.cfg.ProjectPrimaryBranch(project))
	if name, ok := strings.CutPrefix(main, "origin/"); ok && name != "HEAD" {
		in.Main = name
	}
	// From the branch it goes into, because a change could name its own checks.
	commit := gitworktree.CommitOf(ctx, repo, originRef(detail.BaseRef))
	if commit == "" {
		commit = gitworktree.CommitOf(ctx, repo, main)
	}
	if commit == "" {
		return in
	}
	in.Jobs = b.testJobs(ctx, project, repo, commit)
	return in
}

// testJobs reads which checks of a commit run tests.
func (b *Bot) testJobs(ctx context.Context, project, repo, commit string) []quickreview.TestJob {
	var out []quickreview.TestJob
	const dir = ".github/workflows"
	if node, err := codetree.Read(ctx, nil, repo, commit, dir); err == nil {
		for _, e := range node.Children[:min(len(node.Children), maxWorkflowFiles)] {
			if ext := path.Ext(e.Name); ext != ".yml" && ext != ".yaml" {
				continue
			}
			raw, err := codetree.ReadBlob(ctx, nil, repo, e.OID, e.Size, maxWorkflowBytes)
			if err != nil {
				log.Printf("warn: quick review: read %s/%s: %v", dir, e.Name, err)
				continue
			}
			out = append(out, quickreview.WorkflowTests(raw)...)
		}
	}
	if !b.cfg.ProjectChecks(project) {
		return out
	}
	specs, err := checks.Load(ctx, repo, commit)
	if err != nil {
		log.Printf("warn: quick review: %v", err)
	}
	for _, s := range specs {
		out = append(out, quickreview.ScriptTests(serverChecksContext+"/"+s.Name, s.Dir, s.Run)...)
	}
	return out
}
