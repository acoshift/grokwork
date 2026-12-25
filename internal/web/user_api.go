package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/config"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/iosdevice"
	"github.com/acoshift/grokwork/internal/logintoken"
	"github.com/acoshift/grokwork/internal/usermcp"
)

const (
	userAPIJSONLimit = 1 << 20
	// userAPIUploadLimit covers a 50 MiB file plus base64 expansion and JSON
	// framing. Ordinary writes stay on userAPIJSONLimit.
	userAPIUploadLimit    = maxFileUploadBytes + maxFileUploadBytes/3 + (1 << 20)
	userAPIAuthFailMax    = 20
	userAPIAuthFailWindow = time.Minute
	userAPISource         = "user-api"
)

// userAPIAuthLimiter counts failed Bearer attempts per client IP.
type userAPIAuthLimiter struct {
	mu     sync.Mutex
	hits   map[string][]time.Time
	max    int
	window time.Duration
	now    func() time.Time
}

func newUserAPIAuthLimiter() *userAPIAuthLimiter {
	return &userAPIAuthLimiter{
		hits:   map[string][]time.Time{},
		max:    userAPIAuthFailMax,
		window: userAPIAuthFailWindow,
		now:    time.Now,
	}
}

func (l *userAPIAuthLimiter) blocked(ip string) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.pruneLocked(ip)) >= l.max
}

func (l *userAPIAuthLimiter) fail(ip string) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.pruneLocked(ip)
	l.hits[ip] = append(kept, l.now())
}

func (l *userAPIAuthLimiter) pruneLocked(ip string) []time.Time {
	cut := l.now().Add(-l.window)
	prev := l.hits[ip]
	kept := prev[:0]
	for _, t := range prev {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(l.hits, ip)
		return nil
	}
	l.hits[ip] = kept
	return kept
}

func (s *Server) userAPIEnabled() bool {
	return s != nil && s.cfg != nil && s.cfg.UserAPIEnabled() && s.cfg.WebAuthEnabled()
}

func (s *Server) userAPIAuthLimit() *userAPIAuthLimiter {
	if s.userAPILimit == nil {
		s.userAPILimit = newUserAPIAuthLimiter()
	}
	return s.userAPILimit
}

