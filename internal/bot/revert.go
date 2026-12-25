package bot

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

const revertTimeout = 3 * time.Minute

// Outcomes of RevertCommit.
const (
	RevertStatusPROpened = "pr_opened"
	RevertStatusPRExists = "pr_exists"
	RevertStatusPushed   = "pushed"
	RevertStatusNoop     = "noop"
)

// RevertTarget is one branch a commit can be reverted on.
type RevertTarget struct {
	Branch string
	// PR is true when the revert goes through a pull request into Branch, and
	// false when it is pushed onto Branch.
	PR bool
}

// RevertOpts is one revert. The caller has already checked project access and
// resolved RepoPath, Owner, and Repo inside the project.
type RevertOpts struct {
	Project   string
	RepoPath  string
	Owner     string
	Repo      string
	SHA       string
	Target    string // empty = the project primary
	ActorID   string
	ActorName string
	Runner    ghpr.Runner // nil = gh on PATH
}

// RevertOutcome is what happened. PR is set for the two pull request statuses.
type RevertOutcome struct {
	Status  string
	Target  string
	SHA     string
	FromSHA string
	ToSHA   string
	Branch  string
	PR      ghpr.ParsedURL
}

// AuditDetail is the audit row shared by the web page and the ops tool.
func (o RevertOutcome) AuditDetail(sha string) map[string]any {
	d := map[string]any{"sha": operateShort(sha), "target": o.Target}
	for k, v := range map[string]string{
		"status": o.Status, "from": operateShort(o.FromSHA), "to": operateShort(o.ToSHA),
		"branch": o.Branch, "url": o.PR.URL,
	} {
		if v != "" {
			d[k] = v
		}
	}
	return d
}

// RevertTargets lists where a commit can be reverted. The primary comes first:
// through a pull request, or pushed when the project ships direct to primary.
// The allowlisted target branches are pushed, except in force-push mode, where
// they only ever point at a primary commit and a revert would diverge them.
func (b *Bot) RevertTargets(ctx context.Context, project, repoPath string) []RevertTarget {
	if b == nil || b.cfg == nil {
		return nil
	}
	var out []RevertTarget
	if name, _, err := gitworktree.ResolvePrimaryBranch(ctx, repoPath, b.cfg.ProjectPrimaryBranch(project)); err == nil && name != "" {
		direct := b.cfg.ProjectDirectToPrimary(project)
		if direct || b.cfg.FeatureGitHubWrites() {
			out = append(out, RevertTarget{Branch: name, PR: !direct})
		}
	}
	if !b.cfg.ProjectForcePushTargets(project) {
		for _, t := range b.operateCherryTargets(ctx, project, repoPath) {
			out = append(out, RevertTarget{Branch: t})
		}
	}
	return out
}

func (b *Bot) resolveRevertTarget(ctx context.Context, opts RevertOpts) (RevertTarget, error) {
	primary, _, err := gitworktree.ResolvePrimaryBranch(ctx, opts.RepoPath, b.cfg.ProjectPrimaryBranch(opts.Project))
	want := strings.TrimSpace(opts.Target)
	if want == "" {
		if err != nil {
			return RevertTarget{}, err
		}
		want = primary
	}
	targets := b.RevertTargets(ctx, opts.Project, opts.RepoPath)
	if i := slices.IndexFunc(targets, func(t RevertTarget) bool { return t.Branch == want }); i >= 0 {
		return targets[i], nil
	}
	switch {
	case want == primary:
		return RevertTarget{}, fmt.Errorf("github writes are not enabled, so a revert pull request cannot be opened")
	case b.cfg.ProjectForcePushTargets(opts.Project) && slices.Contains(b.cfg.ProjectCherryPickTargets(opts.Project), want):
		return RevertTarget{}, fmt.Errorf("this project points %s at one commit; revert on %s, then move %s", want, primary, want)
	}
	return RevertTarget{}, fmt.Errorf("revert target is not allowlisted")
}

// RevertCommit reverts one commit on the primary or on an allowlisted target
// branch. No agent runs, nothing is force-pushed, and nothing is merged.
func (b *Bot) RevertCommit(ctx context.Context, opts RevertOpts) (RevertOutcome, error) {
	out := RevertOutcome{Target: strings.TrimSpace(opts.Target)}
	if b == nil || b.cfg == nil || strings.TrimSpace(b.cfg.DataDir) == "" {
		return out, fmt.Errorf("operations are not available")
	}
	if !b.cfg.ResolveCapabilities(opts.Project, opts.ActorID).CanShip() {
		return out, ErrCannotRevert
	}
	if !gitworktree.IsHexSHA(opts.SHA) {
		return out, fmt.Errorf("a commit sha is required")
	}
	// A closed tab must not stop this between the push and the pull request.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), revertTimeout)
	defer cancel()

	// Held through the pull request, so a second click finds the first one's.
	mu := b.shipLockFor(opts.RepoPath)
	mu.Lock()
	defer mu.Unlock()

	target, err := b.resolveRevertTarget(ctx, opts)
	if err != nil {
		return out, err
	}
	out.Target = target.Branch
	if open, ok := gitworktree.OpenJobForTarget(b.cfg.DataDir, opts.Project, opts.RepoPath, target.Branch); ok {
		return out, fmt.Errorf("a cherry-pick onto %s is waiting for conflict resolution: %s",
			target.Branch, b.operateURL(opts.Project, "/cherrypick/"+url.PathEscape(open.ID)))
	}
	id, err := operateJobID()
	if err != nil {
		return out, err
	}
	res, err := gitworktree.Revert(ctx, gitworktree.RevertOpts{
		Repo:      opts.RepoPath,
		Checkout:  gitworktree.CherryPickCheckoutPath(b.cfg.DataDir, opts.Project, id),
		Base:      target.Branch,
		SHA:       opts.SHA,
		NewBranch: target.PR,
		Reuse: func(ctx context.Context, branch string) (bool, error) {
			pr, ok, err := ghpr.OpenPRForHeadWith(ctx, opts.Runner, opts.RepoPath, opts.Owner, opts.Repo, branch, target.Branch)
			if ok {
				out.PR = pr
			}
			return ok, err
		},
	})
	out.SHA, out.FromSHA, out.ToSHA, out.Branch = res.SHA, res.FromSHA, res.ToSHA, res.Branch
	switch {
	case err != nil:
		return out, err
	case res.Reused:
		out.Status = RevertStatusPRExists
		return out, nil
	case res.Noop:
		out.Status = RevertStatusNoop
		return out, nil
	case !target.PR:
		out.Status = RevertStatusPushed
		return out, nil
	}

	login, _, _ := b.identity.GitHubFor(opts.ActorID)
	pr, err := ghpr.CreatePRWith(ctx, opts.Runner, opts.RepoPath, opts.Owner, opts.Repo, ghpr.CreatePROpts{
		Head:  res.Branch,
		Base:  target.Branch,
		Title: res.Subject,
		Body:  OnBehalfOfCommentBody(opts.ActorName, login, "Reverts "+res.SHA+"."),
	})
	if err != nil {
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if derr := gitworktree.DeleteRevertBranch(cleanCtx, opts.RepoPath, res); derr != nil {
			log.Printf("revert: remove branch %s: %v", res.Branch, derr)
		}
		return out, fmt.Errorf("open revert pull request: %w", err)
	}
	out.PR = pr
	out.Status = RevertStatusPROpened
	return out, nil
}

// ErrCannotRevert is the CanShip gate, the same one cherry-pick uses.
var ErrCannotRevert = errors.New("not allowed to revert commits for this project")
