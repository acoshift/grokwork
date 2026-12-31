package codetree

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"log"
	"os/exec"
	"strconv"
	"strings"
	"unicode/utf8"
)

// GrepLineMax is the most characters of one matching line that Grep returns.
const GrepLineMax = 300

// ErrBadPattern means git did not accept the regular expression.
var ErrBadPattern = errors.New("the search failed: check that the query is a valid extended regular expression")

// Match is one line that matched a search.
type Match struct {
	Path string
	Line int
	Text string
	// More is on the last match of a file: how many further lines of it matched and
	// were left out by GrepOpts.PerFile.
	More int
}

// GrepOpts is one search. Letter case does not matter.
type GrepOpts struct {
	// Commit is the full object id to search. Empty searches the work tree and
	// the files in it that git does not ignore.
	Commit string
	Query  string
	Regex  bool
	// Path limits the search to one file or folder. It is literal.
	Path string
	Max  int
	// PerFile is the most matches of one file, so that a common word in one file
	// does not hide the others. 0 is no limit, and so is a Path that names the file.
	PerFile int
}

// CheckQuery refuses a search that git would read as something else.
func CheckQuery(query string) error {
	if strings.TrimSpace(query) == "" {
		return errors.New("query is required")
	}
	if strings.ContainsAny(query, "\n\x00") {
		return errors.New("query must be one line")
	}
	return nil
}

// Grep returns up to o.Max matching lines of the text files in repo, and whether
// there are more. Its errors hold no local path.
func Grep(ctx context.Context, repo string, o GrepOpts) (matches []Match, more bool, err error) {
	if err := CheckQuery(o.Query); err != nil {
		return nil, false, err
	}
	if o.Commit != "" && !FullOID(o.Commit) {
		return nil, false, ErrBadRev
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	kind := "-F"
	if o.Regex {
		kind = "-E"
	}
	args := []string{"--no-pager", "grep", "--no-color", "--no-column", "--full-name", "-I", "-n", "-z", "-i", kind}
	prefix := ""
	if o.Commit == "" {
		args = append(args, "--untracked", "-e", o.Query)
	} else {
		args = append(args, "-e", o.Query, o.Commit)
		prefix = o.Commit + ":"
	}
	args = append(args, "--")
	if o.Path != "" && o.Path != "." {
		args = append(args, ":(literal)"+o.Path)
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repo
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, errors.New("could not start the search")
	}
	if err := cmd.Start(); err != nil {
		return nil, false, errors.New("could not start the search")
	}
	br := bufio.NewReaderSize(stdout, 64*1024)
	inFile := 0 // matches kept of the file that is being listed
	for {
		// With -z a match is: path NUL line number NUL text newline.
		file, err := br.ReadString(0)
		if err != nil {
			break
		}
		number, err := br.ReadString(0)
		if err != nil {
			break
		}
		text, err := readShortLine(br)
		file = strings.TrimPrefix(strings.TrimSuffix(file, "\x00"), prefix)
		if len(matches) == 0 || matches[len(matches)-1].Path != file {
			inFile = 0
		}
		if o.PerFile > 0 && inFile == o.PerFile && file != o.Path {
			matches[len(matches)-1].More++
			if err != nil {
				break
			}
			continue
		}
		if len(matches) == o.Max {
			cancel()
			_ = cmd.Wait()
			return matches, true, nil
		}
		line, _ := strconv.Atoi(strings.TrimSuffix(number, "\x00"))
		matches = append(matches, Match{Path: file, Line: line, Text: text})
		inFile++
		if err != nil {
			break
		}
	}
	if err := cmd.Wait(); err != nil {
		if ee, ok := errors.AsType[*exec.ExitError](err); ok && ee.ExitCode() == 1 {
			return matches, false, nil // nothing matched
		}
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		log.Printf("git grep: %v: %s", err, strings.TrimSpace(stderr.String()))
		if o.Regex {
			return nil, false, ErrBadPattern
		}
		return nil, false, errors.New("the search failed")
	}
	return matches, false, nil
}

// readShortLine reads one line and keeps its start: a generated file can have a line
// of many megabytes.
func readShortLine(br *bufio.Reader) (string, error) {
	var kept []byte
	for {
		chunk, err := br.ReadSlice('\n')
		if room := GrepLineMax*utf8.UTFMax - len(kept); room > 0 {
			kept = append(kept, chunk[:min(room, len(chunk))]...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return shortLine(kept), err
	}
}
