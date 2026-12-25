package gitworktree

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var (
	// ErrTargetMoved means origin/<target> is no longer FromSHA.
	ErrTargetMoved = fmt.Errorf("target branch moved since cherry-pick started")
	// ErrUnresolvedConflicts means conflict markers (or an unreadable
	// conflicted file) remain; the sequencer is still live.
	ErrUnresolvedConflicts = fmt.Errorf("unresolved conflict markers")
)

const maxConflictFileBytes = 512 << 10

// ContinueOpts finishes a parked cherry-pick after the operator resolved files.
type ContinueOpts struct {
	Repo         string
	Checkout     string
	Target       string
	FromSHA      string
	Current      string   // SHA in the sequencer (for Picked/Skipped bookkeeping)
	AfterCurrent []string // remaining SHAs after the one in the sequencer
	// Files are the conflicted files the job recorded. One that was edited after
	// an earlier continue staged it is checked and staged again.
	Files []string
}

// ContinueCherryPick stages the working tree, --continues the sequencer, applies
// remaining SHAs, and FF-pushes. It never force-pushes.
func ContinueCherryPick(ctx context.Context, opts ContinueOpts) (CherryPickResult, error) {
	var out CherryPickResult
	repo := strings.TrimSpace(opts.Repo)
	checkout := strings.TrimSpace(opts.Checkout)
	target := strings.TrimSpace(opts.Target)
	out.Target = target
	out.FromSHA = strings.TrimSpace(opts.FromSHA)

	if repo == "" || !IsRepo(repo) {
		return out, fmt.Errorf("main repo is not a git repository")
	}
	if checkout == "" || !IsRepo(checkout) {
		return out, fmt.Errorf("checkout is not a git repository")
	}
	if err := validateCherryPickTarget(target); err != nil {
		return out, err
	}

	unlock := lockCherryPickRepo(repo)
	defer unlock()

	_ = runGit(ctx, repo, "fetch", "origin", "--prune")
	remoteRef := "origin/" + target
	cur, err := gitOutput(ctx, repo, "rev-parse", "--verify", remoteRef+"^{commit}")
	if err != nil {
		return out, fmt.Errorf("target branch %q not found as %s after fetch (refusing push that would create it)", target, remoteRef)
	}
	cur = strings.TrimSpace(cur)
	if out.FromSHA != "" && cur != out.FromSHA {
		return out, ErrTargetMoved
	}

	if SequencerLive(ctx, checkout) {
		files := conflictFiles(ctx, checkout)
		for _, f := range opts.Files {
			if !slices.Contains(files, f) && runGit(ctx, checkout, "diff", "--quiet", "--", f) != nil {
				files = append(files, f)
			}
		}
		if leftover := leftoverMarkers(ctx, checkout, files); leftover != "" {
			return out, fmt.Errorf("%w in %s", ErrUnresolvedConflicts, leftover)
		}
		for _, f := range files {
			if err := runGit(ctx, checkout, "add", "--", f); err != nil {
				return out, scrubCherryPickErr(err, repo, checkout)
			}
		}
		if err := runGitEnv(ctx, checkout, []string{"GIT_EDITOR=true"}, "cherry-pick", "--continue"); err != nil {
			unmerged := conflictFiles(ctx, checkout)
			if isEmptyCherryPick(err) && len(unmerged) == 0 {
				_ = runGit(ctx, checkout, "cherry-pick", "--skip")
				if cur := strings.TrimSpace(opts.Current); cur != "" {
					out.Skipped = append(out.Skipped, shortSHA(cur))
				}
			} else if len(unmerged) > 0 {
				head, _ := gitOutput(ctx, checkout, "rev-parse", "--verify", "CHERRY_PICK_HEAD")
				return out, &ConflictError{
					Target:    target,
					SHA:       strings.TrimSpace(head),
					Files:     unmerged,
					Remaining: append([]string{strings.TrimSpace(head)}, opts.AfterCurrent...),
					Result:    out,
				}
			} else {
				return out, scrubCherryPickErr(fmt.Errorf("cherry-pick --continue: %w", err), repo, checkout)
			}
		} else if cur := strings.TrimSpace(opts.Current); cur != "" {
			out.Picked = append(out.Picked, shortSHA(cur))
		}
	}

	for i, sha := range opts.AfterCurrent {
		sha = strings.TrimSpace(sha)
		if sha == "" {
			continue
		}
		if err := applyCherryPick(ctx, checkout, sha); err != nil {
			files := conflictFiles(ctx, checkout)
			empty := isEmptyCherryPick(err) && len(files) == 0
			if empty {
				_ = runGit(ctx, checkout, "cherry-pick", "--abort")
				out.Skipped = append(out.Skipped, shortSHA(sha))
				continue
			}
			if len(files) == 0 {
				_ = runGit(ctx, checkout, "cherry-pick", "--abort")
				return out, scrubCherryPickErr(fmt.Errorf("cherry-pick %s onto %s: %w", shortSHA(sha), target, err), repo, checkout)
			}
			return out, &ConflictError{
				Target:    target,
				SHA:       sha,
				Files:     files,
				Remaining: slices.Clone(opts.AfterCurrent[i:]),
				Result:    out,
			}
		}
		out.Picked = append(out.Picked, shortSHA(sha))
	}

	newHEAD, err := gitOutput(ctx, checkout, "rev-parse", "HEAD")
	if err != nil {
		return out, scrubCherryPickErr(err, repo, checkout)
	}
	newHEAD = strings.TrimSpace(newHEAD)
	out.ToSHA = newHEAD
	if newHEAD == "" || newHEAD == out.FromSHA {
		out.Noop = true
		_ = Remove(ctx, repo, checkout, "")
		return out, nil
	}
	dest := "refs/heads/" + target
	if err := runGit(ctx, repo, "push", "origin", newHEAD+":"+dest); err != nil {
		return out, scrubCherryPickErr(fmt.Errorf("push to %s rejected (non-fast-forward or protected): %w", target, err), repo, checkout)
	}
	_ = runGit(ctx, repo, "fetch", "origin", target+":refs/remotes/origin/"+target)
	NoteFetched(repo)
	_ = Remove(ctx, repo, checkout, "")
	return out, nil
}

