package codetree

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Block is a run of lines with one or more matches in it.
type Block struct {
	From int
	// In is the line above the block that opens the function, class, or section the
	// first match is in. Empty when that line is in the block, or there is none.
	In string
	// Text has each line behind its number, as grep prints it: "12:" for a line that
	// matched and "11-" for one around it.
	Text string
}

// FileMatches is what a search found in one file.
type FileMatches struct {
	Path   string
	Blocks []Block
	// More is how many further lines matched and were left out by GrepOpts.PerFile.
	More int
}

// Blocks adds the lines around each match, which must come from Grep on the same
// commit. Matches whose lines meet share a block. A file that cannot be read here,
// such as a very big one, has its matching lines only.
func Blocks(ctx context.Context, repo, commit string, matches []Match, around int) ([]FileMatches, error) {
	if !FullOID(commit) {
		return nil, ErrBadRev
	}
	var files []FileMatches
	var hits [][]Match
	for _, m := range matches { // git lists the lines of a file together
		if n := len(files); n == 0 || files[n-1].Path != m.Path {
			files = append(files, FileMatches{Path: m.Path})
			hits = append(hits, nil)
		}
		n := len(files) - 1
		hits[n] = append(hits[n], m)
		files[n].More += m.More
	}
	if len(files) == 0 {
		return nil, nil
	}
	done := 0
	if around > 0 {
		names := make([]string, len(files))
		for i, f := range files {
			names[i] = commit + ":" + f.Path
		}
		err := eachBlob(ctx, repo, names, func(i int, body []byte) {
			files[i].Blocks = cutBlocks(files[i].Path, body, hits[i], around)
			done = i + 1
		})
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			// The matches are still the answer.
			log.Printf("lines around matches: %v", err)
		}
	}
	for i := done; i < len(files); i++ {
		files[i].Blocks = cutBlocks(files[i].Path, nil, hits[i], 0)
	}
	return files, nil
}

// eachBlob gives do each object in names, in order, or nil for one that is missing or
// too big. One git reads them all.
func eachBlob(ctx context.Context, repo string, names []string, do func(i int, body []byte)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var in strings.Builder
	for _, name := range names {
		if !strings.Contains(name, "\n") { // git reads one name from each line
			in.WriteString(name + "\n")
		}
	}
	cmd := exec.CommandContext(ctx, "git", "--no-pager", "cat-file", "--batch")
	cmd.Dir = repo
	cmd.Stdin = strings.NewReader(in.String())
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()
	br := bufio.NewReaderSize(stdout, 64*1024)
	for i, name := range names {
		if strings.Contains(name, "\n") {
			do(i, nil)
			continue
		}
		// "<oid> blob <size>", or "<name> missing".
		head, err := br.ReadString('\n')
		if err != nil {
			return errors.New("git cat-file ended early")
		}
		if strings.HasSuffix(head, " missing\n") {
			do(i, nil)
			continue
		}
		f := strings.Fields(head)
		if len(f) != 3 {
			return errors.New("git cat-file: unexpected header")
		}
		size, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil || size < 0 {
			return errors.New("git cat-file: unexpected size")
		}
		if size > MaxBlobBytes {
			if _, err := io.CopyN(io.Discard, br, size+1); err != nil {
				return err
			}
			do(i, nil)
			continue
		}
		body := make([]byte, size+1) // and the newline git adds
		if _, err := io.ReadFull(br, body); err != nil {
			return err
		}
		do(i, body[:size])
	}
	return nil
}

// cutBlocks cuts the lines around hits, which are in order, out of body.
func cutBlocks(file string, body []byte, hits []Match, around int) []Block {
	var lines [][]byte
	if body != nil {
		lines = bytes.Split(bytes.TrimSuffix(body, []byte("\n")), []byte("\n"))
	}
	if len(lines) < hits[len(hits)-1].Line {
		lines, around = nil, 0 // not the text that was searched
	}
	matched := make(map[int]string, len(hits))
	for _, h := range hits {
		matched[h.Line] = h.Text
	}
	var out []Block
	for i := 0; i < len(hits); {
		from, to := max(hits[i].Line-around, 1), hits[i].Line+around
		first := hits[i].Line
		for i++; i < len(hits) && hits[i].Line-around <= to+1; i++ {
			to = hits[i].Line + around
		}
		if lines != nil {
			to = min(to, len(lines))
		}
		b := Block{From: from}
		var sb strings.Builder
		for n := from; n <= to; n++ {
			if n > from {
				sb.WriteByte('\n')
			}
			if text, ok := matched[n]; ok {
				fmt.Fprintf(&sb, "%d:%s", n, text)
			} else {
				fmt.Fprintf(&sb, "%d-%s", n, shortLine(lines[n-1]))
			}
		}
		b.Text = sb.String()
		if n := sectionLine(file, lines, first); n > 0 && n < from {
			b.In = shortLine(lines[n-1])
		}
		out = append(out, b)
	}
	return out
}

// sectionLine is the number of the line that opens the part of the file that line n
// is in, or n itself, or 0. It is git's rule for a language it does not know: the
// nearest line above that starts with a letter, "_", or "$" in the first column. So it
// is the function in Go or C, and only the class in Java.
func sectionLine(file string, lines [][]byte, n int) int {
	opens := func(b byte) bool {
		return b == '_' || b == '$' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= utf8.RuneSelf
	}
	switch strings.ToLower(path.Ext(file)) {
	case ".md", ".markdown", ".mdx":
		opens = func(b byte) bool { return b == '#' }
	case ".txt", ".csv", ".log", ".html", ".xml", ".svg":
		return 0
	}
	for n = min(n, len(lines)); n > 0; n-- {
		if l := lines[n-1]; len(l) > 0 && opens(l[0]) {
			return n
		}
	}
	return 0
}

// shortLine is a line as a search shows it: valid text, and cut when it is long.
func shortLine(b []byte) string {
	if most := GrepLineMax * utf8.UTFMax; len(b) > most {
		b = b[:most]
	}
	line := []rune(strings.ToValidUTF8(strings.TrimRight(string(b), "\r\n"), "\uFFFD"))
	if len(line) > GrepLineMax {
		line = append(line[:GrepLineMax], '…')
	}
	return string(line)
}