func (s *Server) registerUserAPI(mux *http.ServeMux) {
	h := func(fn func(http.ResponseWriter, *http.Request, userMCPPrincipal)) http.Handler {
		return s.requireUserAPIBearer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fn(w, r, userMCPPrincipalFrom(r.Context()))
		}))
	}
	mux.Handle("GET /api/user/v1/whoami", h(s.userAPIWhoami))
	mux.Handle("GET /api/user/v1/account", h(s.userAPIAccount))
	mux.Handle("GET /api/user/v1/account/settings", h(s.userAPIAccountSettings))
	mux.Handle("POST /api/user/v1/account/settings/cursor-key", h(s.userAPICursorKeySet))
	mux.Handle("POST /api/user/v1/account/settings/cursor-key/clear", h(s.userAPICursorKeyClear))
	mux.Handle("GET /api/user/v1/projects", h(s.userAPIProjects))
	mux.Handle("GET /api/user/v1/projects/{project}", h(s.userAPIProjectGet))
	mux.Handle("GET /api/user/v1/projects/{project}/models", h(s.userAPIModels))
	mux.Handle("GET /api/user/v1/today", h(s.userAPIToday))
	mux.Handle("GET /api/user/v1/projects/{project}/today", h(s.userAPITodayScoped))
	mux.Handle("GET /api/user/v1/inbox", h(s.userAPIInbox))
	mux.Handle("POST /api/user/v1/inbox/read", h(s.userAPIInboxRead))
	mux.Handle("GET /api/user/v1/search", h(s.userAPISearch))
	mux.Handle("GET /api/user/v1/reviews", h(s.userAPIReviews))
	mux.Handle("GET /api/user/v1/history", h(s.userAPIHistoryList))
	mux.Handle("GET /api/user/v1/history/{sessionId}", h(s.userAPIHistoryDetail))
	mux.Handle("GET /api/user/v1/spend", h(s.userAPISpend))
	mux.Handle("GET /api/user/v1/projects/{project}/spend", h(s.userAPISpend))
	mux.Handle("GET /api/user/v1/sessions", h(s.userAPISessions))
	mux.Handle("GET /api/user/v1/projects/{project}/sessions", h(s.userAPISessionsScoped))
	mux.Handle("GET /api/user/v1/sessions/{sessionId}", h(s.userAPISessionGet))
	mux.Handle("GET /api/user/v1/sessions/{sessionId}/status", h(s.userAPISessionStatus))
	mux.Handle("GET /api/user/v1/sessions/{sessionId}/live", h(s.userAPISessionLive))
	mux.Handle("POST /api/user/v1/projects/{project}/sessions", h(s.userAPISessionStart))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/continue", h(s.userAPISessionContinue))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/cancel", h(s.userAPISessionCancel))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/reset", h(s.userAPISessionReset))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/dequeue", h(s.userAPISessionDequeue))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/claim", h(s.userAPISessionClaim))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/label", h(s.userAPISessionLabel))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/goal", h(s.userAPISessionGoal))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/watch", h(s.userAPISessionWatch))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/unwatch", h(s.userAPISessionUnwatch))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/questions/{qid}/answer", h(s.userAPISessionQuestionAnswer))
	mux.Handle("GET /api/user/v1/sessions/{sessionId}/diff", h(s.userAPISessionDiff))
	mux.Handle("GET /api/user/v1/sessions/{sessionId}/turns/{n}/files/{name}", h(s.userAPISessionTurnFile))
	mux.Handle("GET /api/user/v1/sessions/{sessionId}/run/files/{name}", h(s.userAPISessionRunFile))
	mux.Handle("GET /api/user/v1/sessions/{sessionId}/artifacts/{name}", h(s.userAPISessionArtifact))

	mux.Handle("GET /api/user/v1/cases", h(s.userAPICases))
	mux.Handle("GET /api/user/v1/projects/{project}/cases", h(s.userAPICasesScoped))
	mux.Handle("GET /api/user/v1/cases/{key}", h(s.userAPICaseGet))
	mux.Handle("POST /api/user/v1/projects/{project}/cases", h(s.userAPICaseCreate))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/case/escalate", h(s.userAPICaseEscalate))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/case/answer", h(s.userAPICaseAnswer))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/case/close", h(s.userAPICaseClose))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/case/reopen", h(s.userAPICaseReopen))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/case/customer-update", h(s.userAPICaseCustomerUpdate))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/case/link", h(s.userAPICaseLink))
	mux.Handle("POST /api/user/v1/sessions/{sessionId}/case/unlink", h(s.userAPICaseUnlink))

	mux.Handle("GET /api/user/v1/projects/{project}/agent", h(s.userAPIProjectAgentGet))
	mux.Handle("POST /api/user/v1/projects/{project}/agent", h(s.userAPIProjectAgentPost))
	mux.Handle("POST /api/user/v1/projects/{project}/agent/cancel", h(s.userAPIProjectAgentCancel))
	mux.Handle("POST /api/user/v1/projects/{project}/agent/new", h(s.userAPIProjectAgentNew))
	mux.Handle("POST /api/user/v1/projects/{project}/agent/queue/remove", h(s.userAPIProjectAgentQueueRemove))
	mux.Handle("GET /api/user/v1/projects/{project}/github-images", h(s.userAPIGitHubImage))

	mux.Handle("GET /api/user/v1/projects/{project}/issues", h(s.userAPIIssues))
	mux.Handle("GET /api/user/v1/projects/{project}/issues/{n}", h(s.userAPIIssueGet))
	mux.Handle("POST /api/user/v1/projects/{project}/issues", h(s.userAPIIssueCreate))
	mux.Handle("POST /api/user/v1/projects/{project}/issues/fix", h(s.userAPIIssuesBulkFix))
	mux.Handle("POST /api/user/v1/projects/{project}/issues/{n}/comments", h(s.userAPIIssueComment))
	mux.Handle("POST /api/user/v1/projects/{project}/issues/{n}/close", h(s.userAPIIssueClose))
	mux.Handle("POST /api/user/v1/projects/{project}/issues/{n}/fix", h(s.userAPIIssueFix))
	mux.Handle("POST /api/user/v1/projects/{project}/issues/{n}/implement", h(s.userAPIIssueImplement))
	mux.Handle("POST /api/user/v1/projects/{project}/issues/{n}/plan", h(s.userAPIIssuePlan))
	mux.Handle("POST /api/user/v1/projects/{project}/issues/{n}/items/start", h(s.userAPIIssueItemStart))
	mux.Handle("GET /api/user/v1/projects/{project}/linear", h(s.userAPILinearList))
	mux.Handle("GET /api/user/v1/projects/{project}/linear/{identifier}", h(s.userAPILinearGet))
	mux.Handle("POST /api/user/v1/projects/{project}/linear/{identifier}/fix", h(s.userAPILinearFix))
	mux.Handle("GET /api/user/v1/projects/{project}/clickup", h(s.userAPIClickUpList))
	mux.Handle("GET /api/user/v1/projects/{project}/clickup/{id}", h(s.userAPIClickUpGet))
	mux.Handle("POST /api/user/v1/projects/{project}/clickup/{id}/fix", h(s.userAPIClickUpFix))
	mux.Handle("GET /api/user/v1/projects/{project}/errors", h(s.userAPIErrorsList))
	mux.Handle("GET /api/user/v1/projects/{project}/errors/{src}/{id}", h(s.userAPIErrorGet))
	mux.Handle("POST /api/user/v1/projects/{project}/errors/{src}/{id}/investigate", h(s.userAPIErrorInvestigate))
	mux.Handle("POST /api/user/v1/projects/{project}/errors/{src}/{id}/fix", h(s.userAPIErrorFix))
	mux.Handle("POST /api/user/v1/projects/{project}/errors/{src}/{id}/resolve", h(s.userAPIErrorResolve))

	mux.Handle("GET /api/user/v1/ship", h(s.userAPIShip))
	mux.Handle("GET /api/user/v1/projects/{project}/ship", h(s.userAPIShipScoped))
	mux.Handle("GET /api/user/v1/projects/{project}/reviews", h(s.userAPIReviewsScoped))
	mux.Handle("GET /api/user/v1/prs/{owner}/{repo}/{n}", h(s.userAPIPRGet))
	mux.Handle("GET /api/user/v1/prs/{owner}/{repo}/{n}/diff", h(s.userAPIPRDiff))
	mux.Handle("POST /api/user/v1/prs/{owner}/{repo}/{n}/comments", h(s.userAPIPRComment))
	mux.Handle("POST /api/user/v1/prs/{owner}/{repo}/{n}/close", h(s.userAPIPRClose))
	mux.Handle("POST /api/user/v1/prs/{owner}/{repo}/{n}/reviews", h(s.userAPIPRTeamReview))
	mux.Handle("POST /api/user/v1/prs/{owner}/{repo}/{n}/github-reviews", h(s.userAPIPRGitHubReview))
	mux.Handle("POST /api/user/v1/prs/{owner}/{repo}/{n}/review-requests", h(s.userAPIPRReviewRequest))
	mux.Handle("POST /api/user/v1/prs/{owner}/{repo}/{n}/review-requests/cancel", h(s.userAPIPRReviewCancel))
	mux.Handle("POST /api/user/v1/prs/{owner}/{repo}/{n}/agent-review", h(s.userAPIPRAgentReview))
	mux.Handle("POST /api/user/v1/prs/{owner}/{repo}/{n}/address-ci", h(s.userAPIPRAddressCI))
	mux.Handle("POST /api/user/v1/prs/{owner}/{repo}/{n}/address-review", h(s.userAPIPRAddressReview))
	mux.Handle("POST /api/user/v1/prs/{owner}/{repo}/{n}/ask", h(s.userAPIPRAsk))
	mux.Handle("GET /api/user/v1/prs/{owner}/{repo}/{n}/ask", h(s.userAPIPRAskGet))
	mux.Handle("POST /api/user/v1/prs/{owner}/{repo}/{n}/resolve-conflicts", h(s.userAPIPRResolveConflicts))
	mux.Handle("POST /api/user/v1/prs/{owner}/{repo}/{n}/update-branch", h(s.userAPIPRUpdateBranch))
	mux.Handle("POST /api/user/v1/prs/{owner}/{repo}/{n}/merge", h(s.userAPIPRMerge))

	mux.Handle("GET /api/user/v1/projects/{project}/commits", h(s.userAPICommitsList))
	mux.Handle("GET /api/user/v1/projects/{project}/commits/{sha}", h(s.userAPICommitGet))
	mux.Handle("GET /api/user/v1/projects/{project}/commits/{sha}/diff", h(s.userAPICommitDiff))
	mux.Handle("POST /api/user/v1/projects/{project}/commits/fetch", h(s.userAPICommitsFetch))
	mux.Handle("POST /api/user/v1/projects/{project}/commits/{sha}/review", h(s.userAPICommitReview))
	mux.Handle("POST /api/user/v1/projects/{project}/commits/{sha}/revert", h(s.userAPICommitRevert))
	mux.Handle("POST /api/user/v1/projects/{project}/commits/cherrypick", h(s.userAPICherryPick))
	mux.Handle("POST /api/user/v1/projects/{project}/commits/force-push", h(s.userAPIForcePush))
	mux.Handle("GET /api/user/v1/projects/{project}/cherrypick/{id}", h(s.userAPICherryPickJob))
	mux.Handle("POST /api/user/v1/projects/{project}/cherrypick/{id}/file", h(s.userAPICherryPickFile))
	mux.Handle("POST /api/user/v1/projects/{project}/cherrypick/{id}/ours", h(s.userAPICherryPickOurs))
	mux.Handle("POST /api/user/v1/projects/{project}/cherrypick/{id}/theirs", h(s.userAPICherryPickTheirs))
	mux.Handle("POST /api/user/v1/projects/{project}/cherrypick/{id}/continue", h(s.userAPICherryPickContinue))
	mux.Handle("POST /api/user/v1/projects/{project}/cherrypick/{id}/abort", h(s.userAPICherryPickAbort))
	mux.Handle("POST /api/user/v1/projects/{project}/cherrypick/{id}/suggest", h(s.userAPICherryPickSuggest))
	mux.Handle("GET /api/user/v1/projects/{project}/code", h(s.userAPICodeList))
	mux.Handle("GET /api/user/v1/projects/{project}/code/file", h(s.userAPICodeRead))
	mux.Handle("GET /api/user/v1/projects/{project}/code/raw", h(s.userAPICodeRaw))
	mux.Handle("POST /api/user/v1/projects/{project}/code/fetch", h(s.userAPICodeFetch))

	mux.Handle("GET /api/user/v1/deploys", h(s.userAPIDeploysBoard))
	mux.Handle("GET /api/user/v1/projects/{project}/deploys", h(s.userAPIDeployList))
	mux.Handle("GET /api/user/v1/projects/{project}/deploys/{runId}", h(s.userAPIDeployGet))
	mux.Handle("GET /api/user/v1/projects/{project}/deploys/{runId}/log", h(s.userAPIDeployLog))
	mux.Handle("POST /api/user/v1/projects/{project}/deploys", h(s.userAPIDeployTrigger))
	mux.Handle("POST /api/user/v1/projects/{project}/deploys/{runId}/cancel", h(s.userAPIDeployCancel))
	mux.Handle("POST /api/user/v1/projects/{project}/deploys/{runId}/redeploy", h(s.userAPIDeployRedeploy))
	mux.Handle("POST /api/user/v1/projects/{project}/deploys/generate", h(s.userAPIDeployGenerate))
	mux.Handle("GET /api/user/v1/projects/{project}/actions", h(s.userAPIActionsList))
	mux.Handle("GET /api/user/v1/projects/{project}/actions/runs/{runId}", h(s.userAPIActionsRun))
	mux.Handle("GET /api/user/v1/projects/{project}/actions/runs/{runId}/job", h(s.userAPIActionsJobLog))
	mux.Handle("POST /api/user/v1/projects/{project}/actions/dispatch", h(s.userAPIActionsDispatch))
	mux.Handle("GET /api/user/v1/projects/{project}/files", h(s.userAPIFilesList))
	mux.Handle("GET /api/user/v1/projects/{project}/files/download", h(s.userAPIFilesDownload))
	mux.Handle("GET /api/user/v1/projects/{project}/files/preview", h(s.userAPIFilesPreview))
	mux.Handle("POST /api/user/v1/projects/{project}/files/upload", h(s.userAPIFilesUpload))
	mux.Handle("POST /api/user/v1/projects/{project}/files/delete", h(s.userAPIFilesDelete))
	mux.Handle("GET /api/user/v1/worktrees", h(s.userAPIWorktrees))
	mux.Handle("GET /api/user/v1/projects/{project}/worktrees", h(s.userAPIWorktreesScoped))
	mux.Handle("POST /api/user/v1/worktrees/prune", h(s.userAPIWorktreesPrune))
	mux.Handle("POST /api/user/v1/worktrees/prune-idle", h(s.userAPIWorktreesPruneIdle))

	mux.Handle("GET /api/user/v1/config", h(s.userAPIConfigGet))
	mux.Handle("GET /api/user/v1/config/skills", h(s.userAPIConfigSkills))
	mux.Handle("GET /api/user/v1/config/projects/{project}/grok-origin", h(s.userAPIGrokOriginStatus))
	mux.Handle("POST /api/user/v1/config/model-rates/official", h(s.userAPIConfigWrite))
	mux.Handle("POST /api/user/v1/config/{action}", h(s.userAPIConfigWrite))
	mux.Handle("GET /api/user/v1/config/api-tokens", h(s.userAPITokensList))
	mux.Handle("POST /api/user/v1/config/api-tokens", h(s.userAPITokensMint))
	mux.Handle("POST /api/user/v1/config/api-tokens/revoke", h(s.userAPITokensRevoke))

	mux.Handle("PUT /api/user/v1/devices/{deviceId}", h(s.userAPIDevicePut))
	mux.Handle("DELETE /api/user/v1/devices/{deviceId}", h(s.userAPIDeviceDelete))
	mux.Handle("PUT /api/user/v1/devices/{deviceId}/live-activity", h(s.userAPILiveActivityPut))
	mux.Handle("DELETE /api/user/v1/devices/{deviceId}/live-activity", h(s.userAPILiveActivityDelete))
}

