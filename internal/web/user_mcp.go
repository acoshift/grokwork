package web

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/logintoken"
	"github.com/acoshift/grokwork/internal/usermcp"
)

type userMCPCtxKey int

const (
	userMCPPrincipalKey userMCPCtxKey = 1
	userMCPOriginKey    userMCPCtxKey = 2 // scheme://host the caller reached us on
)

// userMCPPrincipal is the per-request identity for grokwork-user MCP.
// It is not a cookie session: no CSRF, no TokenLogin, no sliding TTL.
type userMCPPrincipal struct {
	ActorID     string
	DisplayName string
	Role        config.WebRole
	TokenID     string
	Source      string // audit detail.source; empty means user-mcp
	// ReadOnly is a call with a read-only token. Its Role is viewer, so every check
	// of the role holds: read the role again only through userMCPRole.
	ReadOnly bool
	// via is bot.Actor.Via for what starts in p's name without p asking now. Empty is
	// a person's own call.
	via string
	// chatID and chatFiles are files of a project agent's chat that go along with the work
	// this call starts (claimUserMCPUploads). Only projectAgentCall sets them.
	chatID    string
	chatFiles []string
}

// userMCPRole is the web role that p has now. A read-only token never has more than
// viewer, whatever its owner may do.
func (s *Server) userMCPRole(p userMCPPrincipal) (config.WebRole, bool) {
	role, ok := s.cfg.ResolveWebRoleForConfig(p.ActorID)
	if ok && p.ReadOnly {
		role = config.WebRoleViewer
	}
	return role, ok
}

func (p userMCPPrincipal) auditSource() string {
	if strings.TrimSpace(p.Source) != "" {
		return p.Source
	}
	return "user-mcp"
}

// isUserMCP reports a call from the user MCP itself. The JSON API and the project
// agent share its handlers but do not have all of its tools.
func (p userMCPPrincipal) isUserMCP() bool { return p.auditSource() == "user-mcp" }

// isAgent reports a call from an agent, which believes an answer that a person
// would see is about another branch or repository.
func (p userMCPPrincipal) isAgent() bool {
	return p.isUserMCP() || p.auditSource() == projectAgentSource
}

// actorVia is bot.Actor.Via. The web app, the JSON API, and the project agent keep
// the default.
func (p userMCPPrincipal) actorVia() string {
	if p.via != "" {
		return p.via
	}
	if p.isUserMCP() {
		return bot.ViaMCP
	}
	return ""
}

func (s *Server) userMCPEnabled() bool {
	return s != nil && s.cfg != nil && s.cfg.UserMCPEnabled() && s.cfg.WebAuthEnabled()
}

func (s *Server) userMCPGates(p userMCPPrincipal) usermcp.Gates {
	return usermcp.Gates{
		Role:          p.Role,
		ReadOnly:      p.ReadOnly,
		StartSessions: s.cfg.FeatureStartSessions(),
		GitHubWrites:  s.cfg.FeatureGitHubWrites(),
		Merge:         s.cfg.FeatureMerge(),
		PRReviews:     s.cfg.FeaturePRReviews(),
		Deploy:        s.cfg.FeatureDeploy(),
		Storage:       s.cfg.FeatureStorage(),
		ProjectAgent:  s.cfg.FeatureProjectAgent(),
		GrokBuildHook: s.bot.GrokBuildWakeAllowed(p.ActorID),
		Webhook:       s.cfg.SessionWebhookEnabled(),
	}
}

func (s *Server) registerUserMCP(mux *http.ServeMux) {
	h := s.requireLoginTokenBearer(http.HandlerFunc(s.serveUserMCP))
	mux.Handle("POST /mcp/user", h)
	mux.Handle("GET /mcp/user", h)
	// No Bearer: the MCP client keeps its token away from the agent, so the
	// one-time id in the path is the credential. See user_mcp_uploads.go and
	// user_mcp_downloads.go.
	mux.HandleFunc("PUT /mcp/user/uploads/{id}", s.putUserMCPUpload)
	mux.HandleFunc("GET /mcp/user/downloads/{id}", s.getUserMCPDownload)
}

