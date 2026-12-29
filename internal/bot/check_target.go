package bot

import (
	"context"
	"log"
	"slices"

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/gitworktree"
)

// checkTarget is what the checks of a commit look at: the files as they will be once it
// is merged into its base branch. Two changes can each be right alone and break the base
// together, so the branch by itself says too little.
type checkTarget struct {
	sha string
	// commit has these files. It is sha itself when that has all of the base branch, when
	// they conflict, and when the base is not known.
	commit   string
	base     string // where the base branch is, or empty
	conflict bool
	// changed are the files that the merge changes on the base branch. known is false
	// when that cannot be told, and then every check runs.
	changed []string
	known   bool
	// specs is nil without a checks file, and missing says that the base branch has one.
	specs   []checks.Spec
	missing bool
}

// loadCheckTarget reads it for sha and the ref of its base branch, which can be empty. An
// error is one in the checks file.
func loadCheckTarget(ctx context.Context, repo, baseRef, sha string) (checkTarget, error) {
	t := checkTarget{sha: sha, commit: sha, base: gitworktree.CommitOf(ctx, repo, baseRef)}
	if t.base != "" {
		merged, conflict, err := gitworktree.MergedCommit(ctx, repo, t.base, sha)
		var files []string
		switch {
		case err == nil && !conflict:
			t.commit = merged
			files, err = gitworktree.FilesDiffering(ctx, repo, t.base, merged)
		case err == nil:
			t.conflict = true
			files, err = gitworktree.FilesBetween(ctx, repo, t.base, sha)
		}
		if err != nil {
			log.Printf("warn: checks: merge %.7s into %s: %v", sha, baseRef, err)
		} else {
			t.changed, t.known = files, true
		}
	}
	specs, err := checks.Load(ctx, repo, t.commit)
	if err != nil {
		return t, err
	}
	t.specs = specs
	if specs == nil && t.base != "" {
		had, err := checks.Load(ctx, repo, t.base)
		t.missing = had != nil || err != nil
	}
	return t, nil
}

// wants are the changed files for checks.Engine.Start.
func (t checkTarget) wants() []string {
	if !t.known || len(t.changed) == 0 {
		return []string{checks.Path} // there is nothing to choose by, so all run
	}
	return t.changed
}

// onto writes what was looked at into a run.
func (t checkTarget) onto(ctx context.Context, repo string, r *checks.Run) {
	r.SHA, r.BaseSHA, r.Conflict = t.sha, t.base, t.conflict
	if t.commit != t.sha {
		r.Commit = t.commit
	}
	r.Tree = gitworktree.TreeHash(ctx, repo, t.commit)
	r.OwnFile = t.known && slices.Contains(t.changed, checks.Path)
}