func (s *Server) requireUserAPIBearer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.userAPIEnabled() {
			writeUserAPIError(w, http.StatusNotFound, "not_found", "not found")
			return
		}
		ip := userAPIClientIP(r)
		if s.userAPIAuthLimit().blocked(ip) {
			s.auditUserAPIDeny(audit.ActorAnonymous, "", "", "rate_limited")
			writeUserAPIError(w, http.StatusTooManyRequests, "rate_limited", "rate limit exceeded")
			return
		}
		if s.loginTokens == nil {
			s.userAPIAuthLimit().fail(ip)
			s.auditUserAPIDeny(audit.ActorAnonymous, "", "", "bad_token")
			writeUserAPIUnauthorized(w)
			return
		}
		hdr := r.Header.Get("Authorization")
		scheme, rest, ok := strings.Cut(hdr, " ")
		wire := strings.TrimSpace(rest)
		if !ok || !strings.EqualFold(scheme, "Bearer") || wire == "" {
			s.userAPIAuthLimit().fail(ip)
			s.auditUserAPIDeny(audit.ActorAnonymous, "", "", "missing_bearer")
			writeUserAPIUnauthorized(w)
			return
		}
		if !strings.HasPrefix(wire, "gl_") {
			s.userAPIAuthLimit().fail(ip)
			s.auditUserAPIDeny(audit.ActorAnonymous, "", "", "bad_token")
			writeUserAPIUnauthorized(w)
			return
		}
		rec, err := s.loginTokens.Authenticate(wire)
		if err != nil {
			s.userAPIAuthLimit().fail(ip)
			s.auditUserAPIDeny(audit.ActorAnonymous, "", logintoken.AuthTokenID(err), "bad_token")
			writeUserAPIUnauthorized(w)
			return
		}
		actor := rec.OwnerID
		if s.identity != nil {
			actor = s.identity.Canonical(rec.OwnerID)
		}
		role, ok := s.cfg.ResolveWebRoleForConfig(actor)
		if !ok {
			s.auditUserAPIDeny(actor, "", rec.ID, "not_authorized")
			writeUserAPIError(w, http.StatusForbidden, "forbidden", "forbidden")
			return
		}
		name, _ := s.loginTokenProfile(actor)
		p := userMCPPrincipal{
			ActorID:     actor,
			DisplayName: name,
			Role:        role,
			TokenID:     rec.ID,
			Source:      userAPISource,
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			r.Body = http.MaxBytesReader(w, r.Body, userAPIBodyLimit(r))
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userMCPPrincipalKey, p)))
	})
}

