package gitworktree

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

// maxAddedCommits bounds AddedLines. A branch with more than that was not written here.
const maxAddedCommits = 300

// AddedLine is a line that a commit adds, or one of its message, which has no File.
type AddedLine struct {
	Commit string
	File   string
	Text   []byte // valid until the next call
}

// AddedLines gives fn every line that the commits of head add which base does not have,
// the newest commit first. A line that a later commit takes out again is one of them,
// since whoever has the branch has that commit too. Binary files are left out.
func AddedLines(ctx context.Context, repo, base, head string, fn func(AddedLine)) error {
	if strings.HasPrefix(base, "-") || strings.HasPrefix(head, "-") || base == "" || head == "" {
		return fmt.Errorf("bad range %q..%q", base, head)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "-c", "core.quotePath=false", "--no-optional-locks", "log",
		"--format=%x00%H%n%B", "--patch", "--cc", "--unified=0", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames",
		"--src-prefix=a/", "--dst-prefix=b/", fmt.Sprintf("--max-count=%d", maxAddedCommits), base+".."+head, "--")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	scanErr := scanAdded(out, fn)
	if scanErr != nil {
		cancel()
	}
	if err := cmd.Wait(); err != nil && scanErr == nil {
		return fmt.Errorf("git log: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return scanErr
}

func scanAdded(out io.Reader, fn func(AddedLine)) error {
	const (
		message = iota
		header
		hunk
	)
	r := bufio.NewReaderSize(out, 64<<10)
	at, marks := message, 1
	var l AddedLine
	for {
		line, err := r.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		done := err != nil
		line = bytes.TrimRight(line, "\r\n")
		switch {
		case len(line) > 0 && line[0] == 0:
			l, at = AddedLine{Commit: string(line[1:])}, message
		case at != hunk && (bytes.HasPrefix(line, []byte("diff --git ")) || bytes.HasPrefix(line, []byte("diff --cc "))):
			at, l.File = header, ""
		case at == hunk && bytes.HasPrefix(line, []byte("diff --")):
			at, l.File = header, "" // no line of a hunk starts with a d
		case at == header && bytes.HasPrefix(line, []byte("+++ b/")):
			l.File = string(bytes.TrimRight(line[len("+++ b/"):], "\t"))
		case bytes.HasPrefix(line, []byte("@@")) && at != message:
			// A merge has one more @ for each of its parents, and one mark for each in
			// front of a line.
			at, marks = hunk, len(line)-len(bytes.TrimLeft(line, "@"))-1
		case at == message && len(line) > 0:
			l.Text = line
			fn(l)
		case at == hunk && len(line) >= marks && bytes.IndexByte(line[:marks], '+') >= 0:
			l.Text = line[marks:]
			fn(l)
		}
		if done {
			return nil
		}
	}
}
