package bot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/quickreview"
	"github.com/acoshift/grokwork/internal/quota"
)

// Quick reviews: in a project with quickReview on, a small model looks at every pull
// request once per commit. It is one call without tools (grokrun.AnswerOnce), so a
// pull request's text cannot make it do anything, and its answer stays in grokwork.
// The deep review is another thing: StartPRReview, which a person starts.

const (
	quickReviewParallel = 2
	quickReviewTimeout  = 6 * time.Minute
	// quickReviewTries is how often a commit is tried before the next one.
	quickReviewTries = 2
	// quickReviewMaxAutomatic bounds what a pull request that is pushed to again and
	// again can cost. After that a person asks for each look.
	quickReviewMaxAutomatic = 15
)

// ErrNoQuickReviewModel means Settings names no usable model for quick reviews.
var ErrNoQuickReviewModel = errors.New("no model is set for quick reviews: an admin chooses one in Settings under Agent and models")

type quickAnswerFunc func(ctx context.Context, cli grokrun.CLI, prompt string, timeout time.Duration, onRateLimit func(quota.Update)) (string, grokrun.Result, error)

// QuickReview is what is known of the quick review of a pull request.
type QuickReview struct {
	quickreview.Record
	Running bool
}

// QuickReviews is the store, for the spend report.
func (b *Bot) QuickReviews() *quickreview.Store {
	if b == nil {
		return nil
	}
	return b.quickReviews
}

// QuickReviewRev changes when a quick review starts or ends.
func (b *Bot) QuickReviewRev() uint64 {
	if b == nil {
		return 0
	}
	return b.quickRev.Load()
}

func quickPR(project, owner, repo string, number int) quickreview.PR {
	return quickreview.PR{
		Project: strings.TrimSpace(project), Number: number,
		Owner: strings.ToLower(strings.TrimSpace(owner)), Repo: strings.ToLower(strings.TrimSpace(repo)),
	}
}

// QuickReviewFor returns the quick review of a pull request as project knows it.
func (b *Bot) QuickReviewFor(project, owner, repo string, number int) QuickReview {
	if b == nil {
		return QuickReview{}
	}
	pr := quickPR(project, owner, repo, number)
	rec, _ := b.quickReviews.Get(pr)
	b.quickMu.Lock()
	defer b.quickMu.Unlock()
	return QuickReview{Record: rec, Running: b.quickRunning[pr]}
}

// quickReviewDue reports whether r should get a look that nobody asked for. A commit
// that will be replaced anyway, because its checks fail or it conflicts, waits.
func (b *Bot) quickReviewDue(r ShipPRRow) bool {
	if b.quickReviews == nil || !b.cfg.ProjectQuickReview(r.Project) || b.cfg.ProjectDisabled(r.Project) {
		return false
	}
	if _, ok := b.cfg.QuickReviewCLI(); !ok {
		return false
	}
	if r.State != "OPEN" || r.HeadSHA == "" || r.GHOwner == "" || r.GHRepo == "" || r.Number <= 0 {
		return false
	}
	if r.Running || r.Queue > 0 || r.Old || r.ChecksFailing || r.MergeState == "DIRTY" || r.MergeJob.Active() {
		return false
	}
	rec, _ := b.quickReviews.Get(quickPR(r.Project, r.GHOwner, r.GHRepo, r.Number))
	return !strings.EqualFold(rec.HeadSHA, r.HeadSHA) &&
		(!strings.EqualFold(rec.FailedSHA, r.HeadSHA) || rec.Tries < quickReviewTries) &&
		rec.Automatic < quickReviewMaxAutomatic
}

func (b *Bot) quickReviewPending(r ShipPRRow) bool {
	return b.QuickReviewFor(r.Project, r.GHOwner, r.GHRepo, r.Number).Running || b.quickReviewDue(r)
}

