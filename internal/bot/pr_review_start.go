package bot

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/quickreview"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// PRReviewOpts starts a deep review of a pull request.
type PRReviewOpts struct {
	Project string
	Actor   Actor

	Owner  string
	Repo   string
	Number int
	Title  string
	URL    string
	State  string
	// Optional context the web pre-fetches for the prompt (all best-effort).
	HeadSHA      string
	HeadRef      string
	BaseRef      string
	Body         string // PR description
	Author       string
	Additions    int
	Deletions    int
	ChangedFiles int
	// Model overrides the configured review model for this session. Empty takes
	// config's review model (then the task model). Requires builder-class caps.
	Model string
	// Extra is optional user instructions appended after the canned review task.
	// Empty and whitespace-only leave the prompt unchanged. Not copied into the
	// session goal.
	Extra string
}

// ErrReviewHeadUnknown means GitHub did not say which commit the pull request is at. A
// result that belongs to no commit would say nothing.
var ErrReviewHeadUnknown = errors.New("could not read the commit of this pull request from GitHub: try again")

// deepReviewTask starts the prompt of every deep review.
const deepReviewTask = "## Task (Review PR from web by "

// PRReviewStart is the answer to a request for a deep review.
type PRReviewStart struct {
	FixStartResult
	// AlreadyRunning is set when one was running already. It is that one, and the
	// model and instructions of this request are not used.
	AlreadyRunning bool
}

// StartPRReview starts a deep review, or returns the one that runs. Its session always is
// a new one, because one that has read an older version of the change is the wrong place.
// It does not track the pull request: what it finds is in the record on the pull request
// (deep_review.go).
func (b *Bot) StartPRReview(opts PRReviewOpts) (PRReviewStart, error) {
	if b == nil || b.quickReviews == nil || b.sessions == nil {
		return PRReviewStart{}, errors.New("deep reviews are unavailable")
	}
	project := strings.TrimSpace(opts.Project)
	if project == "" {
		return PRReviewStart{}, ErrProjectRequired
	}
	cwd, ok := b.cfg.ProjectPath(project)
	if !ok || strings.TrimSpace(cwd) == "" {
		return PRReviewStart{}, fmt.Errorf("unknown project %q", project)
	}
	if opts.Number <= 0 || strings.TrimSpace(opts.Owner) == "" || strings.TrimSpace(opts.Repo) == "" {
		return PRReviewStart{}, ErrInvalidPR
	}

	// Until the run is claimed, so that of two people who press at once the second gets
	// the review of the first.
	b.deepMu.Lock()
	defer b.deepMu.Unlock()
	pr := quickPR(project, opts.Owner, opts.Repo, opts.Number)
	rec, _ := b.quickReviews.Get(pr)
	if d, ok := rec.Latest(); ok && d.State == quickreview.DeepRunning && b.threadBusy(d.Session) {
		return PRReviewStart{FixStartResult: FixStartResult{Status: FixStatusStarted, ThreadID: d.Session}, AlreadyRunning: true}, nil
	}

	// Authorize a named model first, then resolve it or the configured default, so a
	// forged value fails the request instead of silently getting another model.
	cli, err := b.resolveDispatchCLI(project, opts.Actor, opts.Model)
	if err != nil {
		return PRReviewStart{}, err
	}
	head := strings.ToLower(strings.TrimSpace(opts.HeadSHA))
	if !fullSHA.MatchString(head) {
		return PRReviewStart{}, ErrReviewHeadUnknown
	}
	b.trackReviewedPR(project, opts)

	bound := ""
	res, err := b.startWebNativeUnit(project, cwd, BuildPRReviewPrompt(opts), KindTask, opts.Actor, nil,
		func(unitID string) error {
			bound = unitID
			if err := b.bindWebStartedSession(unitID, project, prReviewGoal(opts), opts.Actor, "", true); err != nil {
				return err
			}
			if _, _, err := b.sessions.Patch(unitID, func(ent *sessionstore.Entry) {
				ent.SessionKind = sessionstore.SessionKindPRReview
				if opts.Actor.ID != "" {
					ensureSessionOwner(ent, opts.Actor.ID, opts.Actor.String())
				}
			}); err != nil {
				return err
			}
			if err := b.stampNewSessionCLI(unitID, cli); err != nil {
				return err
			}
			// Before the run is claimed, because that can end at once.
			return b.addDeepReview(pr, quickreview.DeepReview{
				Session: unitID, HeadSHA: head, Model: cli.Model, StartedAt: time.Now().UTC(),
				ByID: opts.Actor.ID, By: opts.Actor.String(),
			})
		})
	if err != nil {
		if bound != "" {
			// Nobody would ever find the empty session.
			b.dropDeepReview(pr, bound)
			if err := b.sessions.Delete(bound); err != nil {
				log.Printf("warn: deep review: remove session %s: %v", bound, err)
			}
		}
		return PRReviewStart{}, err
	}
	return PRReviewStart{FixStartResult: res}, nil
}

