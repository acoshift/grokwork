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

	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/iosdevice"
	"github.com/acoshift/grokwork/internal/logintoken"
	"github.com/acoshift/grokwork/internal/nextstep"
	"github.com/acoshift/grokwork/internal/projmemory"
	"github.com/acoshift/grokwork/internal/schedule"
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

// userAPIHandler is one signed-in JSON endpoint: the principal is whoever the
// mount's auth wrapper put on the request.
type userAPIHandler func(http.ResponseWriter, *http.Request, userMCPPrincipal)

// userAPIMount returns a route registrar for one mount of the signed-in JSON API.
// Patterns are "METHOD /path" relative to prefix.
func userAPIMount(mux *http.ServeMux, prefix string, auth func(http.Handler) http.Handler) func(string, userAPIHandler) {
	return func(pattern string, fn userAPIHandler) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.Handle(method+" "+prefix+path, auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fn(w, r, userMCPPrincipalFrom(r.Context()))
		})))
	}
}

// registerUserAPI mounts the API for native clients, which send a gl_ Bearer.
func (s *Server) registerUserAPI(mux *http.ServeMux) {
	h := userAPIMount(mux, "/api/user/v1", s.requireUserAPIBearer)
	h("GET /whoami", s.userAPIWhoami)
	s.registerUserAPIRoutes(h)

	// Push devices belong to a login token, so only this mount has them.
	h("PUT /devices/{deviceId}", s.userAPIDevicePut)
	h("DELETE /devices/{deviceId}", s.userAPIDeviceDelete)
	h("PUT /devices/{deviceId}/live-activity", s.userAPILiveActivityPut)
	h("DELETE /devices/{deviceId}/live-activity", s.userAPILiveActivityDelete)
}

