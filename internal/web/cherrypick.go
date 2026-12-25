package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"github.com/acoshift/grokwork/internal/gitworktree"
)

func jobAllowsPath(ctx context.Context, j gitworktree.Job, path string) bool {
	path = strings.TrimSpace(path)
	if path == "" {
		return false
	}
	if slices.Contains(j.Files, path) {
		return true
	}
	cur, err := gitworktree.ConflictedFiles(ctx, j.Checkout)
	return err == nil && slices.Contains(cur, path)
}

// continueCherryPick applies the resolved files and saves where the job got to.
// A *gitworktree.ConflictError means the next commit stopped too. The job stays
// open when the person can still finish it here: files left unresolved, or a
// target branch that moved.
func (s *Server) continueCherryPick(ctx context.Context, j gitworktree.Job) (gitworktree.Job, gitworktree.CherryPickResult, error) {
	after := j.Remaining
	if len(after) > 0 && strings.TrimSpace(after[0]) == strings.TrimSpace(j.Current) {
		after = after[1:]
	}
	res, err := gitworktree.ContinueCherryPick(ctx, gitworktree.ContinueOpts{
		Repo:         j.RepoPath,
		Checkout:     j.Checkout,
		Target:       j.Target,
		FromSHA:      j.FromSHA,
		Current:      j.Current,
		AfterCurrent: after,
	})
	if cerr, ok := errors.AsType[*gitworktree.ConflictError](err); ok {
		j.Picked = append(j.Picked, res.Picked...)
		j.Current = cerr.SHA
		j.Remaining = cerr.Remaining
		j.Files = cerr.Files
		j.Status = gitworktree.JobStatusConflict
		_ = gitworktree.SaveJob(s.cfg.DataDir, j)
		return j, res, err
	}
	if err != nil {
		if !errors.Is(err, gitworktree.ErrTargetMoved) &&
			!errors.Is(err, gitworktree.ErrUnresolvedConflicts) &&
			!gitworktree.SequencerLive(ctx, j.Checkout) {
			j.Status = gitworktree.JobStatusFailed
			j.Error = err.Error()
			_ = gitworktree.SaveJob(s.cfg.DataDir, j)
		}
		return j, res, err
	}
	j.Status = gitworktree.JobStatusPushed
	j.Picked = append(j.Picked, res.Picked...)
	j.Skipped = append(j.Skipped, res.Skipped...)
	_ = gitworktree.SaveJob(s.cfg.DataDir, j)
	return j, res, nil
}

func cherryPickNonce() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "cp_" + strings.Repeat("0", 32)
	}
	return "cp_" + hex.EncodeToString(b[:])
}