// quickReviewLine is the result in a few words. Empty when there is none for r's commit.
func (b *Bot) quickReviewLine(r ShipPRRow) string {
	q := b.QuickReviewFor(r.Project, r.GHOwner, r.GHRepo, r.Number)
	if q.HeadSHA == "" || !strings.EqualFold(q.HeadSHA, r.HeadSHA) {
		return ""
	}
	line := "No findings"
	switch n := len(q.Review.Findings); {
	case n == 1:
		line = "1 finding"
	case n > 1:
		line = fmt.Sprintf("%d findings", n)
	}
	if n := q.High(); n > 0 {
		line += fmt.Sprintf(" (%d high)", n)
	}
	if q.Deep() {
		line += ", deep review suggested"
	}
	return line
}

// startQuickReviews starts the looks that are due. It runs after each poll.
func (b *Bot) startQuickReviews() int {
	if b == nil || b.sessions == nil || b.checksPollPaused() {
		return 0
	}
	n := 0
	for _, r := range b.ListShipBoard("", "open").Rows {
		if b.quickReviewDue(r) && b.runQuickReview(quickPR(r.Project, r.GHOwner, r.GHRepo, r.Number), r.HeadSHA, true, nil) {
			n++
		}
	}
	return n
}

// StartQuickReview takes a look that a person asked for, also in a project without
// automatic ones. It does nothing when one is running.
func (b *Bot) StartQuickReview(project, owner, repo string, number int, run ghpr.Runner) error {
	if b == nil || b.quickReviews == nil {
		return errors.New("quick reviews are unavailable")
	}
	if number <= 0 || strings.TrimSpace(owner) == "" || strings.TrimSpace(repo) == "" {
		return ErrInvalidPR
	}
	if _, ok := b.cfg.QuickReviewCLI(); !ok {
		return ErrNoQuickReviewModel
	}
	b.runQuickReview(quickPR(project, owner, repo, number), "", false, run)
	return nil
}

// runQuickReview takes one look in the background. head is the commit an automatic
// one is for. It reports false when one runs already.
func (b *Bot) runQuickReview(pr quickreview.PR, head string, automatic bool, run ghpr.Runner) bool {
	if b.stopping.Load() {
		return false
	}
	b.quickMu.Lock()
	if b.quickRunning[pr] {
		b.quickMu.Unlock()
		return false
	}
	b.quickRunning[pr] = true
	b.quickMu.Unlock()
	b.quickRev.Add(1)
	if run == nil {
		run = b.ghRun()
	}
	b.drainWG.Go(func() {
		ctx := b.bgContext()
		select {
		case b.quickSlots <- struct{}{}:
			err := b.quickReview(ctx, pr, &head, automatic, run)
			<-b.quickSlots
			// A look that a restart cut off is taken again, and is no failure.
			if err != nil && ctx.Err() == nil {
				b.failQuickReview(pr, head, automatic, err)
			}
		case <-ctx.Done():
		}
		b.quickMu.Lock()
		delete(b.quickRunning, pr)
		b.quickMu.Unlock()
		b.quickRev.Add(1)
		if ctx.Err() == nil {
			b.notifyReadyPRs()
		}
	})
	return true
}

