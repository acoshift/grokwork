package audit

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	dayLayout = "2006-01-02"

	// DefaultScan is how much of the log one Read looks at. The log is never
	// pruned, so a filter that matches little would otherwise read years of it.
	DefaultScan = 8 << 20
	// maxLine is the longest row that is read. A longer one is counted as
	// unreadable, so one bad line cannot fill the memory.
	maxLine   = 256 << 10
	readChunk = 64 << 10
	// openCost is charged for each file, so many empty ones also come to an end.
	openCost = 4 << 10
)

// ErrBadCursor is a cursor that Read did not make.
var ErrBadCursor = errors.New("audit: bad cursor")

// Query says which rows Read returns.
type Query struct {
	// Since and Before limit the time of a row. Before is exclusive, and a zero
	// time is no limit.
	Since, Before time.Time
	// Match picks rows. Nil takes all. It sees the row after paths are removed.
	Match func(Event) bool
	// Cursor is Page.Next of the page before, or "" for the newest rows.
	Cursor string
	Limit  int
	// Scan is about how many bytes to read at most. 0 means DefaultScan, and it
	// is never less than what the longest row needs.
	Scan int64
	// Roots are folders of this host. They are removed from the text of a row in
	// addition to the paths that ScrubPaths knows.
	Roots []string
}

// Row is one event and its place in the log, which never changes.
type Row struct {
	ID string
	Event
}

// Page is a part of the log, newest first.
type Page struct {
	Rows []Row
	// Next reads on from here. It is "" when the log has nothing older.
	Next string
	// Limited says that Read stopped because it had read enough, not because the
	// page was full. Rows that match can still be further back.
	Limited bool
	// Reached is the time of the oldest row looked at, matching or not.
	Reached time.Time
	// Unreadable counts lines that are no event: cut off, damaged, or too long.
	Unreadable int
}

// Read returns rows newest first. The order is the one they were written in, and
// a cursor is a place in a file. Files only grow at the end, so rows that arrive
// between two pages move nothing: no row is skipped or shown twice.
func (l *Logger) Read(ctx context.Context, q Query) (Page, error) {
	var page Page
	if l == nil {
		return page, nil
	}
	fromDay, fromOffset, err := parseCursor(q.Cursor)
	if err != nil {
		return page, err
	}
	// Root keeps every open inside the folder, also through a symlink.
	root, err := os.OpenRoot(l.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return page, nil
	}
	if err != nil {
		return page, err
	}
	defer root.Close()
	days, err := listDays(root)
	if err != nil {
		return page, err
	}
	days = slices.DeleteFunc(days, func(day string) bool {
		start, _ := time.Parse(dayLayout, day)
		return fromDay != "" && day > fromDay ||
			!q.Since.IsZero() && !start.AddDate(0, 0, 1).After(q.Since) ||
			!q.Before.IsZero() && !start.Before(q.Before)
	})

	budget := q.Scan
	if budget <= 0 {
		budget = DefaultScan
	}
	budget = max(budget, 2*maxLine)
	limit := max(q.Limit, 1)
	for i, day := range days {
		last := i == len(days)-1
		if budget <= 0 {
			page.Limited, page.Next = true, cursor(days[i-1], 0)
			return page, nil
		}
		budget -= openCost
		end := int64(-1)
		if day == fromDay {
			end = fromOffset
		}
		at, err := readDay(ctx, root, day, end, &budget, func(start int64, line []byte) bool {
			ev, ok := parseLine(line)
			if !ok {
				page.Unreadable++
				return true
			}
			page.Reached = ev.Time
			if !q.Since.IsZero() && ev.Time.Before(q.Since) || !q.Before.IsZero() && !ev.Time.Before(q.Before) {
				return true
			}
			ev = ev.scrubbed(q.Roots)
			if q.Match != nil && !q.Match(ev) {
				return true
			}
			page.Rows = append(page.Rows, Row{ID: cursor(day, start), Event: ev})
			return len(page.Rows) < limit
		})
		if err != nil {
			return Page{}, fmt.Errorf("audit: read %s: %w", day, err)
		}
		full := len(page.Rows) >= limit
		if at > 0 || full && !last {
			page.Next, page.Limited = cursor(day, at), !full
			return page, nil
		}
		if full {
			return page, nil
		}
	}
	return page, nil
}

// Get returns the row with this ID. ok is false when there is none.
func (l *Logger) Get(id string, roots []string) (row Row, ok bool, err error) {
	day, offset, err := parseCursor(id)
	if err != nil || day == "" {
		return row, false, ErrBadCursor
	}
	if l == nil {
		return row, false, nil
	}
	root, err := os.OpenRoot(l.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return row, false, nil
	}
	if err != nil {
		return row, false, err
	}
	defer root.Close()
	name := day + ".jsonl"
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) || err == nil && (!info.Mode().IsRegular() || offset >= info.Size()) {
		return row, false, nil
	}
	if err != nil {
		return row, false, err
	}
	f, err := root.Open(name)
	if err != nil {
		return row, false, err
	}
	defer f.Close()
	// A row starts after a line break. The one before it is read as well, or a
	// place inside a row could show a piece of its text as a row.
	from := max(offset-1, 0)
	raw, err := io.ReadAll(io.NewSectionReader(f, from, maxLine+2))
	if err != nil {
		return row, false, err
	}
	if offset > 0 {
		if raw[0] != '\n' {
			return row, false, nil
		}
		raw = raw[1:]
	}
	line, _, _ := bytes.Cut(raw, []byte{'\n'})
	ev, ok := parseLine(line)
	if !ok {
		return row, false, nil
	}
	return Row{ID: id, Event: ev.scrubbed(roots)}, true, nil
}

