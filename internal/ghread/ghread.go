// Package ghread lets an agent read GitHub with gh, without the host's login.
//
// gh sends all its requests to a socket when its settings say so. The server here
// answers on that socket, passes on what only reads, with the host's token, and
// refuses the rest. The agent never holds the token. That works in every shell,
// unlike a gh of our own in PATH: some CLIs set PATH again.
//
// It is no sandbox. An agent runs as the same user as grokwork, so one that sets out
// to find the login can. It stops one that forgets its instructions, or follows some
// that it read in an issue.
//
// git keeps its own login. Only a remote over HTTPS that asks gh for one
// (credential.helper) gets none here, and cannot be fetched during such a run.
package ghread

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/atomicfile"
)

const (
	apiHost = "api.github.com"
	// placeholder stands where gh looks for a token first, so it uses no other.
	placeholder = "held-by-grokwork"
	tokenTTL    = 5 * time.Minute
	maxBody     = 1 << 20
)

const refusal = "this run can only read GitHub. It cannot create, change, comment on, merge, or close anything. Say what is needed and a person does it"

// Server is the reader. Env works also when it does not listen: gh then fails, and
// does not fall back to the host's login.
type Server struct {
	dir, sock string
	token     func(context.Context) (string, error)
	base      string // where requests go, for tests
	client    *http.Client

	mu      sync.Mutex
	cached  string
	expires time.Time
	srv     *http.Server
}

// New returns a server that keeps gh's settings in dir and will listen on sock. token
// gives the host's GitHub token.
func New(dir, sock string, token func(context.Context) (string, error)) *Server {
	return &Server{dir: dir, sock: sock, token: token, base: "https://" + apiHost, client: &http.Client{Timeout: 2 * time.Minute}}
}

// Start writes the settings and begins to answer. Once it does, it does nothing more.
func (s *Server) Start() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.srv != nil {
		return nil
	}
	if err := os.MkdirAll(s.hooks(), 0o700); err != nil {
		return err
	}
	if err := atomicfile.Write(filepath.Join(s.dir, "config.yml"), []byte("version: \"1\"\nhttp_unix_socket: "+strconv.Quote(s.sock)+"\n"), 0o600); err != nil {
		return err
	}
	hook := "#!/bin/sh\necho 'grokwork: this run may not push. Say what is needed and a person starts a fix.' >&2\nexit 1\n"
	if err := atomicfile.Write(filepath.Join(s.hooks(), "pre-push"), []byte(hook), 0o700); err != nil {
		return err
	}
	if err := os.Remove(s.sock); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ln, err := net.Listen("unix", s.sock)
	if err != nil {
		return err
	}
	if err := os.Chmod(s.sock, 0o600); err != nil {
		_ = ln.Close()
		return err
	}
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	s.srv = srv
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("warn: github reader: %v", err)
		}
	}()
	return nil
}

// Close stops the server.
func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.srv != nil {
		_ = s.srv.Close() // takes the socket away too
		s.srv = nil
	}
}

func (s *Server) hooks() string { return filepath.Join(s.dir, "hooks") }

// Env is env for a run that may only read GitHub: gh goes through the server, and git
// does not push. Fetching works as before.
func (s *Server) Env(env []string) []string {
	out := make([]string, 0, len(env)+8)
	count := 0
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		switch name {
		case "GH_TOKEN", "GITHUB_TOKEN", "GH_CONFIG_DIR", "GH_HOST":
			continue
		case "GIT_CONFIG_COUNT":
			count, _ = strconv.Atoi(value)
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "GH_CONFIG_DIR="+s.dir, "GH_TOKEN="+placeholder)
	// The first gives every push address a scheme that does not exist. It leaves out a
	// remote with a push address of its own, which the hook then stops.
	for _, kv := range [][2]string{{"url.grokwork-no-push:.pushInsteadOf", ""}, {"core.hooksPath", s.hooks()}} {
		out = append(out, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", count, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", count, kv[1]))
		count++
	}
	return append(out, "GIT_CONFIG_COUNT="+strconv.Itoa(count))
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != apiHost {
		refuse(w, "this run can only read from "+apiHost)
		return
	}
	var body []byte
	method := http.MethodGet
	switch {
	case r.URL.Path == "/graphql":
		var ok bool
		if body, ok = readQuery(w, r); !ok {
			refuse(w, refusal)
			return
		}
		method = http.MethodPost
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		method = r.Method
	default:
		refuse(w, refusal)
		return
	}
	res, err := s.send(r, method, body)
	if err == nil && res.StatusCode == http.StatusUnauthorized {
		_ = res.Body.Close()
		s.forgetToken()
		res, err = s.send(r, method, body)
	}
	if err != nil {
		log.Printf("warn: github reader: %v", err)
		answer(w, http.StatusBadGateway, "grokwork could not reach GitHub")
		return
	}
	defer res.Body.Close()
	for k, v := range res.Header {
		switch k {
		case "Connection", "Transfer-Encoding", "Content-Length", "Content-Encoding", "Set-Cookie":
		default:
			w.Header()[k] = v
		}
	}
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, res.Body)
}