func (b *Bot) quickReview(ctx context.Context, pr quickreview.PR, head *string, automatic bool, run ghpr.Runner) error {
	cli, ok := b.cfg.QuickReviewCLI()
	if !ok {
		return ErrNoQuickReviewModel
	}
	cwd, ok := b.cfg.ProjectPath(pr.Project)
	if !ok {
		return fmt.Errorf("unknown project %q", pr.Project)
	}
	selector := fmt.Sprintf("https://github.com/%s/%s/pull/%d", pr.Owner, pr.Repo, pr.Number)
	gh, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	// The commit is read before the changes. If a push lands in between, the look is
	// filed under the older commit, and the newer one gets its own.
	detail, err := ghpr.ViewPRDetailOpts(gh, run, cwd, selector, ghpr.PRDetailOptions{})
	if err != nil {
		return fmt.Errorf("read the pull request: %w", err)
	}
	*head = detail.HeadSHA
	if automatic {
		// The poll can lag behind GitHub: the pull request has merged since, or its
		// new commit has been read already.
		rec, _ := b.quickReviews.Get(pr)
		if ghpr.IsTerminal(detail.State) || strings.EqualFold(rec.HeadSHA, detail.HeadSHA) {
			return nil
		}
	}
	raw, err := ghpr.PRPatchWith(gh, run, cwd, selector)
	if err != nil {
		return fmt.Errorf("read the changes: %w", err)
	}
	change := quickreview.Change{Title: detail.Title, Body: detail.Body, Base: detail.BaseRef}
	var paths []string
	for _, f := range ghpr.SplitPatch(raw) {
		paths = append(paths, f.Path)
		change.Files = append(change.Files, quickreview.File{Path: f.Path, Patch: f.Text, Skip: ghpr.IsGeneratedPath(f.Path)})
	}
	if len(paths) == 0 {
		return errors.New("the pull request changes no files")
	}
	prompt, unread := quickreview.Prompt(change)

	answer := b.quickAnswer
	if answer == nil {
		answer = grokrun.AnswerOnce
	}
	var review quickreview.Review
	var model string
	err = b.TryModels(ctx, pr.Project, cli, false, func(cli config.AgentCLI) error {
		text, res, err := answer(ctx, b.cfg.ProjectCLI(pr.Project, cli), prompt, quickReviewTimeout, b.recordQuota(pr.Project, cli))
		if uerr := b.quickReviews.AddUsage(time.Now(), pr.Project, cli.Agent.String(), cli.Model, turnUsage(res)); uerr != nil {
			log.Printf("warn: quick review usage: %v", uerr)
		}
		if err != nil {
			return err
		}
		model = cli.Model
		review, err = quickreview.Parse(text, paths)
		return err
	})
	if err != nil {
		return err
	}
	now := time.Now()
	log.Printf("quick-review: %s/%s#%d project=%s model=%s findings=%d", pr.Owner, pr.Repo, pr.Number, pr.Project, model, len(review.Findings))
	return b.quickReviews.Update(pr, now, func(r *quickreview.Record) {
		r.HeadSHA, r.At, r.Model, r.Review = detail.HeadSHA, now.UTC(), model, review
		r.Files, r.Unread = len(paths), unread
		r.Sensitive = filterRiskyPaths(paths, b.cfg.ProjectSensitivePaths(pr.Project))
		r.FailedSHA, r.FailedAt, r.Error, r.Tries = "", time.Time{}, "", 0
		if automatic {
			r.Automatic++
		}
	})
}

func (b *Bot) failQuickReview(pr quickreview.PR, head string, automatic bool, cause error) {
	log.Printf("warn: quick review %s/%s#%d project=%s: %v", pr.Owner, pr.Repo, pr.Number, pr.Project, cause)
	now := time.Now()
	reason, _, _ := strings.Cut(strings.TrimSpace(cause.Error()), "\n")
	if err := b.quickReviews.Update(pr, now, func(r *quickreview.Record) {
		if !strings.EqualFold(r.FailedSHA, head) {
			r.Tries = 0
		}
		r.FailedSHA, r.FailedAt = head, now.UTC()
		r.Error = truncateRunes(reason, 300)
		r.Tries++
		if automatic {
			r.Automatic++
		}
	}); err != nil {
		log.Printf("warn: quick review record: %v", err)
	}
}

// SetQuickAnswerForTest replaces the model call. Tests only.
func SetQuickAnswerForTest(b *Bot, fn func(prompt string) (string, error)) {
	b.quickAnswer = func(_ context.Context, cli grokrun.CLI, prompt string, _ time.Duration, _ func(quota.Update)) (string, grokrun.Result, error) {
		text, err := fn(prompt)
		return text, grokrun.Result{Agent: cli.Agent, Usage: &grokrun.Usage{InputTokens: 1000, OutputTokens: 100, TotalTokens: 1100}}, err
	}
}
