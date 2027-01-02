package quickreview

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

// A deep review is an agent's: a person starts it, and it reads the whole change with
// tools in a session of its own. Its result is kept with the quick review's, so that a
// pull request has one place for both.

// Critical is a severity that only deep reviews have.
const Critical = "critical"

// States of a deep review.
const (
	DeepRunning = "running"
	DeepDone    = "done"
	DeepFailed  = "failed"
	DeepStopped = "stopped"
)

// States of the comment on GitHub. Empty means that there is none to post.
const (
	// CommentSending is stored before the comment is sent. A restart that finds it
	// cannot tell whether GitHub got it, and must not send it again.
	CommentSending = "sending"
	CommentPosted  = "posted"
	CommentFailed  = "failed"
)

const (
	maxDeepFindings = 15
	maxDeepDetail   = 1200
	maxDeepBlock    = 256 << 10
	// keepDeeps is how many deep reviews a pull request keeps.
	keepDeeps = 5
)

// DeepReview is one run of it.
type DeepReview struct {
	// Session is the unit that it ran in. It names the review.
	Session string `json:"session"`
	State   string `json:"state"`
	// HeadSHA is the pull request's commit when it was started, which is what it is about.
	HeadSHA   string    `json:"headSha"`
	ByID      string    `json:"byId,omitempty"`
	By        string    `json:"by,omitempty"`
	StartedAt time.Time `json:"startedAt"`
	EndedAt   time.Time `json:"endedAt,omitzero"`
	Model     string    `json:"model,omitempty"`

	Summary    string    `json:"summary,omitempty"`
	Findings   []Finding `json:"findings,omitempty"`
	NotCovered string    `json:"notCovered,omitempty"`

	// Error is why it failed, and StoppedBy who stopped it.
	Error     string `json:"error,omitempty"`
	StoppedBy string `json:"stoppedBy,omitempty"`

	Comment      string `json:"comment,omitempty"`
	CommentURL   string `json:"commentUrl,omitempty"`
	CommentError string `json:"commentError,omitempty"`

	// FixSession is the session that was asked to fix the findings.
	FixSession string `json:"fixSession,omitempty"`
}

// High is the number of findings with critical or high severity.
func (d DeepReview) High() int {
	n := 0
	for _, f := range d.Findings {
		if rank(f.Severity) >= rank(High) {
			n++
		}
	}
	return n
}

func (d DeepReview) last() time.Time {
	if d.EndedAt.After(d.StartedAt) {
		return d.EndedAt
	}
	return d.StartedAt
}

// Latest is the newest deep review, in any state.
func (r Record) Latest() (DeepReview, bool) {
	if len(r.Deeps) == 0 {
		return DeepReview{}, false
	}
	return r.Deeps[len(r.Deeps)-1], true
}

// LatestDone is the newest deep review that has a result.
func (r Record) LatestDone() (DeepReview, bool) {
	for _, d := range slices.Backward(r.Deeps) {
		if d.State == DeepDone {
			return d, true
		}
	}
	return DeepReview{}, false
}

// AddDeep puts a new one last and drops the oldest, but never the newest result.
func (r *Record) AddDeep(d DeepReview) {
	r.Deeps = append(r.Deeps, d)
	done, _ := r.LatestDone()
	for len(r.Deeps) > keepDeeps {
		i := 0
		if r.Deeps[0].Session == done.Session {
			i = 1
		}
		r.Deeps = slices.Delete(r.Deeps, i, i+1)
	}
}

// DropDeep forgets the one that ran in session.
func (r *Record) DropDeep(session string) {
	r.Deeps = slices.DeleteFunc(r.Deeps, func(d DeepReview) bool { return d.Session == session })
}