// send makes the request anew. Headers are copied by name: one of them can turn a
// read into a write (X-HTTP-Method-Override). Redirects, which logs have, are
// followed here, and Go sends the token to GitHub's API only.
func (s *Server) send(r *http.Request, method string, body []byte) (*http.Response, error) {
	token, err := s.hostToken(r.Context())
	if err != nil {
		return nil, err
	}
	target := s.base + r.URL.EscapedPath()
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	req, err := http.NewRequestWithContext(r.Context(), method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for _, k := range []string{"Accept", "Content-Type", "User-Agent", "Graphql-Features", "X-Github-Api-Version", "If-None-Match", "Time-Zone"} {
		if v := r.Header.Get(k); v != "" {
			req.Header.Set(k, v)
		}
	}
	req.Header.Set("Authorization", "token "+token)
	return s.client.Do(req)
}

func (s *Server) hostToken(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cached != "" && time.Now().Before(s.expires) {
		return s.cached, nil
	}
	token, err := s.token(ctx)
	if err != nil {
		return "", err
	}
	s.cached, s.expires = token, time.Now().Add(tokenTTL)
	return token, nil
}

func (s *Server) forgetToken() {
	s.mu.Lock()
	s.cached = ""
	s.mu.Unlock()
}

// readQuery returns the body of a GraphQL request that only reads, written anew: a
// body that says two things could be read in two ways.
func readQuery(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	if r.Method != http.MethodPost {
		return nil, false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		return nil, false
	}
	var q struct {
		Query     string          `json:"query"`
		Variables json.RawMessage `json:"variables,omitempty"`
		Operation string          `json:"operationName,omitempty"`
	}
	if json.Unmarshal(raw, &q) != nil || !readsOnly(q.Query) {
		return nil, false
	}
	body, err := json.Marshal(q)
	return body, err == nil
}

// readsOnly reports whether a GraphQL document has no operation but queries. What it
// does not understand is a no.
func readsOnly(doc string) bool {
	depth, queries := 0, 0
	expectDefinition := true
	for i := 0; i < len(doc); {
		c := doc[i]
		switch {
		case c == '#':
			for i < len(doc) && doc[i] != '\n' && doc[i] != '\r' {
				i++
			}
			continue
		case c == '"':
			n := stringLen(doc[i:])
			if n == 0 {
				return false
			}
			i += n
			continue
		case c == '{' || c == '(' || c == '[':
			if c == '{' && depth == 0 && expectDefinition {
				queries++ // a query without a name
			}
			depth++
		case c == '}' || c == ')' || c == ']':
			if depth--; depth < 0 {
				return false
			}
			if c == '}' && depth == 0 {
				expectDefinition = true
				i++
				continue
			}
		case isName(c):
			from := i
			for i < len(doc) && (isName(doc[i]) || doc[i] >= '0' && doc[i] <= '9') {
				i++
			}
			if depth > 0 || !expectDefinition {
				continue
			}
			switch doc[from:i] {
			case "query":
				queries++
			case "fragment":
			default:
				return false
			}
			expectDefinition = false
			continue
		}
		if c == '{' && depth == 1 {
			expectDefinition = false
		}
		i++
	}
	return depth == 0 && queries > 0
}

func isName(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// stringLen is the length of the string that s starts with, or 0 when it has no end.
func stringLen(s string) int {
	if strings.HasPrefix(s, `"""`) {
		for i := 3; i < len(s); i++ {
			if strings.HasPrefix(s[i:], `\"""`) {
				i += 3
			} else if strings.HasPrefix(s[i:], `"""`) {
				return i + 3
			}
		}
		return 0
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '\n', '\r':
			return 0
		case '"':
			return i + 1
		}
	}
	return 0
}

func refuse(w http.ResponseWriter, msg string) { answer(w, http.StatusForbidden, msg) }

func answer(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": "grokwork: " + msg})
}
