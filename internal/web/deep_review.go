package web

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/acoshift/grokwork/internal/quickreview"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/spend"
)

// deepReviewJSON is one deep review with everything it found. head is the newest commit
// of the pull request, and old is left out when that is not known.
func (s *Server) deepReviewJSON(pr quickreview.PR, d quickreview.DeepReview, head string) map[string]any {
	out := s.deepReviewRunJSON(pr, d, head)
	if d.State != quickreview.DeepDone {
		return out
	}
	findings := make([]map[string]any, 0, len(d.Findings))
	for _, f := range d.Findings {
		findings = append(findings, map[string]any{
			"severity": f.Severity, "file": f.File, "line": f.Line, "title": f.Title, "detail": f.Detail,
		})
	}
	out["summary"] = d.Summary
	out["findings"] = findings
	out["high"] = d.High()
	out["notCovered"] = d.NotCovered
	out["comment"] = d.Comment
	out["commentUrl"] = d.CommentURL
	out["commentError"] = d.CommentError
	out["fixSession"] = d.FixSession
	return out
}

// deepReviewRunJSON is the state of one deep review.
func (s *Server) deepReviewRunJSON(pr quickreview.PR, d quickreview.DeepReview, head string) map[string]any {
	out := map[string]any{
		"sessionId": d.Session, "state": d.State, "headSha": d.HeadSHA,
		"owner": pr.Owner, "repo": pr.Repo, "number": pr.Number,
		"by": d.By, "byId": d.ByID, "model": d.Model,
		"startedAt": userMCPTimeJSON(d.StartedAt), "endedAt": userMCPTimeJSON(d.EndedAt),
	}
	if head != "" {
		out["old"] = !strings.EqualFold(head, d.HeadSHA)
	}
	switch d.State {
	case quickreview.DeepRunning:
		rt := s.bot.SessionRuntime(d.Session)
		out["activity"], out["elapsed"] = rt.Activity, rt.Elapsed
	case quickreview.DeepFailed:
		out["error"] = d.Error
	case quickreview.DeepStopped:
		out["stoppedBy"] = d.StoppedBy
	}
	return out
}

// prDeepReviewJSON is deepReview of a pull request: run is the newest one in any state,
// and result the newest that finished, which stays while another runs or after one failed.
func (s *Server) prDeepReviewJSON(ref userMCPPRRef, head string) map[string]any {
	out := map[string]any{}
	pr, latest, done := s.bot.DeepReviews(ref.Project, ref.Owner, ref.Repo, ref.Number)
	if latest.Session != "" {
		out["run"] = s.deepReviewRunJSON(pr, latest, head)
	}
	if done.Session != "" {
		out["result"] = s.deepReviewJSON(pr, done, head)
	}
	model, err := s.bot.DeepReviewModel(ref.Project)
	out["defaultModel"] = model
	if err != nil {
		out["blocked"] = err.Error()
	}
	q := s.bot.QuickReviewFor(ref.Project, ref.Owner, ref.Repo, ref.Number)
	if q.Deep() && strings.EqualFold(q.HeadSHA, head) && !strings.EqualFold(done.HeadSHA, head) {
		out["suggested"] = deepReviewReason(q.Sensitive, q.Review.DeepReason)
	}
	return out
}

func deepReviewReason(sensitive []string, reason string) string {
	if n := len(sensitive); n > 0 {
		shown := strings.Join(sensitive[:min(n, 3)], ", ")
		if n > 3 {
			shown = fmt.Sprintf("%s and %d more", shown, n-3)
		}
		return "It changes " + shown + "."
	}
	if reason = strings.TrimSpace(reason); reason != "" {
		return reason
	}
	return "The quick review suggests it."
}

// addSessionDeepReview puts the result of a deep review on its session, so that whoever
// waited for the session has it without another call.
func (s *Server) addSessionDeepReview(out map[string]any, sessionID string, ent sessionstore.Entry) {
	if !ent.IsPRReview() {
		return
	}
	pr, d, ok := s.bot.DeepReviewOf(sessionID)
	if !ok {
		return
	}
	out["deepReview"] = s.deepReviewJSON(pr, d, s.bot.KnownPRHead(pr.Project, pr.Owner, pr.Repo, pr.Number))
}

// labelDeepReviewSpend names the rows of deep reviews and leads them to the pull request.
func (s *Server) labelDeepReviewSpend(rows []spend.Row) {
	for i := range rows {
		pr, _, ok := s.bot.DeepReviewOf(rows[i].Key)
		if ok {
			rows[i].Label = fmt.Sprintf("Deep review of %s/%s#%d", pr.Owner, pr.Repo, pr.Number)
			rows[i].URL = fmt.Sprintf("/prs/%s/%s/%d?project=%s", url.PathEscape(pr.Owner), url.PathEscape(pr.Repo), pr.Number, url.QueryEscape(pr.Project))
		}
	}
}

func (s *Server) isDeepReview(threadID string) bool {
	if s.sessions == nil {
		return false
	}
	e, ok := s.sessions.Get(threadID)
	return ok && e.IsPRReview()
}