// DeepBySession returns the deep review that ran in a session, with its pull request.
func (s *Store) DeepBySession(session string) (PR, DeepReview, bool) {
	if s == nil || session == "" {
		return PR{}, DeepReview{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.records {
		for _, d := range r.Deeps {
			if d.Session == session {
				d.Findings = slices.Clone(d.Findings)
				return r.PR, d, true
			}
		}
	}
	return PR{}, DeepReview{}, false
}

// Deeps returns every deep review that want accepts, with its pull request.
func (s *Store) Deeps(want func(DeepReview) bool) map[string]PR {
	out := map[string]PR{}
	if s == nil {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.records {
		for _, d := range r.Deeps {
			if want(d) {
				out[d.Session] = r.PR
			}
		}
	}
	return out
}

// UpdateDeep changes the deep review that ran in session. fn reports whether it changed
// anything, and so does UpdateDeep, also when the change could not be saved.
func (s *Store) UpdateDeep(session string, now time.Time, fn func(*DeepReview) bool) (changed bool, err error) {
	pr, _, ok := s.DeepBySession(session)
	if !ok {
		return false, nil
	}
	err = s.update(pr, now, func(r *Record) bool {
		for i := range r.Deeps {
			if r.Deeps[i].Session == session {
				changed = fn(&r.Deeps[i])
			}
		}
		return changed
	})
	return changed, err
}

// DeepFence starts the block that an agent ends its review with.
const DeepFence = "```review-findings"

var deepBlockRe = regexp.MustCompile("(?ms)^```review-findings[ \\t]*\\r?\\n(.*?)(?:^```[ \\t]*\\r?$|\\z)")

// DeepPrompt asks for the block.
const DeepPrompt = "End your reply with your result in exactly this form, as the last thing you write. Grok Work reads it, and it is the only part of your reply that people see:\n\n" +
	DeepFence + "\n" +
	`{"summary": "...", "findings": [{"severity": "high", "file": "path/in/repository", "line": 12, "title": "...", "detail": "..."}], "notCovered": "..."}` + "\n```\n\n" +
	`- summary: your verdict in one or two plain sentences: what the change does, and whether something should be fixed before it is merged.
- findings: only what you confirmed, worst first, at most 15. An empty list is a good answer. severity is critical, high, medium, or low. file is the path in the repository at the reviewed commit, and line is the line there; leave them out when they do not apply. title says what is wrong in one sentence. detail says why it matters, when it happens, and how to fix it.
- notCovered: what you did not look at or could not test, in a sentence or two. Empty when there is nothing.
- Plain text only, without Markdown and without paths of this computer. It must be valid JSON, with line breaks in texts written as \n.
- Write the block also when you found nothing. Without it, the review counts as failed.
`

// TakeDeep splits a reply into what the agent wrote for people and its result. files says
// whether a path is in the repository at the reviewed commit, and scrub takes out what
// must not be shown, such as paths of this computer. When the block cannot be read, the
// reply stays as it is.
func TakeDeep(reply string, files func(string) bool, scrub func(string) string) (rest string, d DeepReview, err error) {
	blocks := deepBlockRe.FindAllStringSubmatch(reply, -1)
	if blocks == nil {
		return reply, d, errors.New("the review ended without a result")
	}
	// The last one: an agent that repeats the form first has not answered yet.
	d, err = parseDeep(blocks[len(blocks)-1][1], files, scrub)
	if err != nil {
		return reply, d, err
	}
	rest = strings.TrimSpace(deepBlockRe.ReplaceAllString(reply, ""))
	return cmp.Or(rest, d.Summary), d, nil
}

func parseDeep(block string, files func(string) bool, scrub func(string) string) (DeepReview, error) {
	errForm := errors.New("the review ended without a result that can be read")
	start, end := strings.IndexByte(block, '{'), strings.LastIndexByte(block, '}')
	if len(block) > maxDeepBlock || start < 0 || end < start {
		return DeepReview{}, errForm
	}
	var raw struct {
		Summary  string `json:"summary"`
		Findings []struct {
			Severity string `json:"severity"`
			File     string `json:"file"`
			Line     number `json:"line"`
			Title    string `json:"title"`
			Detail   string `json:"detail"`
		} `json:"findings"`
		NotCovered any `json:"notCovered"`
	}
	if err := json.Unmarshal([]byte(strings.ToValidUTF8(block[start:end+1], "\uFFFD")), &raw); err != nil {
		return DeepReview{}, errForm
	}
	text := func(s string, limit int) string { return clean(scrub(s), limit) }
	out := DeepReview{Summary: text(raw.Summary, maxDeepDetail)}
	if out.Summary == "" {
		return DeepReview{}, errForm
	}
	switch v := raw.NotCovered.(type) {
	case string:
		out.NotCovered = text(v, maxDeepDetail)
	case []any: // a list instead of a sentence
		var parts []string
		for _, one := range v {
			if s, ok := one.(string); ok && strings.TrimSpace(s) != "" {
				parts = append(parts, strings.TrimSpace(s))
			}
		}
		out.NotCovered = text(strings.Join(parts, "; "), maxDeepDetail)
	}
	for _, f := range raw.Findings {
		one := Finding{
			Severity: strings.ToLower(strings.TrimSpace(f.Severity)),
			File:     strings.TrimPrefix(strings.TrimSpace(f.File), "./"),
			Line:     int(f.Line),
			Title:    text(f.Title, maxTitle),
			Detail:   text(f.Detail, maxDeepDetail),
		}
		if one.Title == "" {
			one.Title, one.Detail = clean(one.Detail, maxTitle), ""
		}
		if one.Title == "" {
			continue
		}
		if rank(one.Severity) == 0 {
			one.Severity = Medium
		}
		if !repoPath(one.File) || !files(one.File) {
			one.File, one.Line = "", 0
		}
		out.Findings = append(out.Findings, one)
	}
	slices.SortStableFunc(out.Findings, func(a, b Finding) int { return cmp.Compare(rank(b.Severity), rank(a.Severity)) })
	if n := len(out.Findings) - maxDeepFindings; n > 0 {
		out.Findings = out.Findings[:maxDeepFindings]
		out.NotCovered = strings.TrimSpace(out.NotCovered + " Some of the less serious findings are left out here.")
	}
	return out, nil
}

// repoPath reports whether p is written like the path of a file in a repository.
func repoPath(p string) bool {
	return p != "" && len(p) <= 500 && !path.IsAbs(p) && path.Clean(p) == p && p != "." && p != ".." &&
		!strings.HasPrefix(p, "../") && !strings.HasPrefix(p, "-") && clean(p, len(p)+1) == p
}
