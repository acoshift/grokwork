package bot

import (
	"fmt"
	"strings"

	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// ResolveConflictsOpts starts a new session whose only job is to make one
// conflicting pull request mergeable again. It always creates a unit; an
// existing session on the same PR is left alone.
type ResolveConflictsOpts struct {
	Project string
	Actor   Actor

	Owner   string
	Repo    string
	Number  int
	Title   string
	URL     string
	State   string
	HeadSHA string
	HeadRef string
	BaseRef string
	// Model applies to the new session. Empty takes the configured review
	// model. Requires builder-class caps when set.
	Model string
	// Extra is optional user instructions appended after the canned task.
	Extra string
}

// StartResolveConflicts creates a web-native unit, binds the pull request,
// and enqueues a conflict-resolution task. A protected head (primary, main,
// master) is refused: resolving conflicts must not push that line.
func (b *Bot) StartResolveConflicts(opts ResolveConflictsOpts) (FixStartResult, error) {
	if b == nil {
		return FixStartResult{}, fmt.Errorf("bot is nil")
	}
	project := strings.TrimSpace(opts.Project)
	if project == "" {
		return FixStartResult{}, ErrProjectRequired
	}
	cwd, ok := b.cfg.ProjectPath(project)
	if !ok || strings.TrimSpace(cwd) == "" {
		return FixStartResult{}, fmt.Errorf("unknown project %q", project)
	}
	if opts.Number <= 0 || strings.TrimSpace(opts.Owner) == "" || strings.TrimSpace(opts.Repo) == "" {
		return FixStartResult{}, ErrInvalidPR
	}
	primary := ""
	if b.cfg != nil {
		primary = b.cfg.ProjectPrimaryBranch(project)
	}
	head := gitworktree.NormalizeAdoptBranch(opts.HeadRef)
	if gitworktree.IsProtectedBranch(head, primary) {
		return FixStartResult{}, fmt.Errorf("refusing to resolve conflicts on protected branch %q", head)
	}
	cli, err := b.resolveDispatchCLI(project, opts.Actor, opts.Model)
	if err != nil {
		return FixStartResult{}, err
	}

	adopt := gitworktree.CanAdoptBranch(head, primary)
	tracked := resolveTrackedPR(opts)
	prompt := BuildResolveConflictsPrompt(opts)
	goal := resolveConflictsGoal(opts)
	return b.startWebNativeUnit(project, cwd, prompt, KindTask, opts.Actor, nil, func(unitID string) error {
		if err := b.bindTrackedPR(unitID, project, tracked, opts.Actor, "", true); err != nil {
			return err
		}
		// The seed that follows this bind writes grok/web/<id> when the
		// branch is still empty, and a managed name is never adopted. Setting
		// the pull-request head here is what puts the run on that branch.
		if adopt && b.sessions != nil {
			if _, _, err := b.sessions.Patch(unitID, func(e *sessionstore.Entry) {
				e.WorktreeBranch = head
			}); err != nil {
				return err
			}
		}
		if err := b.stampNewSessionCLI(unitID, cli); err != nil {
			return err
		}
		return b.setSessionGoalIfEmpty(unitID, goal)
	})
}

func resolveTrackedPR(opts ResolveConflictsOpts) sessionstore.TrackedPR {
	pr := sessionstore.TrackedPR{
		Owner:   strings.TrimSpace(opts.Owner),
		Repo:    strings.TrimSpace(opts.Repo),
		Number:  opts.Number,
		Title:   strings.TrimSpace(opts.Title),
		URL:     strings.TrimSpace(opts.URL),
		State:   strings.TrimSpace(opts.State),
		HeadSHA: strings.TrimSpace(opts.HeadSHA),
		HeadRef: gitworktree.NormalizeAdoptBranch(opts.HeadRef),
		BaseRef: gitworktree.NormalizeAdoptBranch(opts.BaseRef),
	}
	if pr.State == "" {
		pr.State = "OPEN"
	}
	pr.FillOwnerRepoFromURL()
	return pr
}

func resolveConflictsGoal(opts ResolveConflictsOpts) string {
	sel := fmt.Sprintf("%s/%s#%d", strings.TrimSpace(opts.Owner), strings.TrimSpace(opts.Repo), opts.Number)
	goal := "Resolve conflicts " + sel
	if title := strings.TrimSpace(opts.Title); title != "" {
		goal += ": " + title
	}
	return clampGoal(goal)
}

// BuildResolveConflictsPrompt tells the agent to merge the base into the
// pull request head, resolve every conflict, and push that head. It never
// asks for a rebase, a force-push, a new pull request, or a merge of the PR.
func BuildResolveConflictsPrompt(opts ResolveConflictsOpts) string {
	actor := strings.TrimSpace(opts.Actor.DisplayName)
	if actor == "" {
		actor = "web user"
	}
	owner := strings.TrimSpace(opts.Owner)
	repo := strings.TrimSpace(opts.Repo)
	url := strings.TrimSpace(opts.URL)
	if url == "" && owner != "" && repo != "" && opts.Number > 0 {
		url = fmt.Sprintf("https://github.com/%s/%s/pull/%d", owner, repo, opts.Number)
	}
	head := gitworktree.NormalizeAdoptBranch(opts.HeadRef)
	base := gitworktree.NormalizeAdoptBranch(opts.BaseRef)
	headOK := promptSafeRef(head)
	baseOK := promptSafeRef(base)

	var b strings.Builder
	fmt.Fprintf(&b, "## Task (Resolve conflicts from web by %s)\n", actor)
	fmt.Fprintf(&b, "Pull request %s/%s#%d cannot merge because its head conflicts with its base.\n", owner, repo, opts.Number)
	b.WriteString("Make that pull request mergeable again. Merge the base into the head, resolve every conflict, commit, and push the head branch.\n")
	b.WriteString("Do not rebase. Do not force-push. Do not merge the pull request. Do not open a new pull request.\n\n")

	b.WriteString("### Pull request\n")
	fmt.Fprintf(&b, "- Repo: %s/%s\n", owner, repo)
	fmt.Fprintf(&b, "- Number: #%d\n", opts.Number)
	if url != "" {
		fmt.Fprintf(&b, "- URL: %s\n", url)
	}
	if title := strings.TrimSpace(opts.Title); title != "" {
		fmt.Fprintf(&b, "- Title: %s\n", title)
	}
	if headOK {
		fmt.Fprintf(&b, "- Head branch: %s\n", head)
	}
	if baseOK {
		fmt.Fprintf(&b, "- Base branch: %s\n", base)
	}
	if sha := strings.TrimSpace(opts.HeadSHA); sha != "" {
		fmt.Fprintf(&b, "- Head SHA: %s\n", sha)
	}
	b.WriteString("\n")

	if headOK && baseOK {
		fmt.Fprintf(&b, "### If this worktree is already on `%s`\n", head)
		b.WriteString("1. `git fetch origin`\n")
		fmt.Fprintf(&b, "2. `git merge origin/%s`\n", base)
		b.WriteString("3. Resolve every conflict. Commit the merge.\n")
		b.WriteString("4. `git push -u origin HEAD`\n\n")
		fmt.Fprintf(&b, "### If this worktree is not on `%s`\n", head)
		b.WriteString("A fresh session branch, or a head already checked out somewhere else, is the wrong place to commit. Do not check that branch out when another worktree holds it. Update the pull request head in place:\n")
		b.WriteString("1. `git fetch origin`\n")
		fmt.Fprintf(&b, "2. `git checkout --detach origin/%s`\n", head)
		fmt.Fprintf(&b, "3. `git merge origin/%s`\n", base)
		b.WriteString("4. Resolve every conflict. Commit the merge.\n")
		fmt.Fprintf(&b, "5. `git push origin HEAD:refs/heads/%s`\n\n", head)
		b.WriteString("That push publishes the merge commit. It must be a normal push, not `--force` and not `--force-with-lease`. If it is rejected, fetch and merge again.\n")
		fmt.Fprintf(&b, "Do not push this session's grokwork branch. The pull request updates only when `%s` moves.\n", head)
	} else {
		b.WriteString("### What to do\n")
		fmt.Fprintf(&b, "Read the head and base with `gh pr view %d --repo %s/%s --json headRefName,baseRefName`.\n", opts.Number, owner, repo)
		b.WriteString("Merge the base into the head, resolve every conflict, commit, and push that head with a normal push.\n")
		b.WriteString("If the head is already checked out in another worktree, detach at its `origin/` tip, merge, and `git push origin HEAD:refs/heads/<head>`.\n")
		b.WriteString("Do not push this session's grokwork branch.\n")
	}
	b.WriteString("If the merge is already clean, say so and do not create an empty commit.\n")
	return appendExtraInstructions(b.String(), opts.Extra)
}

// promptSafeRef is the branch names the conflict prompt may paste into a
// git command. Anything else is left for the agent to read from gh, so a
// surprising character in a ref cannot become part of the instruction.
func promptSafeRef(name string) bool {
	if name == "" || len(name) > 200 || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.HasPrefix(name, "-") {
		return false
	}
	if strings.Contains(name, "..") || strings.Contains(name, "@{") || strings.Contains(name, "//") {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == '/' || r == '-':
		default:
			return false
		}
	}
	return true
}