// userAPIClientIP is the limiter key. The public web process does not rewrite
// RemoteAddr from forwarded headers, and web auth does not trust those headers
// either, so the user API uses the same RemoteAddr host.
func userAPIClientIP(r *http.Request) string {
	if r == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func writeUserAPIUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="grokwork-user"`)
	writeUserAPIError(w, http.StatusUnauthorized, "unauthorized", "unauthorized")
}

func writeUserAPIError(w http.ResponseWriter, status int, code, msg string) {
	writeUserAPIJSON(w, status, map[string]any{
		"error": map[string]string{"code": code, "message": msg},
	})
}

func writeUserAPIJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) auditUserAPIDeny(actor, role, tokenID, reason string) {
	s.auditUserMCP(actor, role, audit.ActionAccessDeny, errors.New(reason), map[string]any{
		"reason": reason, "source": userAPISource,
	}, tokenID)
}

func (s *Server) userAPICall(w http.ResponseWriter, r *http.Request, p userMCPPrincipal, tool string, args map[string]any) {
	if args == nil {
		args = map[string]any{}
	}
	gates := s.userMCPGates(p)
	if !usermcp.ToolAllowed(tool, gates) {
		if _, known := userMCPKnownTool(tool); !known {
			writeUserAPIError(w, http.StatusNotFound, "not_found", "not found")
			return
		}
		if userMCPFeatureOff(tool, gates) {
			s.auditUserMCP(p.ActorID, string(p.Role), audit.ActionAccessDeny, errUserMCPNotFound, map[string]any{
				"tool": tool, "reason": "feature_off", "source": p.auditSource(),
			}, p.TokenID)
			writeUserAPIError(w, http.StatusNotFound, "not_found", "not found")
			return
		}
		s.auditUserMCP(p.ActorID, string(p.Role), audit.ActionAccessDeny, errUserMCPForbidden, map[string]any{
			"tool": tool, "reason": "forbidden", "source": p.auditSource(),
		}, p.TokenID)
		writeUserAPIError(w, http.StatusForbidden, "forbidden", "forbidden")
		return
	}
	out, err := s.callUserMCPTool(r.Context(), p, tool, args)
	s.writeUserAPIResult(w, err, out)
}

func (s *Server) writeUserAPIResult(w http.ResponseWriter, err error, out any) {
	if err == nil {
		if out == nil {
			out = map[string]any{"ok": true}
		}
		writeUserAPIJSON(w, http.StatusOK, out)
		return
	}
	switch {
	case errors.Is(err, errUserMCPNotFound):
		writeUserAPIError(w, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, errUserMCPForbidden), errors.Is(err, errControlForbidden):
		writeUserAPIError(w, http.StatusForbidden, "forbidden", "forbidden")
	case errors.Is(err, errRateLimited):
		writeUserAPIError(w, http.StatusTooManyRequests, "rate_limited", "rate limit exceeded")
	default:
		msg := err.Error()
		if strings.Contains(strings.ToLower(msg), "not found") {
			writeUserAPIError(w, http.StatusNotFound, "not_found", "not found")
			return
		}
		writeUserAPIError(w, http.StatusBadRequest, "invalid_request", msg)
	}
}

func userAPIBodyLimit(r *http.Request) int64 {
	if r != nil && r.Method == http.MethodPost {
		path := r.URL.Path
		if strings.HasSuffix(path, "/files/upload") {
			return userAPIUploadLimit
		}
		// Start, continue, and case create may carry the same staged attachments
		// as the web multipart forms. 50 MiB decoded plus base64 framing.
		if strings.HasSuffix(path, "/continue") ||
			(strings.Contains(path, "/projects/") && (strings.HasSuffix(path, "/sessions") || strings.HasSuffix(path, "/cases"))) {
			return userAPIUploadLimit
		}
	}
	return userAPIJSONLimit
}

func userAPIDecode(r *http.Request) (map[string]any, error) {
	if r.Body == nil {
		return map[string]any{}, nil
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return map[string]any{}, nil
	}
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if args == nil {
		args = map[string]any{}
	}
	return args, nil
}

func userAPIQueryArgs(r *http.Request) map[string]any {
	args := map[string]any{}
	for k, vs := range r.URL.Query() {
		if len(vs) > 0 {
			args[k] = vs[0]
		}
	}
	return args
}

func userAPIMerge(dst map[string]any, src map[string]any) map[string]any {
	if dst == nil {
		dst = map[string]any{}
	}
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func (s *Server) userAPIBody(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	args, err := userAPIDecode(r)
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeUserAPIError(w, http.StatusRequestEntityTooLarge, "too_large", "request body too large")
			return nil, false
		}
		writeUserAPIError(w, http.StatusBadRequest, "invalid_request", "invalid json")
		return nil, false
	}
	return args, true
}

func (s *Server) ensureIOSDevices() *iosdevice.Store {
	if s == nil {
		return nil
	}
	if s.iosDevices != nil {
		return s.iosDevices
	}
	if s.cfg == nil || s.cfg.DataDir == "" {
		return nil
	}
	st, err := iosdevice.New(s.cfg.DataDir)
	if err != nil {
		panic("web: ios devices: " + err.Error())
	}
	s.iosDevices = st
	return st
}

func userAPIAPNsJSON(cfg *config.Config) map[string]any {
	if cfg == nil {
		return map[string]any{"enabled": false}
	}
	snap := cfg.APNsSnapshot()
	return map[string]any{
		"enabled":    cfg.APNsEnabled(),
		"teamId":     snap.TeamID,
		"keyId":      snap.KeyID,
		"bundleId":   snap.BundleID,
		"sandbox":    snap.Sandbox,
		"keyFileSet": strings.TrimSpace(snap.KeyFile) != "",
	}
}
