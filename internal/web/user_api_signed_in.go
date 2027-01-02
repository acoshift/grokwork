package web

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// userMCPStageAttachments decodes JSON attachments and stages them the same way
// the web start, continue, and new-case forms do. cleanup must run when the
// subsequent start fails; on success the bot owns the files.
func (s *Server) userMCPStageAttachments(args map[string]any) (paths []string, cleanup func(), err error) {
	noop := func() {}
	raw, ok := args["attachments"]
	if !ok || raw == nil {
		return nil, noop, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil, noop, errors.New("attachments must be a list")
	}
	if len(list) == 0 {
		return nil, noop, nil
	}
	uploads := make([]bot.WebUpload, 0, len(list))
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, noop, errors.New("attachment must be an object")
		}
		name := strings.TrimSpace(cmp.Or(argString(m, "name"), argString(m, "filename")))
		if name == "" {
			return nil, noop, errors.New("attachment name is required")
		}
		encoding := strings.TrimSpace(argString(m, "encoding"))
		if encoding == "" {
			encoding = "base64"
		}
		data, decErr := userMCPDecodeContent(argString(m, "content"), encoding)
		if decErr != nil {
			return nil, noop, decErr
		}
		payload := data
		uploads = append(uploads, bot.WebUpload{
			Filename: name,
			Size:     int64(len(payload)),
			Open: func() (io.ReadCloser, error) {
				return io.NopCloser(bytes.NewReader(payload)), nil
			},
		})
	}
	if s.bot == nil {
		return nil, noop, errors.New("bot unavailable")
	}
	return s.bot.SaveWebAttachments(uploads)
}

func userMCPContinueKind(args map[string]any) bot.Kind {
	intent := strings.ToLower(strings.TrimSpace(cmp.Or(argString(args, "intent"), argString(args, "mode"))))
	if intent == "fix" {
		return bot.KindStartFix
	}
	return bot.KindEmpty
}

func (s *Server) checkStartRateActorN(actorID string, n int) error {
	if n <= 0 {
		n = 1
	}
	if !s.startLimiter().AllowN(actorID, n) {
		return errRateLimited
	}
	return nil
}

func userAPIIssueNumbers(args map[string]any) ([]int, error) {
	raw, ok := args["numbers"]
	if !ok || raw == nil {
		return nil, errors.New("select at least one issue")
	}
	switch t := raw.(type) {
	case []any:
		vals := make([]string, 0, len(t))
		for _, item := range t {
			vals = append(vals, strings.TrimSpace(fmt.Sprint(item)))
		}
		return parseIssueNumbers(vals)
	case []float64:
		vals := make([]string, 0, len(t))
		for _, n := range t {
			vals = append(vals, fmt.Sprintf("%.0f", n))
		}
		return parseIssueNumbers(vals)
	case string:
		parts := strings.FieldsFunc(t, func(r rune) bool { return r == ',' || r == ' ' })
		return parseIssueNumbers(parts)
	default:
		return parseIssueNumbers([]string{fmt.Sprint(t)})
	}
}

