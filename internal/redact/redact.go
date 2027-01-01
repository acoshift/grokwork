// Package redact takes secret values out of text before it is shown or stored.
//
// It is the second line of defence. A program can change a secret before it prints it,
// so what matters more is who gets one at all.
package redact

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json/v2"
	"io"
	"net/url"
	"slices"
	"strings"
	"unicode"
)

// mask takes the place of a secret.
const mask = "••••"

const (
	// minLen is the shortest value that is masked. A shorter one is in ordinary words.
	minLen = 4
	// minPart is the shortest part of a value that counts by itself.
	minPart = 8
	// minLine is for the lines of a value that has several.
	minLine = 32
)

// Set is the text to take out. A nil Set takes out nothing.
type Set struct {
	// parts is sorted longest first, so that the longer of two that start at the same
	// place wins and leaves no tail.
	parts  [][]byte
	maxLen int
}

// New makes a Set of the values, and of the forms in which a tool is likely to print
// them: the decoded base64, the password of a URL, the value as it is in JSON, and the
// long lines of a key, which a log shows one by one.
func New(values ...string) *Set {
	s := &Set{}
	for _, v := range values {
		s.add(v, minLen)
		if dec, ok := decodeBase64(v); ok {
			s.add(dec, minLen)
		}
		if u, err := url.Parse(v); err == nil && u.User != nil {
			pass, _ := u.User.Password()
			s.add(pass, minPart)
			_, raw, _ := strings.Cut(u.User.String(), ":")
			s.add(raw, minPart)
		}
		if raw, err := json.Marshal(v); err == nil {
			s.add(string(raw[1:len(raw)-1]), minLen)
		}
		if strings.Contains(strings.TrimSpace(v), "\n") {
			for line := range strings.SplitSeq(v, "\n") {
				if line = strings.TrimSpace(line); isKeyLine(line) {
					s.add(line, minLine)
				}
			}
		}
	}
	slices.SortFunc(s.parts, func(a, b []byte) int { return cmp.Compare(len(b), len(a)) })
	if len(s.parts) > 0 {
		s.maxLen = len(s.parts[0])
	}
	return s
}

func (s *Set) add(text string, atLeast int) {
	if len(text) < atLeast || slices.ContainsFunc(s.parts, func(p []byte) bool { return string(p) == text }) {
		return
	}
	s.parts = append(s.parts, []byte(text))
}

// isKeyLine tells the body of a key from lines that many files have, such as the header
// of a PEM file or an address in a JSON one.
func isKeyLine(line string) bool {
	return !strings.HasPrefix(line, "-----") && !strings.Contains(line, "://") && (!strings.ContainsAny(line, " \t") || len(line) >= 100)
}

// decodeBase64 reports what a value holds when it is the base64 of readable text. A
// credential is often stored that way, and a tool then prints the decoded one.
func decodeBase64(s string) (string, bool) {
	if len(s) < 8 {
		return "", false
	}
	dec, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		if dec, err = base64.URLEncoding.DecodeString(s); err != nil {
			return "", false
		}
	}
	if len(dec) < minLen || strings.ContainsFunc(string(dec), func(r rune) bool { return !unicode.IsPrint(r) && !unicode.IsSpace(r) }) {
		return "", false
	}
	return string(dec), true
}

// Empty reports whether there is nothing to take out.
func (s *Set) Empty() bool { return s == nil || len(s.parts) == 0 }

// In reports whether b has one of the secrets.
func (s *Set) In(b []byte) bool {
	return !s.Empty() && slices.ContainsFunc(s.parts, func(p []byte) bool { return bytes.Contains(b, p) })
}

// String is text without the secrets.
func (s *Set) String(text string) string {
	if s.Empty() || text == "" {
		return text
	}
	out, _ := s.clean([]byte(text), true)
	return string(out)
}

// Line is for a line that was cut to a length and ends in "…", which can be in the
// middle of a secret.
func (s *Set) Line(text string) string {
	text = s.String(text)
	body, cut := strings.CutSuffix(text, "…")
	if s.Empty() || !cut {
		return text
	}
	if n := s.openTail([]byte(body)); n >= minLen {
		return body[:len(body)-n] + mask
	}
	return text
}

// Value is v with every string in it clean. It is for decoded JSON: other types than
// those of encoding/json stay as they are.
func (s *Set) Value(v any) any {
	if s.Empty() {
		return v
	}
	switch v := v.(type) {
	case string:
		return s.String(v)
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = s.Value(v[i])
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for k := range v {
			out[s.String(k)] = s.Value(v[k])
		}
		return out
	default:
		return v
	}
}

// clean returns buf without the secrets. What can be the start of one that goes on in
// the next write comes back as rest, unless this is the last.
func (s *Set) clean(buf []byte, last bool) (out, rest []byte) {
	for {
		hold := len(buf)
		if !last {
			hold -= s.openTail(buf)
		}
		at, size := len(buf), 0
		for _, p := range s.parts {
			// The longest comes first, so a shorter one has to start earlier.
			if i := bytes.Index(buf[:min(len(buf), at+len(p))], p); i >= 0 && i < at {
				at, size = i, len(p)
			}
		}
		if size == 0 || at >= hold {
			return append(out, buf[:hold]...), buf[hold:]
		}
		out = append(append(out, buf[:at]...), mask...)
		buf = buf[at+size:]
	}
}

// openTail is the length of the longest end of buf that a secret begins with, and that
// is not all of it. Only that much is held back: to hold back as much as the longest
// secret would stop a live page for minutes.
func (s *Set) openTail(buf []byte) int {
	for n := min(s.maxLen-1, len(buf)); n > 0; n-- {
		tail := buf[len(buf)-n:]
		if slices.ContainsFunc(s.parts, func(p []byte) bool { return len(p) > n && bytes.HasPrefix(p, tail) }) {
			return n
		}
	}
	return 0
}

// Writer takes the secrets out of what goes to w, also when one comes in two writes.
type Writer struct {
	set  *Set
	w    io.Writer
	rest []byte
}

// Writer wraps w. Close the result to get the last bytes.
func (s *Set) Writer(w io.Writer) *Writer { return &Writer{set: s, w: w} }

func (w *Writer) Write(p []byte) (int, error) {
	if w.set.Empty() {
		return w.w.Write(p)
	}
	out, rest := w.set.clean(append(w.rest, p...), false)
	w.rest = bytes.Clone(rest)
	if len(out) > 0 {
		if _, err := w.w.Write(out); err != nil {
			return 0, err
		}
	}
	// The caller's length: io.Copy takes another one for an error.
	return len(p), nil
}

// Close writes what was held back, which turned out to be no secret.
func (w *Writer) Close() error {
	if len(w.rest) == 0 {
		return nil
	}
	out, _ := w.set.clean(w.rest, true)
	w.rest = nil
	_, err := w.w.Write(out)
	return err
}