// listDays returns the days that have a file, newest first. The name must be a
// real date: it is what a cursor may name, and nothing else is opened.
func listDays(root *os.Root) ([]string, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var days []string
	for _, e := range entries {
		day, ok := strings.CutSuffix(e.Name(), ".jsonl")
		if ok && e.Type().IsRegular() && validDay(day) {
			days = append(days, day)
		}
	}
	slices.Sort(days)
	slices.Reverse(days)
	return days, nil
}

func validDay(day string) bool {
	_, err := time.Parse(dayLayout, day)
	return err == nil
}

func cursor(day string, offset int64) string {
	return day + "." + strconv.FormatInt(offset, 10)
}

func parseCursor(s string) (day string, offset int64, err error) {
	if s == "" {
		return "", 0, nil
	}
	day, num, ok := strings.Cut(s, ".")
	n, err := strconv.ParseUint(num, 10, 63)
	if !ok || err != nil || !validDay(day) {
		return "", 0, ErrBadCursor
	}
	return day, int64(n), nil
}

// readDay calls each with the lines of a day before offset end, last one first,
// until each returns false or the budget is used up. A negative end is the end of
// the file. It returns where to go on, which is 0 when the day is done. A line
// that is too long is passed as nil.
func readDay(ctx context.Context, root *os.Root, day string, end int64, budget *int64, each func(start int64, line []byte) bool) (int64, error) {
	f, err := root.Open(day + ".jsonl")
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if end < 0 || end > info.Size() {
		end = info.Size()
	}
	var (
		pos  = end // buf is the file from here to end
		buf  []byte
		long bool // the line that ends at end is too long, and its tail was dropped
	)
	emit := func(start int64, line []byte) bool {
		if long {
			long = false
			return each(start, nil)
		}
		if line = bytes.TrimSpace(line); len(line) == 0 {
			return true
		}
		return each(start, line)
	}
	for {
		for {
			i := bytes.LastIndexByte(buf, '\n')
			if i < 0 {
				break
			}
			start := pos + int64(i) + 1
			if !emit(start, buf[i+1:]) {
				return start, nil
			}
			buf, end = buf[:i], start-1
		}
		if pos == 0 {
			emit(0, buf)
			return 0, nil
		}
		if len(buf) > maxLine {
			long, buf = true, nil
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if *budget <= 0 {
			if long {
				// Go on inside the line: going back to its end would read the
				// same part again for ever.
				each(pos, nil)
				return pos, nil
			}
			return end, nil
		}
		n := min(readChunk, pos)
		grown := make([]byte, n, int(n)+len(buf))
		if _, err := f.ReadAt(grown, pos-n); err != nil && !errors.Is(err, io.EOF) {
			return 0, err
		}
		buf = append(grown, buf...)
		pos -= n
		*budget -= n
	}
}

func parseLine(line []byte) (Event, bool) {
	var ev Event
	if line == nil {
		return ev, false
	}
	// The writer replaces bad UTF-8, but a row written by hand can have it.
	if err := json.Unmarshal(line, &ev, jsontext.AllowInvalidUTF8(true)); err != nil {
		return ev, false
	}
	return ev, ev.Action != "" && !ev.Time.IsZero()
}

// scrubbed removes local paths again. Append does it too, but older rows are from
// before that, and it leaves nested values alone.
func (ev Event) scrubbed(roots []string) Event {
	clean := func(s string) string {
		for _, root := range roots {
			// Shorter than this is no folder that could be told from other text.
			if len(root) > 2 {
				s = strings.ReplaceAll(s, root, "[path]")
			}
		}
		return ScrubPaths(s)
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch t := v.(type) {
		case string:
			return clean(t)
		case []any:
			out := make([]any, len(t))
			for i, x := range t {
				out[i] = walk(x)
			}
			return out
		case map[string]any:
			out := make(map[string]any, len(t))
			for k, x := range t {
				out[clean(k)] = walk(x)
			}
			return out
		}
		return v
	}
	ev.Action, ev.Actor, ev.Role, ev.Error = clean(ev.Action), clean(ev.Actor), clean(ev.Role), clean(ev.Error)
	if ev.Detail != nil {
		ev.Detail = walk(ev.Detail).(map[string]any)
	}
	return ev
}

// Outcome is how an action ended.
type Outcome string

const (
	OutcomeOK      Outcome = "ok"
	OutcomeRefused Outcome = "refused"
	OutcomeFailed  Outcome = "failed"
)

// refusals start the error of an action that was not allowed. The log has no field
// for it, so an unknown wording counts as failed, which is true of both.
var refusals = []string{"forbidden", "not allowed", "not authorized", "unauthorized", "you do not have permission", "you may not"}

// Outcome tells a refusal, where the person was not allowed to do it, from an
// action that was tried and failed.
func (ev Event) Outcome() Outcome {
	if ev.OK {
		return OutcomeOK
	}
	// These two are written only when someone is turned away.
	if ev.Action == ActionAccessDeny || ev.Action == ActionLoginTokenFail {
		return OutcomeRefused
	}
	msg := strings.ToLower(ev.Error)
	if slices.ContainsFunc(refusals, func(p string) bool { return strings.HasPrefix(msg, p) }) {
		return OutcomeRefused
	}
	return OutcomeFailed
}
