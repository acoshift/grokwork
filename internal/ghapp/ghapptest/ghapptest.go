// Package ghapptest is GitHub's side of a GitHub App, for tests.
package ghapptest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json/v2"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// Server knows one app, 42.
type Server struct {
	URL string
	Key string // PEM

	mu       sync.Mutex
	key      *rsa.PrivateKey
	perms    map[string]string
	repos    map[string]string // owner/repo → permission for statuses
	tokens   map[string]string // token → owner/repo
	minted   int
	Statuses []Status
}

// Status is one that was posted.
type Status struct{ Repo, SHA, Context, State, Description, TargetURL string }

// New starts it. repos are those where the app is installed.
func New(t *testing.T, repos ...string) *Server {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{
		key: key, Key: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
		perms: map[string]string{"statuses": "write", "metadata": "read"}, repos: map[string]string{}, tokens: map[string]string{},
	}
	for _, r := range repos {
		s.repos[r] = "write"
	}
	mux := http.NewServeMux()
	app := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if err := s.signed(r); err != nil {
				reply(w, http.StatusUnauthorized, map[string]any{"message": err.Error()})
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /app", app(func(w http.ResponseWriter, _ *http.Request) {
		reply(w, 200, map[string]any{"name": "Grok Work Acme", "html_url": "https://github.com/apps/grok-work-acme", "permissions": s.perms})
	}))
	mux.HandleFunc("GET /repos/{owner}/{repo}/installation", app(func(w http.ResponseWriter, r *http.Request) {
		perm, ok := s.repos[r.PathValue("owner")+"/"+r.PathValue("repo")]
		if !ok {
			reply(w, 404, map[string]any{"message": "Not Found"})
			return
		}
		reply(w, 200, map[string]any{"id": 7, "suspended_at": nil, "permissions": map[string]string{"statuses": perm}})
	}))
	mux.HandleFunc("POST /app/installations/7/access_tokens", app(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Repositories []string          `json:"repositories"`
			Permissions  map[string]string `json:"permissions"`
		}
		if err := json.UnmarshalRead(r.Body, &in); err != nil || len(in.Repositories) != 1 || len(in.Permissions) != 1 || in.Permissions["statuses"] != "write" {
			reply(w, 422, map[string]any{"message": "a token for one repository and one permission is expected"})
			return
		}
		s.minted++
		tok := fmt.Sprintf("ghs_test%d", s.minted)
		s.tokens[tok] = in.Repositories[0]
		reply(w, 201, map[string]any{"token": tok, "expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
	}))
	mux.HandleFunc("POST /repos/{owner}/{repo}/statuses/{sha}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.tokens[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")] != r.PathValue("repo") {
			reply(w, 401, map[string]any{"message": "Bad credentials"})
			return
		}
		var in map[string]string
		_ = json.UnmarshalRead(r.Body, &in)
		s.Statuses = append(s.Statuses, Status{r.PathValue("owner") + "/" + r.PathValue("repo"), r.PathValue("sha"), in["context"], in["state"], in["description"], in["target_url"]})
		reply(w, 201, map[string]any{"state": in["state"]})
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	s.URL = ts.URL
	return s
}

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.MarshalWrite(w, v)
}

func (s *Server) signed(r *http.Request) error {
	parts := strings.Split(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ".")
	if len(parts) != 3 {
		return fmt.Errorf("no JWT")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return err
	}
	if err := rsa.VerifyPKCS1v15(&s.key.PublicKey, crypto.SHA256, sum[:], sig); err != nil {
		return err
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return err
	}
	var c struct {
		Iss      string `json:"iss"`
		Iat, Exp int64
	}
	if err := json.Unmarshal(raw, &c, json.MatchCaseInsensitiveNames(true)); err != nil {
		return err
	}
	if now := time.Now().Unix(); c.Iss != "42" || c.Iat > now || c.Exp <= now || c.Exp > now+600 {
		return fmt.Errorf("bad claims %+v", c)
	}
	return nil
}

// Lock changes the server while it runs.
func (s *Server) Lock(change func(repos, perms map[string]string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(s.repos, s.perms)
}

// Revoke takes all tokens back.
func (s *Server) Revoke() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.tokens)
}

// Seen returns the statuses so far, and how many tokens were made.
func (s *Server) Seen() ([]Status, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Status(nil), s.Statuses...), s.minted
}