// AbortCherryPick aborts the sequencer and removes the checkout. Remote unchanged.
func AbortCherryPick(ctx context.Context, repo, checkout string) error {
	repo = strings.TrimSpace(repo)
	checkout = strings.TrimSpace(checkout)
	if checkout != "" && IsRepo(checkout) {
		_ = runGit(ctx, checkout, "cherry-pick", "--abort")
	}
	if repo != "" && checkout != "" {
		return Remove(ctx, repo, checkout, "")
	}
	return nil
}

func leftoverMarkers(ctx context.Context, checkout string, files []string) string {
	for _, f := range files {
		if unresolvedFile(checkout, f) {
			return f
		}
	}
	return ""
}

func unresolvedFile(checkout, f string) bool {
	raw, err := ReadWorkingFile(checkout, f, maxConflictFileBytes+1)
	return err != nil || bytesContainConflictMarker(raw)
}

// UnresolvedFiles lists the conflicted files a continue would refuse now: they
// hold conflict markers, or cannot be read.
func UnresolvedFiles(ctx context.Context, checkout string) []string {
	return slices.DeleteFunc(conflictFiles(ctx, checkout), func(f string) bool { return !unresolvedFile(checkout, f) })
}

func bytesContainConflictMarker(raw []byte) bool {
	s := string(raw)
	return strings.Contains(s, "<<<<<<<") || strings.Contains(s, ">>>>>>>")
}

// ContainedRelPath joins rel onto checkout and refuses escapes.
func ContainedRelPath(checkout, rel string) (string, error) {
	checkout = strings.TrimSpace(checkout)
	rel = strings.TrimSpace(rel)
	rel = filepath.ToSlash(rel)
	if checkout == "" || rel == "" || rel == "." || strings.Contains(rel, "..") ||
		filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") {
		return "", fmt.Errorf("invalid path")
	}
	full := filepath.Join(checkout, filepath.FromSlash(rel))
	back, err := filepath.Rel(checkout, full)
	if err != nil || strings.HasPrefix(back, "..") || filepath.IsAbs(back) {
		return "", fmt.Errorf("path escapes checkout")
	}
	return full, nil
}

// openWorkingFile opens checkout for access to rel. The file comes from a commit,
// so a symlink in its place could lead anywhere on the host: it is refused, and
// os.Root keeps the directories above it inside the checkout.
func openWorkingFile(checkout, rel string) (*os.Root, string, error) {
	if _, err := ContainedRelPath(checkout, rel); err != nil {
		return nil, "", err
	}
	name := filepath.FromSlash(strings.TrimSpace(rel))
	root, err := os.OpenRoot(strings.TrimSpace(checkout))
	if err != nil {
		return nil, "", fmt.Errorf("cherry-pick checkout is gone")
	}
	if fi, err := root.Lstat(name); err == nil && !fi.Mode().IsRegular() {
		root.Close()
		return nil, "", fmt.Errorf("%s is not a regular file", rel)
	}
	return root, name, nil
}

// ReadWorkingFile reads a file under checkout. n-byte cap; larger files return tooBig.
func ReadWorkingFile(checkout, rel string, capBytes int) ([]byte, error) {
	root, name, err := openWorkingFile(checkout, rel)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	raw, err := root.ReadFile(name)
	if err != nil {
		return nil, err
	}
	if capBytes > 0 && len(raw) > capBytes {
		return raw[:capBytes], fmt.Errorf("file too large")
	}
	return raw, nil
}

// WriteWorkingFile writes rel under checkout without git add.
func WriteWorkingFile(checkout, rel string, content []byte) error {
	root, name, err := openWorkingFile(checkout, rel)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	return root.WriteFile(name, content, 0o644)
}

// CheckoutConflictSide writes ours (:2) or theirs (:3) into the working tree
// without staging (so Apply is still required).
func CheckoutConflictSide(ctx context.Context, checkout, rel, side string) error {
	root, name, err := openWorkingFile(checkout, rel)
	if err != nil {
		return err
	}
	defer root.Close()
	stage := "2"
	switch strings.ToLower(strings.TrimSpace(side)) {
	case "ours", "2":
		stage = "2"
	case "theirs", "3":
		stage = "3"
	default:
		return fmt.Errorf("side must be ours or theirs")
	}
	raw, err := gitOutputRaw(ctx, checkout, "show", ":"+stage+":"+rel)
	if err != nil {
		return err
	}
	return root.WriteFile(name, raw, 0o644)
}