func (s *Server) serveUserMCP(w http.ResponseWriter, r *http.Request) {
	// Origin is not checked, though MCP asks for it against DNS rebinding: a page
	// in a browser has no login token to send, and cookies are ignored here.
	p := userMCPPrincipalFrom(r.Context())
	groups, err := usermcp.ParseGroups(r.URL.Query().Get("tools"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	h := &usermcp.Handler{
		List: func(ctx context.Context) []usermcp.ToolDef {
			return usermcp.InGroups(usermcp.ToolsFor(s.userMCPGates(p)), groups)
		},
		Call: func(ctx context.Context, name string, args map[string]any) (any, error) {
			return s.callUserMCPToolOnce(context.WithValue(ctx, userMCPOriginKey, requestOrigin(r)), p, name, args)
		},
		Done: func(c usermcp.CallStats) { logUserMCPCall(p.ActorID, c) },
	}
	h.ServeHTTP(w, r)
}

// logUserMCPCall writes one line per tool call, to see which tools are used, how
// slow they are, and how much they return. Arguments, results, and error text can
// carry customer data, so only the kind of error is written.
func logUserMCPCall(actor string, c usermcp.CallStats) {
	log.Printf("user-mcp call: tool=%s actor=%q duration=%s bytes=%d result=%s",
		c.Tool, actor, c.Duration.Round(time.Millisecond), c.Bytes, userMCPErrorClass(c))
}

func userMCPErrorClass(c usermcp.CallStats) string {
	switch err := c.Err; {
	case err == nil:
		return "ok"
	case c.Tool == "unknown":
		return "unknown_tool"
	case errors.Is(err, errUserMCPNotFound):
		return "not_found"
	case errors.Is(err, errUserMCPForbidden), errors.Is(err, errControlForbidden):
		return "forbidden"
	case errors.Is(err, errRateLimited):
		return "rate_limited"
	case errors.Is(err, bot.ErrPickerRequired):
		return "needs_choice"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "canceled"
	default:
		return "error"
	}
}

// userMCPPickerError tells an agent how to answer "several sessions work on
// this". People see the same refusal in the apps, which offer the choice.
func userMCPPickerError(p userMCPPrincipal, err error, hits []bot.IssueSessionHit) error {
	if !errors.Is(err, bot.ErrPickerRequired) || len(hits) == 0 {
		return err
	}
	if !p.isAgent() {
		return err
	}
	ids := make([]string, len(hits))
	for i, h := range hits {
		ids[i] = h.ThreadID
	}
	return fmt.Errorf("%w. Pass threadId (one of %s) to continue one, or forceNew true to start another", err, strings.Join(ids, ", "))
}

// requireLoginTokenBearer admits a login token, read-only ones (gr_) included, as
// Authorization Bearer on /mcp/user only. Cookies are ignored. Success does not mint a session
// or Set-Cookie. Role is re-resolved on every request.
func (s *Server) requireLoginTokenBearer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.userMCPEnabled() {
			http.NotFound(w, r)
			return
		}
		if s.loginTokens == nil {
			s.auditUserMCPDeny(audit.ActorAnonymous, "", "", "bad_token")
			writeUserMCPUnauthorized(w)
			return
		}
		hdr := r.Header.Get("Authorization")
		scheme, rest, ok := strings.Cut(hdr, " ")
		wire := strings.TrimSpace(rest)
		if !ok || !strings.EqualFold(scheme, "Bearer") || wire == "" {
			s.auditUserMCPDeny(audit.ActorAnonymous, "", "", "missing_bearer")
			writeUserMCPUnauthorized(w)
			return
		}
		// Prefix check first: a gw_ machine token is never passed to
		// apitoken.Authenticate, and another secret is never tried as login.
		if !logintoken.HasPrefix(wire) {
			s.auditUserMCPDeny(audit.ActorAnonymous, "", "", "bad_token")
			writeUserMCPUnauthorized(w)
			return
		}
		rec, err := s.loginTokens.Authenticate(wire)
		if err != nil {
			s.auditUserMCPDeny(audit.ActorAnonymous, "", logintoken.AuthTokenID(err), "bad_token")
			writeUserMCPUnauthorized(w)
			return
		}
		actor := rec.OwnerID
		if s.identity != nil {
			actor = s.identity.Canonical(rec.OwnerID)
		}
		p := userMCPPrincipal{ActorID: actor, TokenID: rec.ID, ReadOnly: rec.ReadOnly}
		role, ok := s.userMCPRole(p)
		if !ok {
			s.auditUserMCPDeny(actor, "", rec.ID, "not_authorized")
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		p.DisplayName, _ = s.loginTokenProfile(actor)
		p.Role = role
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userMCPPrincipalKey, p)))
	})
}

func userMCPPrincipalFrom(ctx context.Context) userMCPPrincipal {
	p, _ := ctx.Value(userMCPPrincipalKey).(userMCPPrincipal)
	return p
}

func writeUserMCPUnauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="grokwork-user"`)
	http.Error(w, "unauthorized", http.StatusUnauthorized)
}

func (s *Server) auditUserMCPDeny(actor, role, tokenID, reason string) {
	s.auditUserMCP(actor, role, audit.ActionAccessDeny, errors.New(reason), map[string]any{
		"reason": reason,
	}, tokenID)
}

func (s *Server) auditUserP(p userMCPPrincipal, action string, err error, detail map[string]any) {
	if detail == nil {
		detail = map[string]any{}
	}
	detail["source"] = p.auditSource()
	if p.ReadOnly {
		detail["readOnly"] = true
	}
	if p.via != "" {
		detail["via"] = p.via
	}
	if detail["origin"] == "user-mcp" {
		// Handlers shared with the user API and the project agent name the MCP.
		detail["origin"] = p.auditSource()
	}
	s.auditUserMCP(p.ActorID, string(p.Role), action, err, detail, p.TokenID)
}

func (s *Server) auditUserMCP(actor, role, action string, err error, detail map[string]any, tokenID string) {
	if s == nil || s.audit == nil {
		return
	}
	if detail == nil {
		detail = map[string]any{}
	}
	if _, ok := detail["source"]; !ok {
		detail["source"] = "user-mcp"
	}
	if id := safeTokenID(tokenID); id != "" {
		detail["tokenId"] = id
	}
	if strings.TrimSpace(actor) == "" {
		actor = audit.ActorAnonymous
	}
	ev := audit.Event{
		Action: action,
		Actor:  actor,
		Role:   role,
		Detail: detail,
		OK:     err == nil,
	}
	if err != nil {
		ev.Error = err.Error()
	}
	_ = s.audit.Append(ev)
}
