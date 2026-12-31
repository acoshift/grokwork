package web

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/logintoken"
)

// loginTokenManager returns the session that may manage login tokens, or writes
// the refusal. A session that itself came from a token may not, for its whole
// life, so a leaked token cannot outlive its own revocation.
func (s *Server) loginTokenManager(w http.ResponseWriter, r *http.Request, action string) *Session {
	sess := sessionFromContext(r.Context())
	switch {
	case sess == nil || s.loginTokens == nil:
		writeUserAPIError(w, http.StatusForbidden, "forbidden", "login tokens need web sign-in, which is off on this server")
	case sess.TokenLogin:
		if action != "" {
			s.auditSession(sess, action, errors.New("token session cannot manage login tokens"), nil)
		}
		writeUserAPIError(w, http.StatusForbidden, "forbidden", "you signed in with a login token, so you can't manage login tokens")
	default:
		return sess
	}
	return nil
}

func (s *Server) webAPILoginTokens(w http.ResponseWriter, r *http.Request, _ userMCPPrincipal) {
	sess := s.loginTokenManager(w, r, "")
	if sess == nil {
		return
	}
	rows := []map[string]any{}
	for _, t := range s.loginTokenRows(sess.DiscordUserID) {
		rows = append(rows, map[string]any{
			"id": t.ID, "created": t.Created, "expiry": t.Expiry, "status": t.Status, "canRevoke": t.CanRevoke, "readOnly": t.ReadOnly,
		})
	}
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"tokens": rows})
}

// webAPILoginTokenCreate returns the secret once. The posted date is never
// audited or echoed: a person can paste a token into it.
func (s *Server) webAPILoginTokenCreate(w http.ResponseWriter, r *http.Request, _ userMCPPrincipal) {
	sess := s.loginTokenManager(w, r, audit.ActionLoginTokenCreate)
	if sess == nil {
		return
	}
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	exp, err := logintoken.ParseExpiry(strings.TrimSpace(argString(args, "expires")), s.loginTokens.Now(), time.Local)
	if err != nil {
		s.auditSession(sess, audit.ActionLoginTokenCreate, errors.New("bad expiry"), nil)
		msg := "enter a valid expiry date, or leave it empty"
		if errors.Is(err, logintoken.ErrPastExpiry) {
			msg = "that expiry is already past"
		}
		writeUserAPIError(w, http.StatusBadRequest, "invalid_request", msg)
		return
	}
	readOnly, isBool := args["readOnly"].(bool)
	if _, given := args["readOnly"]; given && !isBool {
		writeUserAPIError(w, http.StatusBadRequest, "invalid_request", "readOnly is true or false")
		return
	}
	wire, rec, err := s.loginTokens.Mint(logintoken.MintOpts{OwnerID: sess.DiscordUserID, ExpiresAt: exp, ReadOnly: readOnly})
	if err != nil {
		s.auditSession(sess, audit.ActionLoginTokenCreate, errors.New("mint failed"), nil)
		writeUserAPIError(w, http.StatusInternalServerError, "internal", "could not create a token")
		return
	}
	detail := map[string]any{"tokenId": rec.ID, "readOnly": rec.ReadOnly}
	if !rec.ExpiresAt.IsZero() {
		detail["expiresAt"] = rec.ExpiresAt.Format(time.RFC3339)
	}
	s.auditSession(sess, audit.ActionLoginTokenCreate, nil, detail)
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"id": rec.ID, "secret": wire})
}

func (s *Server) webAPILoginTokenRevoke(w http.ResponseWriter, r *http.Request, _ userMCPPrincipal) {
	sess := s.loginTokenManager(w, r, audit.ActionLoginTokenRevoke)
	if sess == nil {
		return
	}
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	id := safeTokenID(argString(args, "id"))
	if id == "" {
		s.auditSession(sess, audit.ActionLoginTokenRevoke, errors.New("not found"), nil)
		writeUserAPIError(w, http.StatusNotFound, "not_found", "token not found")
		return
	}
	detail := map[string]any{"tokenId": id}
	err := s.loginTokens.Revoke(sess.DiscordUserID, id)
	if errors.Is(err, logintoken.ErrNotFound) || errors.Is(err, logintoken.ErrNotOwner) {
		// The same answer for both, so an id can't be probed.
		s.auditSession(sess, audit.ActionLoginTokenRevoke, errors.New("not found"), detail)
		writeUserAPIError(w, http.StatusNotFound, "not_found", "token not found")
		return
	}
	if err != nil {
		s.auditSession(sess, audit.ActionLoginTokenRevoke, errors.New("revoke failed"), detail)
		writeUserAPIError(w, http.StatusInternalServerError, "internal", "could not revoke token")
		return
	}
	s.auditSession(sess, audit.ActionLoginTokenRevoke, nil, detail)
	if store := s.ensureIOSDevices(); store != nil {
		_ = store.DeleteByTokenID(id)
	}
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"ok": true})
}