var fullSHA = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// trackReviewedPR keeps an open pull request on the ship board when no session tracks it.
// The importer does the same, but not for branches that grokwork made.
func (b *Bot) trackReviewedPR(project string, opts PRReviewOpts) {
	if !strings.EqualFold(cmp.Or(strings.TrimSpace(opts.State), "OPEN"), "OPEN") {
		return
	}
	item := ghpr.PRListItem{
		Number: opts.Number, Title: strings.TrimSpace(opts.Title), URL: strings.TrimSpace(opts.URL), State: "OPEN",
		Owner: strings.TrimSpace(opts.Owner), Repo: strings.TrimSpace(opts.Repo), Author: opts.Author,
		HeadSHA: opts.HeadSHA, HeadRef: opts.HeadRef,
	}
	id, created, err := b.importTrackedPR(project, item)
	if created || err != nil {
		b.auditPRImport(id, project, item.Owner, item.Repo, item.Number, err)
	}
	if err != nil {
		log.Printf("warn: deep review: track %s/%s#%d: %v", item.Owner, item.Repo, item.Number, err)
	}
}

func prReviewGoal(opts PRReviewOpts) string {
	sel := fmt.Sprintf("%s/%s#%d", strings.TrimSpace(opts.Owner), strings.TrimSpace(opts.Repo), opts.Number)
	goal := "Review " + sel
	if title := strings.TrimSpace(opts.Title); title != "" {
		goal += ": " + title
	}
	return clampGoal(goal)
}