func (s *Server) userAPIIssuesBulkFix(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	args["project"] = r.PathValue("project")
	gates := s.userMCPGates(p)
	if !usermcp.ToolAllowed(usermcp.ToolIssueFix, gates) {
		if userMCPFeatureOff(usermcp.ToolIssueFix, gates) {
			s.auditUserMCP(p.ActorID, string(p.Role), audit.ActionAccessDeny, errUserMCPNotFound, map[string]any{
				"tool": usermcp.ToolIssueFix, "reason": "feature_off", "source": p.auditSource(), "kind": "github-bulk",
			}, p.TokenID)
			writeUserAPIError(w, http.StatusNotFound, "not_found", "not found")
			return
		}
		s.auditUserMCP(p.ActorID, string(p.Role), audit.ActionAccessDeny, errUserMCPForbidden, map[string]any{
			"tool": usermcp.ToolIssueFix, "reason": "forbidden", "source": p.auditSource(), "kind": "github-bulk",
		}, p.TokenID)
		writeUserAPIError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	out, err := s.userMCPIssuesBulkFix(p, args)
	s.writeUserAPIResult(w, err, out)
}

func (s *Server) userMCPIssuesBulkFix(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	project := strings.TrimSpace(argString(args, "project"))
	owner := strings.TrimSpace(argString(args, "owner"))
	repo := strings.TrimSpace(argString(args, "repo"))
	project, ref, path, err := s.userMCPResolveIssueRepo(p, project, owner, repo)
	if err != nil {
		return nil, err
	}
	numbers, err := userAPIIssueNumbers(args)
	if err != nil {
		return nil, err
	}
	if len(numbers) == 0 {
		return nil, errors.New("select at least one issue")
	}
	if len(numbers) > fixBulkMax {
		return nil, fmt.Errorf("too many issues (max %d per bulk Fix)", fixBulkMax)
	}
	if err := s.checkStartRateActorN(p.ActorID, len(numbers)); err != nil {
		s.auditUserP(p, audit.ActionSessionStart, err, map[string]any{
			"project": project, "kind": "github-bulk", "owner": ref.Owner, "repo": ref.Repo, "count": len(numbers),
		})
		return nil, err
	}
	model := strings.TrimSpace(argString(args, "model"))
	if model != "" && !s.cfg.ResolveCapabilities(project, p.ActorID).CanShip() {
		denied := errors.New("model selection requires ship-class caps")
		s.auditUserP(p, audit.ActionSessionStart, denied, map[string]any{
			"project": project, "kind": "github-bulk",
		})
		return nil, denied
	}
	extra := argString(args, "extra")
	if s.bot == nil {
		return nil, errors.New("bot unavailable")
	}
	actor := s.userMCPCasesActor(p)
	type bulkOne struct {
		n   int
		res bot.FixStartResult
		err error
	}
	out := make([]bulkOne, len(numbers))
	var wg sync.WaitGroup
	for i, n := range numbers {
		wg.Go(func() {
			info, viewErr := s.viewIssueToStart(p, project, "github-bulk", path, ref, n)
			if viewErr != nil {
				out[i] = bulkOne{n: n, err: viewErr}
				return
			}
			title := strings.TrimSpace(info.Title)
			issueURL := info.URL
			if issueURL == "" {
				issueURL = fmt.Sprintf("https://github.com/%s/%s/issues/%d", ref.Owner, ref.Repo, n)
			}
			res, startErr := s.bot.StartFix(bot.FixStartOpts{
				Kind:      bot.FixKindGitHub,
				Project:   project,
				Actor:     actor,
				ForceNew:  true,
				Owner:     ref.Owner,
				Repo:      ref.Repo,
				Number:    n,
				Title:     title,
				URL:       issueURL,
				Body:      info.Body,
				ImageText: githubIssueImageText(info),
				Model:     model,
				Extra:     extra,
			})
			out[i] = bulkOne{n: n, res: res, err: startErr}
			detail := map[string]any{
				"project": project, "kind": "github-bulk",
				"owner": ref.Owner, "repo": ref.Repo, "number": n,
				"threadId": res.ThreadID, "status": string(res.Status),
				"queuePos": res.QueuePos, "created": res.Created,
			}
			if model != "" {
				detail["model"] = model
			}
			s.auditUserP(p, audit.ActionSessionStart, startErr, detail)
		})
	}
	wg.Wait()

	started := make([]map[string]any, 0, len(out))
	failed := make([]map[string]any, 0)
	for _, row := range out {
		if row.err != nil {
			failed = append(failed, map[string]any{"number": row.n, "error": row.err.Error()})
			continue
		}
		started = append(started, map[string]any{
			"number":    row.n,
			"sessionId": row.res.ThreadID,
			"status":    string(row.res.Status),
			"queuePos":  row.res.QueuePos,
			"created":   row.res.Created,
			"url":       s.sessionPublicURL(row.res.ThreadID),
		})
	}
	if len(started) > 0 {
		s.invalidateIssueListCache(project, ref.Owner, ref.Repo)
	}
	if len(started) == 0 {
		msg := "No fix sessions started"
		if len(failed) > 0 {
			parts := make([]string, 0, len(failed))
			for _, f := range failed {
				parts = append(parts, fmt.Sprintf("#%v: %s", f["number"], f["error"]))
			}
			msg = strings.Join(parts, "; ")
		}
		return nil, errors.New(msg)
	}
	return map[string]any{
		"ok": true, "project": project, "owner": ref.Owner, "repo": ref.Repo,
		"started": started, "failed": failed, "count": len(started),
	}, nil
}

func userMCPQueueJSON(items []bot.QueueItem) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		out = append(out, map[string]any{
			"taskId":     it.TaskID,
			"authorId":   it.AuthorID,
			"authorName": it.AuthorName,
			"mode":       it.Mode,
			"intent":     it.Intent,
			"position":   it.Position,
			"prompt":     it.Prompt,
			"editable":   it.Editable,
			"files":      append([]string{}, it.Files...),
		})
	}
	return out
}

func userMCPCatalogReposJSON(catalog []config.GitHubRepoRef) []map[string]any {
	out := make([]map[string]any, 0, len(catalog))
	for _, ref := range catalog {
		out = append(out, map[string]any{"owner": ref.Owner, "repo": ref.Repo})
	}
	return out
}

// parseIssueNumbers dedupes positive ints from form multi-values (order preserved).
func parseIssueNumbers(raw []string) ([]int, error) {
	seen := make(map[int]struct{}, len(raw))
	out := make([]int, 0, len(raw))
	for _, s := range raw {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("invalid issue number %q", s)
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	return out, nil
}
