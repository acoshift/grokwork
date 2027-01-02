package web

import (
	"context"
	"crypto/subtle"
	"net/http"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
)

const (
	webAPIPrefix = "/api/web/v1"
	webAPISource = "web-app"
	// webAPIOpenCSRF is the token whoami hands out when web auth is off. There
	// is no session to bind one to, but a write still has to carry the header:
	// another site cannot set a custom header without a CORS preflight, which
	// this server never grants.
	webAPIOpenCSRF = "open"
)

// registerWebAPI mounts the signed-in JSON API for the browser app. The
// handlers are the native mount's; only the way a caller is identified differs.
func (s *Server) registerWebAPI(mux *http.ServeMux) {
	h := userAPIMount(mux, webAPIPrefix, s.requireWebAPISession)
	h("GET /whoami", s.webAPIWhoami)
	s.registerUserAPIRoutes(h)

	// Only a browser session manages login tokens. On the native mount a leaked
	// token could make more of itself.
	h("GET /account/tokens", s.webAPILoginTokens)
	h("POST /account/tokens", s.webAPILoginTokenCreate)
	h("POST /account/tokens/revoke", s.webAPILoginTokenRevoke)

	// Notices on this browser (web_push.go). Only a browser has a use for them.
	h("GET /account/push", s.webAPIPush)
	h("POST /account/push", s.webAPIPushOn)
	h("POST /account/push/seen", s.webAPIPushSeen)
	h("POST /account/push/remove", s.webAPIPushRemove)
	h("POST /account/push/test", s.webAPIPushTest)
}

// setDownloadOnlyHeaders keeps a response from rendering as a page.
func setDownloadOnlyHeaders(h http.Header) {
	h.Set("Content-Disposition", "attachment")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
}

// requireWebAPISession identifies the caller by the browser session cookie, and
// requires that session's CSRF token in X-CSRF-Token on every write. It ignores
// Authorization, so a gl_ or gwk_ token gets nothing here.
//
// With web auth off the caller is an unnamed admin, as on the HTML pages.
func (s *Server) requireWebAPISession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Session files are served as whatever type they were uploaded with, and
		// a browser that opens one here has the viewer's cookie. So nothing on
		// this mount may render as a page: it downloads, and runs no script if
		// it is shown anyway. fetch and <img> ignore both headers.
		setDownloadOnlyHeaders(w.Header())

		p := userMCPPrincipal{Role: config.WebRoleAdmin, Source: webAPISource}
		csrf := webAPIOpenCSRF
		if s.cfg.WebAuthEnabled() {
			sess, renewed := s.sessionFromRequestRenew(r)
			if sess == nil {
				writeUserAPIError(w, http.StatusUnauthorized, "unauthorized", "unauthorized")
				return
			}
			// Read the role again: a grant can change while a session is open.
			role, ok := s.cfg.ResolveWebRoleForConfig(sess.DiscordUserID)
			if !ok {
				s.auditWebAPIDeny(sess.DiscordUserID, "", "not_authorized")
				writeUserAPIError(w, http.StatusForbidden, "forbidden", "forbidden")
				return
			}
			if renewed {
				s.SetSessionCookie(w, sess.ID)
			}
			p.ActorID, p.DisplayName, p.Role = sess.DiscordUserID, sess.DisplayName, role
			csrf = sess.CSRF
			r = r.WithContext(withSession(r.Context(), sess))
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			// Header only: checkCSRF falls back to the form body, which would
			// read the body before the limit below is in place.
			got := r.Header.Get("X-CSRF-Token")
			if csrf == "" || subtle.ConstantTimeCompare([]byte(got), []byte(csrf)) != 1 {
				s.auditWebAPIDeny(p.ActorID, string(p.Role), "bad_csrf")
				writeUserAPIError(w, http.StatusForbidden, "bad_csrf", "invalid csrf token")
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, userAPIBodyLimit(r))
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userMCPPrincipalKey, p)))
	})
}

// webAPIWhoami is the native whoami plus what only a browser needs: the CSRF
// token for writes, whether there is a login to sign out of, the public address
// for links that people copy, and whether there is a Discord bot.
func (s *Server) webAPIWhoami(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	out := s.userMCPWhoami(p)
	out["csrf"] = webAPIOpenCSRF
	out["authEnabled"] = s.cfg.WebAuthEnabled()
	out["publicBaseURL"] = s.cfg.WebPublicBaseURLValue()
	out["discordEnabled"] = s.cfg.DiscordEnabled()
	if sess := sessionFromContext(r.Context()); sess != nil {
		out["csrf"] = sess.CSRF
	}
	writeUserAPIJSON(w, http.StatusOK, out)
}

func (s *Server) auditWebAPIDeny(actor, role, reason string) {
	if actor == "" {
		actor = audit.ActorAnonymous
	}
	s.auditUserP(userMCPPrincipal{ActorID: actor, Role: config.WebRole(role), Source: webAPISource},
		audit.ActionAccessDeny, errWebAPIDenied(reason), map[string]any{"reason": reason})
}

type errWebAPIDenied string

func (e errWebAPIDenied) Error() string { return string(e) }