// registerUserAPIRoutes lists every endpoint the native and browser mounts
// share. A route added here is on both.
func (s *Server) registerUserAPIRoutes(h func(string, userAPIHandler)) {
	h("GET /account", s.userAPIAccount)
	h("GET /account/settings", s.userAPIAccountSettings)
	h("POST /account/settings/cursor-key", s.userAPICursorKeySet)
	h("POST /account/settings/cursor-key/clear", s.userAPICursorKeyClear)
	h("GET /projects", s.userAPIProjects)
	h("GET /projects/{project}", s.userAPIProjectGet)
	h("GET /projects/{project}/models", s.userAPIModels)
	h("GET /projects/{project}/mentions", s.userAPIMentions)
	h("GET /projects/{project}/skills", s.userAPIProjectSkills)
	h("GET /projects/{project}/mention-files", s.userAPIMentionFiles)
	h("GET /today", s.userAPIToday)
	h("GET /projects/{project}/today", s.userAPITodayScoped)
	h("GET /inbox", s.userAPIInbox)
	h("POST /inbox/read", s.userAPIInboxRead)
	h("GET /projects/{project}/people", s.userAPIPeople)
	h("POST /projects/{project}/messages", s.userAPIMessageNew)
	h("GET /messages", s.userAPIMessages)
	h("GET /messages/{id}", s.userAPIMessageGet)
	h("GET /messages/{id}/files/{file}", s.userAPIMessageFile)
	h("POST /messages/{id}/reply", s.userAPIMessageReply)
	h("POST /messages/{id}/update", s.userAPIMessageUpdate)
	h("POST /messages/{id}/answer", s.userAPIHandOverAnswer)
	h("GET /sessions/{sessionId}/handover", s.userAPIHandOverGet)
	h("POST /sessions/{sessionId}/handover", s.userAPIHandOverOffer)
	h("POST /account/settings/message-discord", s.userAPIMessageDiscord)
	h("GET /search", s.userAPISearch)
	h("POST /refs", s.userAPIRefs)
	h("GET /repos", s.userAPIRepos)
	h("GET /people", s.userAPIPictures)
	h("GET /people/{id}/picture", s.userAPIPicture)
	h("GET /reviews", s.userAPIReviews)
	h("GET /history", s.userAPIHistoryList)
	h("GET /history/{sessionId}", s.userAPIHistoryDetail)
	h("GET /spend", s.userAPISpend)
	h("GET /projects/{project}/spend", s.userAPISpend)
	h("GET /weekly", s.userAPIWeekly)
	h("POST /weekly/notice", s.userAPIWeeklyNoticeSet)
	h("GET /sessions", s.userAPISessions)
	h("GET /projects/{project}/sessions", s.userAPISessionsScoped)
	h("GET /sessions/{sessionId}", s.userAPISessionGet)
	h("GET /sessions/{sessionId}/status", s.userAPISessionStatus)
	h("GET /sessions/{sessionId}/live", s.userAPISessionLive)
	h("POST /projects/{project}/sessions", s.userAPISessionStart)
	h("POST /sessions/{sessionId}/continue", s.userAPISessionContinue)
	h("POST /sessions/{sessionId}/cancel", s.userAPISessionCancel)
	h("POST /sessions/{sessionId}/reset", s.userAPISessionReset)
	h("POST /sessions/{sessionId}/dequeue", s.userAPISessionDequeue)
	h("POST /sessions/{sessionId}/queue/edit", s.userAPISessionQueueEdit)
	h("POST /sessions/{sessionId}/claim", s.userAPISessionClaim)
	h("POST /sessions/{sessionId}/label", s.userAPISessionLabel)
	h("POST /sessions/{sessionId}/verify", s.userAPISessionVerify)
	h("POST /sessions/{sessionId}/ship", s.userAPISessionShip)
	h("POST /sessions/{sessionId}/goal", s.userAPISessionGoal)
	h("POST /sessions/{sessionId}/watch", s.userAPISessionWatch)
	h("POST /sessions/{sessionId}/unwatch", s.userAPISessionUnwatch)
	h("POST /sessions/{sessionId}/questions/{qid}/answer", s.userAPISessionQuestionAnswer)
	h("GET /sessions/{sessionId}/diff", s.userAPISessionDiff)
	h("GET /sessions/{sessionId}/turns/{n}/files/{name}", s.userAPISessionTurnFile)
	h("GET /sessions/{sessionId}/run/files/{name}", s.userAPISessionRunFile)
	h("GET /sessions/{sessionId}/artifacts/{name}", s.userAPISessionArtifact)

	h("GET /cases", s.userAPICases)
	h("GET /projects/{project}/cases", s.userAPICasesScoped)
	h("GET /cases/{key}", s.userAPICaseGet)
	h("POST /projects/{project}/cases", s.userAPICaseCreate)
	h("POST /sessions/{sessionId}/case/escalate", s.userAPICaseEscalate)
	h("POST /sessions/{sessionId}/case/answer", s.userAPICaseAnswer)
	h("POST /sessions/{sessionId}/case/close", s.userAPICaseClose)
	h("POST /sessions/{sessionId}/case/reopen", s.userAPICaseReopen)
	h("POST /sessions/{sessionId}/case/customer-update", s.userAPICaseCustomerUpdate)
	h("POST /sessions/{sessionId}/case/link", s.userAPICaseLink)
	h("POST /sessions/{sessionId}/case/unlink", s.userAPICaseUnlink)

	h("GET /agent-chats", s.userAPIAgentChats)
	h("GET /projects/{project}/agent", s.userAPIProjectAgentGet)
	h("POST /projects/{project}/agent", s.userAPIProjectAgentPost)
	h("GET /projects/{project}/agent/turns/{n}/files/{name}", s.userAPIProjectAgentTurnFile)
	h("GET /projects/{project}/agent/run/files/{name}", s.userAPIProjectAgentRunFile)
	h("POST /projects/{project}/agent/cancel", s.userAPIProjectAgentCancel)
	h("POST /projects/{project}/agent/new", s.userAPIProjectAgentNew)
	h("POST /projects/{project}/agent/read", s.userAPIProjectAgentRead)
	h("POST /projects/{project}/agent/queue/remove", s.userAPIProjectAgentQueueRemove)
	h("POST /projects/{project}/agent/queue/edit", s.userAPIProjectAgentQueueEdit)
	h("POST /projects/{project}/agent/steps/clear", s.userAPINextStepsClear)
	h("POST /projects/{project}/agent/steps/{step}/start", s.userAPINextStepStart)
	h("POST /projects/{project}/agent/steps/{step}/cancel", s.userAPINextStepCancel)
	h("GET /projects/{project}/github-images", s.userAPIGitHubImage)

	h("GET /projects/{project}/issues", s.userAPIIssues)
	h("GET /projects/{project}/issues/{n}", s.userAPIIssueGet)
	h("POST /projects/{project}/issues", s.userAPIIssueCreate)
	h("POST /projects/{project}/issues/fix", s.userAPIIssuesBulkFix)
	h("POST /projects/{project}/issues/{n}/comments", s.userAPIIssueComment)
	h("POST /projects/{project}/issues/{n}/close", s.userAPIIssueClose)
	h("POST /projects/{project}/issues/{n}/fix", s.userAPIIssueFix)
	h("POST /projects/{project}/issues/{n}/implement", s.userAPIIssueImplement)
	h("POST /projects/{project}/issues/{n}/plan", s.userAPIIssuePlan)
	h("POST /projects/{project}/issues/{n}/items/start", s.userAPIIssueItemStart)
	h("GET /projects/{project}/linear", s.userAPILinearList)
	h("GET /projects/{project}/linear/{identifier}", s.userAPILinearGet)
	h("POST /projects/{project}/linear/{identifier}/fix", s.userAPILinearFix)
	h("GET /projects/{project}/clickup", s.userAPIClickUpList)
	h("GET /projects/{project}/clickup/{id}", s.userAPIClickUpGet)
	h("POST /projects/{project}/clickup/{id}/fix", s.userAPIClickUpFix)
	h("GET /projects/{project}/errors", s.userAPIErrorsList)
	h("GET /projects/{project}/errors/{src}/{id}", s.userAPIErrorGet)
	h("POST /projects/{project}/errors/{src}/{id}/investigate", s.userAPIErrorInvestigate)
	h("POST /projects/{project}/errors/{src}/{id}/fix", s.userAPIErrorFix)
	h("POST /projects/{project}/errors/{src}/{id}/resolve", s.userAPIErrorResolve)

	h("GET /ship", s.userAPIShip)
	h("GET /projects/{project}/ship", s.userAPIShipScoped)
	h("GET /projects/{project}/ready-notices", s.userAPIReadyNotices)
	h("POST /projects/{project}/ready-notices", s.userAPIReadyNoticesSet)
	h("GET /projects/{project}/reviews", s.userAPIReviewsScoped)
	h("GET /prs/{owner}/{repo}/{n}", s.userAPIPRGet)
	h("GET /prs/{owner}/{repo}/{n}/diff", s.userAPIPRDiff)
	h("POST /prs/{owner}/{repo}/{n}/comments", s.userAPIPRComment)
	h("POST /prs/{owner}/{repo}/{n}/close", s.userAPIPRClose)
	h("POST /prs/{owner}/{repo}/{n}/reviews", s.userAPIPRTeamReview)
	h("POST /prs/{owner}/{repo}/{n}/github-reviews", s.userAPIPRGitHubReview)
	h("POST /prs/{owner}/{repo}/{n}/review-requests", s.userAPIPRReviewRequest)
	h("POST /prs/{owner}/{repo}/{n}/review-requests/cancel", s.userAPIPRReviewCancel)
	h("POST /prs/{owner}/{repo}/{n}/agent-review", s.userAPIPRAgentReview)
	h("POST /prs/{owner}/{repo}/{n}/quick-review", s.userAPIPRQuickReview)
	h("POST /prs/{owner}/{repo}/{n}/fix-findings", s.userAPIPRFixFindings)
	h("POST /prs/{owner}/{repo}/{n}/address-ci", s.userAPIPRAddressCI)
	h("POST /prs/{owner}/{repo}/{n}/address-review", s.userAPIPRAddressReview)
	h("POST /prs/{owner}/{repo}/{n}/ask", s.userAPIPRAsk)
	h("GET /prs/{owner}/{repo}/{n}/ask", s.userAPIPRAskGet)
	h("POST /prs/{owner}/{repo}/{n}/resolve-conflicts", s.userAPIPRResolveConflicts)
	h("POST /prs/{owner}/{repo}/{n}/update-branch", s.userAPIPRUpdateBranch)
	h("POST /prs/{owner}/{repo}/{n}/merge", s.userAPIPRMerge)
	h("POST /prs/{owner}/{repo}/{n}/merge/cancel", s.userAPIPRMergeCancel)

	h("GET /projects/{project}/commits", s.userAPICommitsList)
	h("GET /projects/{project}/commits/{sha}", s.userAPICommitGet)
	h("GET /projects/{project}/commits/{sha}/diff", s.userAPICommitDiff)
	h("POST /projects/{project}/commits/fetch", s.userAPICommitsFetch)
	h("POST /projects/{project}/commits/{sha}/review", s.userAPICommitReview)
	h("POST /projects/{project}/commits/{sha}/revert", s.userAPICommitRevert)
	h("POST /projects/{project}/commits/cherrypick", s.userAPICherryPick)
	h("POST /projects/{project}/commits/force-push", s.userAPIForcePush)
	h("GET /projects/{project}/cherrypick/{id}", s.userAPICherryPickJob)
	h("POST /projects/{project}/cherrypick/{id}/file", s.userAPICherryPickFile)
	h("POST /projects/{project}/cherrypick/{id}/ours", s.userAPICherryPickOurs)
	h("POST /projects/{project}/cherrypick/{id}/theirs", s.userAPICherryPickTheirs)
	h("POST /projects/{project}/cherrypick/{id}/continue", s.userAPICherryPickContinue)
	h("POST /projects/{project}/cherrypick/{id}/abort", s.userAPICherryPickAbort)
	h("POST /projects/{project}/cherrypick/{id}/suggest", s.userAPICherryPickSuggest)
	h("GET /projects/{project}/code", s.userAPICodeList)
	h("GET /projects/{project}/code/file", s.userAPICodeRead)
	h("GET /projects/{project}/code/raw", s.userAPICodeRaw)
	h("POST /projects/{project}/code/fetch", s.userAPICodeFetch)

	h("GET /counts", s.userAPICounts)
	h("GET /running", s.userAPIRunning)
	h("GET /deploys", s.userAPIDeploysBoard)
	h("GET /projects/{project}/deploys", s.userAPIDeployList)
	h("GET /projects/{project}/deploys/preview", s.userAPIDeployPreview)
	h("GET /projects/{project}/deploys/{runId}", s.userAPIDeployGet)
	h("GET /projects/{project}/deploys/{runId}/log", s.userAPIDeployLog)
	h("POST /projects/{project}/deploys", s.userAPIDeployTrigger)
	h("POST /projects/{project}/deploys/{runId}/ask", s.userAPIDeployAsk)
	h("POST /projects/{project}/deploys/{runId}/cancel", s.userAPIDeployCancel)
	h("POST /projects/{project}/deploys/{runId}/redeploy", s.userAPIDeployRedeploy)
	h("POST /projects/{project}/deploys/generate", s.userAPIDeployGenerate)
	h("GET /projects/{project}/actions", s.userAPIActionsList)
	h("GET /projects/{project}/actions/runs/{runId}", s.userAPIActionsRun)
	h("GET /projects/{project}/actions/runs/{runId}/job", s.userAPIActionsJobLog)
	h("POST /projects/{project}/actions/runs/{runId}/fix", s.userAPIActionsFix)
	h("POST /projects/{project}/actions/runs/{runId}/rerun", s.userAPIActionsRerun)
	h("POST /projects/{project}/actions/dispatch", s.userAPIActionsDispatch)
	h("GET /projects/{project}/checks", s.userAPIChecksList)
	h("GET /projects/{project}/checks-file", s.userAPIChecksFile)
	h("POST /projects/{project}/checks-file", s.userAPIChecksFileWrite)
	h("GET /projects/{project}/checks/{id}", s.userAPIChecksGet)
	h("GET /projects/{project}/checks/{id}/log", s.userAPIChecksLog)
	h("POST /projects/{project}/checks/{id}/stop", s.userAPIChecksStop)
	h("POST /prs/{owner}/{repo}/{n}/checks", s.userAPIPRChecksRun)
	h("GET /projects/{project}/schedules", s.userAPISchedule(usermcp.ToolSchedulesList))
	h("POST /projects/{project}/schedules", s.userAPISchedule(usermcp.ToolScheduleSave))
	h("POST /projects/{project}/schedules/{id}", s.userAPISchedule(usermcp.ToolScheduleSave))
	h("POST /projects/{project}/schedules/{id}/pause", s.userAPISchedule(usermcp.ToolSchedulePause))
	h("POST /projects/{project}/schedules/{id}/resume", s.userAPISchedule(usermcp.ToolScheduleResume))
	h("POST /projects/{project}/schedules/{id}/run", s.userAPISchedule(usermcp.ToolScheduleRun))
	h("POST /projects/{project}/schedules/{id}/delete", s.userAPISchedule(usermcp.ToolScheduleDelete))
	h("GET /projects/{project}/memory", s.userAPIMemoryList)
	h("GET /projects/{project}/memory/{name}", s.userAPIMemoryRead)
	h("GET /projects/{project}/memory-suggestions", s.userAPISuggestedNotes)
	h("POST /projects/{project}/memory-suggestions", s.userAPISuggestedNotesChange(s.suggestNotes))
	h("POST /projects/{project}/memory-suggestions/{id}/keep", s.userAPISuggestedNotesChange(s.keepSuggestedNote))
	h("POST /projects/{project}/memory-suggestions/{id}/reject", s.userAPISuggestedNotesChange(s.rejectSuggestedNote))
	h("POST /projects/{project}/memory/{name}", s.userAPIMemoryChange(usermcp.ToolMemoryWrite))
	h("POST /projects/{project}/memory/{name}/delete", s.userAPIMemoryChange(usermcp.ToolMemoryDelete))
	h("POST /projects/{project}/memory/{name}/restore", s.userAPIMemoryChange(usermcp.ToolMemoryRestore))
	s.registerFolderRoutes(h)
	h("GET /projects/{project}/files", s.userAPIFilesList)
	h("GET /projects/{project}/files/download", s.userAPIFilesDownload)
	h("GET /projects/{project}/files/preview", s.userAPIFilesPreview)
	h("POST /projects/{project}/files/upload", s.userAPIFilesUpload)
	h("POST /projects/{project}/files/delete", s.userAPIFilesDelete)
	h("GET /worktrees", s.userAPIWorktrees)
	h("GET /projects/{project}/worktrees", s.userAPIWorktreesScoped)
	h("POST /worktrees/prune", s.userAPIWorktreesPrune)
	h("POST /worktrees/prune-idle", s.userAPIWorktreesPruneIdle)

	h("GET /audit", s.userAPIAuditList)
	h("GET /audit/{id}", s.userAPIAuditGet)
	h("GET /config", s.userAPIConfigGet)
	h("GET /config/skills", s.userAPIConfigSkills)
	h("GET /config/projects/{project}/grok-origin", s.userAPIGrokOriginStatus)
	h("POST /config/model-rates/official", s.userAPIConfigWrite)
	h("POST /config/{action}", s.userAPIConfigWrite)
	h("GET /config/api-tokens", s.userAPITokensList)
	h("POST /config/api-tokens", s.userAPITokensMint)
	h("POST /config/api-tokens/revoke", s.userAPITokensRevoke)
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
		if !logintoken.HasPrefix(wire) {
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
		if rec.ReadOnly {
			// Many routes here ask for nothing but a signed-in person.
			s.auditUserAPIDeny(rec.OwnerID, "", rec.ID, "read_only_token")
			writeUserAPIError(w, http.StatusForbidden, "forbidden", "a read-only token works for the user MCP only")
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
			limitUserAPIBody(w, r)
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
	if _, ok := errors.AsType[*projmemory.ConflictError](err); ok {
		writeUserAPIError(w, http.StatusConflict, "conflict", err.Error())
		return
	}
	switch {
	case bot.IsSpendLimit(err):
		writeUserAPIError(w, http.StatusConflict, "spend_limit", err.Error())
	case errors.Is(err, errUserMCPNotFound), errors.Is(err, projmemory.ErrNoNote), errors.Is(err, projmemory.ErrNoSuggestion), errors.Is(err, schedule.ErrNotFound), errors.Is(err, nextstep.ErrNotFound), errors.Is(err, checks.ErrNoRun):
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

// limitUserAPIBody bounds the body of a request. One that can carry files may take as
// long as it needs while bytes keep coming: the server's ReadTimeout covers a whole
// request, and a photo over a slow phone connection needs longer.
func limitUserAPIBody(w http.ResponseWriter, r *http.Request) {
	limit := userAPIBodyLimit(r)
	if limit > userAPIJSONLimit {
		r.Body = struct {
			io.Reader
			io.Closer
		}{&idleTimeoutReader{r: r.Body, rc: http.NewResponseController(w)}, r.Body}
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
}

func userAPIBodyLimit(r *http.Request) int64 {
	if r != nil && r.Method == http.MethodPost {
		path := r.URL.Path
		if strings.HasSuffix(path, "/files/upload") || strings.HasSuffix(path, "/folder/upload") {
			return userAPIUploadLimit
		}
		// Start, continue, and case create may carry the same staged attachments
		// as the web multipart forms, and so may a message to people or to a project's
		// agent, and a question on a pull request. 50 MiB decoded plus base64 framing.
		if strings.HasSuffix(path, "/continue") || strings.HasSuffix(path, "/handover") ||
			(strings.Contains(path, "/messages/") && strings.HasSuffix(path, "/reply")) ||
			(strings.Contains(path, "/prs/") && strings.HasSuffix(path, "/ask")) ||
			(strings.Contains(path, "/projects/") && (strings.HasSuffix(path, "/agent") || strings.HasSuffix(path, "/sessions") || strings.HasSuffix(path, "/cases") || strings.HasSuffix(path, "/messages"))) {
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