// BuildPRReviewPrompt is the task of a deep review. What it may do and the form of its
// result are in reviewPromptPrefix, which comes before it when the run starts.
func BuildPRReviewPrompt(opts PRReviewOpts) string {
	actorDisplay := strings.TrimSpace(opts.Actor.DisplayName)
	if actorDisplay == "" {
		actorDisplay = "web user"
	}
	owner := strings.TrimSpace(opts.Owner)
	repo := strings.TrimSpace(opts.Repo)
	slug := owner + "/" + repo
	num := opts.Number
	prURL := strings.TrimSpace(opts.URL)
	if prURL == "" {
		prURL = fmt.Sprintf("https://github.com/%s/pull/%d", slug, num)
	}
	body := truncateRunes(strings.TrimSpace(opts.Body), fixPromptBodyMaxRunes)

	var b strings.Builder
	fmt.Fprintf(&b, deepReviewTask+"%s)\n", actorDisplay)
	fmt.Fprintf(&b, "Review pull request %s#%d.\n\n", slug, num)

	b.WriteString("### Pull request\n")
	fmt.Fprintf(&b, "- Repo: %s\n", slug)
	fmt.Fprintf(&b, "- Number: #%d\n", num)
	if t := strings.TrimSpace(opts.Title); t != "" {
		fmt.Fprintf(&b, "- Title: %s\n", t)
	}
	fmt.Fprintf(&b, "- URL: %s\n", prURL)
	if s := strings.TrimSpace(opts.State); s != "" {
		fmt.Fprintf(&b, "- State: %s\n", s)
	}
	if a := strings.TrimSpace(opts.Author); a != "" {
		fmt.Fprintf(&b, "- Author: %s\n", a)
	}
	head := strings.TrimSpace(opts.HeadRef)
	base := strings.TrimSpace(opts.BaseRef)
	if head != "" && base != "" {
		fmt.Fprintf(&b, "- Branches: %s → %s\n", head, base)
	} else if head != "" {
		fmt.Fprintf(&b, "- Head branch: %s\n", head)
	} else if base != "" {
		fmt.Fprintf(&b, "- Base branch: %s\n", base)
	}
	if sha := strings.TrimSpace(opts.HeadSHA); sha != "" {
		fmt.Fprintf(&b, "- Head SHA: %s\n", sha)
	}
	if opts.ChangedFiles > 0 || opts.Additions > 0 || opts.Deletions > 0 {
		fmt.Fprintf(&b, "- Size: +%d −%d across %d files\n", opts.Additions, opts.Deletions, opts.ChangedFiles)
	}
	if body != "" {
		b.WriteString("\n### PR description\n")
		b.WriteString(body)
		b.WriteString("\n")
	}

	numStr := fmt.Sprint(num)
	prRef := numStr + " --repo " + slug
	at := cmp.Or(strings.TrimSpace(opts.HeadSHA), "FETCH_HEAD")
	b.WriteString(`
### How to review (multi-agent)
You are the orchestrator. Use subagents for depth and independent verification — do not do all review work alone when the change is large.

1. Read the change first: ` + "`gh pr diff " + prRef + "`" + ` for the patch and ` + "`gh pr diff " + prRef + " --name-only`" + ` for the file list, or the tools pr_diff and pr_get when you have no shell.
   Your folder is on the project's default branch, not on the pull request. To read whole files of it, fetch it first:
   ` + "`git fetch origin pull/" + numStr + "/head`" + `, then ` + "`git show " + at + ":<path>`" + `. Do not check it out, and do not run its code.
   If the pull request has moved on, the diff is of a newer commit. Then compare with git instead, and say so under notCovered if you cannot.
2. **Large change → fan out reviewers.** Treat as large if roughly any of:
   - ~15+ files changed, or
   - ~400+ lines added+deleted, or
   - several unrelated areas (packages/modules) in one PR.
   When large, spawn **multiple review subagents in parallel** (typically 2–6), split by directory/package/concern (e.g. auth vs API vs UI, or security-focused vs correctness-focused). Give each agent a clear file list / scope and the PR number.
   When small/medium, you may review yourself or use a single review subagent.
3. Each review agent should: inspect its scoped diff, look for correctness bugs, security issues, missing tests for risky changes, broken contracts, data loss, concurrency hazards; ignore style/naming/formatting unless it causes a real defect; never invent files or lines not seen.
4. **Always verify findings with a separate verifier subagent** (new agent, not a reviewer re-reading its own notes):
   - Pass candidate findings (claim, file:line, why it matters) plus the PR number.
   - Instruct the verifier to re-check the diff/code and mark each finding: **confirmed**, **downgrade** (with reason), or **reject** (false positive / not in this PR).
   - For large reviews with many candidates, you may spawn **multiple verifiers** in parallel (split by finding groups); still keep verification independent of the original reviewer.
5. Report only **confirmed** findings (or clearly real findings after you yourself re-check if a verifier is unavailable). Drop rejects; apply downgrades to severity.

Your reply ends with the result in the form that was asked for above. Before it, give a short account of how you worked: what you read, and how many review and verifier agents you used.
`)
	return appendExtraInstructions(b.String(), opts.Extra)
}
