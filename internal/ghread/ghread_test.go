package ghread

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestReadsOnly(t *testing.T) {
	for doc, want := range map[string]bool{
		`{viewer{login}}`:                        true,
		`query{viewer{login}}`:                   true,
		`query A($n: Int = 3){ a(first:$n){b} }`: true,
		"# mutation\nquery A{a}":                 true,
		`fragment f on PR{number} query L($o:String!){repository(owner:$o){...f}}`: true,
		`query A{ mutation: a(x:"mutation {}") }`:                                  true,
		`query A{ a(x:"""say \""" mutation{ """) }`:                                true,
		`query A($x: In = {a: 1}) @d(b: {c: 2}) { a } query B { b }`:               true,
		``:                                    false,
		`fragment f on PR{number}`:            false,
		`mutation{x}`:                         false,
		`mutation M($i:I!){mergePR(i:$i){a}}`: false,
		`query A{a} mutation B{b}`:            false,
		`query A{a(x:"}")} mutation B{b}`:     false,
		`{a} mutation{b}`:                     false,
		"#x\rmutation{b}":                     false,
		`fragment f on PR{n}mutation{b}`:      false,
		`subscription{x}`:                     false,
		`extend type A{a:Int} query{a}`:       false,
		`query A{a}}`:                         false,
		`query A{a`:                           false,
		`query A{a(x:"no end)} mutation{b}`:   false,
		`"a text" mutation{b}`:                false,
		"\ufeffmutation{b}":                   false,
	} {
		if got := readsOnly(doc); got != want {
			t.Errorf("%q: %v", doc, got)
		}
	}
}

type seen struct{ method, path, auth, body, override string }

func testServer(t *testing.T) (*Server, *[]seen, *http.Client) {
	t.Helper()
	var got []seen
	stale := true
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, seen{r.Method, r.URL.RequestURI(), r.Header.Get("Authorization"), string(body), r.Header.Get("X-HTTP-Method-Override")})
		if stale {
			stale = false
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Link", "<next>")
		w.Header().Set("Set-Cookie", "a=b")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(github.Close)
	dir, err := os.MkdirTemp("", "ghr") // a socket's path must be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	s := New(filepath.Join(dir, "cfg"), filepath.Join(dir, "s"), func(context.Context) (string, error) { return "host-secret", nil })
	s.base = github.URL
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(); err != nil {
		t.Fatalf("again: %v", err)
	}
	t.Cleanup(s.Close)
	return s, &got, &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", s.sock)
	}}}
}

func TestServerPassesReadsOn(t *testing.T) {
	_, got, client := testServer(t)
	do := func(method, url, body string) (int, string, http.Header) {
		t.Helper()
		req, err := http.NewRequest(method, url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "token "+placeholder)
		req.Header.Set("X-HTTP-Method-Override", "DELETE")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw), res.Header
	}
	// The first token is refused once, as an old one would be.
	status, body, header := do("GET", "http://api.github.com/repos/a/b/pulls?per_page=1", "")
	if status != 200 || body != `{"ok":true}` || header.Get("Link") == "" || header.Get("Set-Cookie") != "" {
		t.Fatalf("%d %s %v", status, body, header)
	}
	if status, _, _ := do("POST", "http://api.github.com/graphql", `{"query":"mutation{x}","query":"query A($n:Int){a}","variables":{"n":1},"extra":1}`); status != 200 {
		t.Errorf("query: %d", status)
	}
	want := []seen{
		{"GET", "/repos/a/b/pulls?per_page=1", "token host-secret", "", ""},
		{"GET", "/repos/a/b/pulls?per_page=1", "token host-secret", "", ""},
		{"POST", "/graphql", "token host-secret", `{"query":"query A($n:Int){a}","variables":{"n":1}}`, ""},
	}
	if !slices.Equal(*got, want) {
		t.Errorf("GitHub got %+v", *got)
	}
	*got = nil
	for _, c := range [][3]string{
		{"POST", "http://api.github.com/repos/a/b/issues", `{}`},
		{"PUT", "http://api.github.com/repos/a/b/pulls/1/merge", `{}`},
		{"PATCH", "http://api.github.com/repos/a/b/issues/1", `{}`},
		{"DELETE", "http://api.github.com/repos/a/b", ``},
		{"POST", "http://api.github.com/graphql", `{"query":"mutation{x}"}`},
		{"POST", "http://api.github.com/graphql", `{"query":"query{a}","query":"mutation{x}"}`},
		{"POST", "http://api.github.com/graphql", `[{"query":"mutation{x}"}]`},
		{"POST", "http://api.github.com/graphql", `{"query":"query{a}"} {"query":"mutation{x}"}`},
		{"POST", "http://api.github.com//graphql", `{"query":"mutation{x}"}`},
		{"GET", "http://api.github.com/graphql?query=mutation{x}", ``},
		{"GET", "http://uploads.github.com/repos/a/b", ``},
		{"GET", "http://169.254.169.254/latest", ``},
	} {
		if status, body, _ := do(c[0], c[1], c[2]); status != http.StatusForbidden || !strings.Contains(body, "grokwork: this run can only read") {
			t.Errorf("%v: %d %s", c, status, body)
		}
	}
	if len(*got) != 0 {
		t.Errorf("GitHub got %+v", *got)
	}
}

func TestServerWithoutALogin(t *testing.T) {
	s, got, _ := testServer(t)
	s.token = func(context.Context) (string, error) { return "", errors.New("no login") }
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "http://api.github.com/user", nil))
	if w.Code != http.StatusBadGateway || len(*got) != 0 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

// git and, where it is installed, gh with the environment of such a run.
func TestEnvInRealCommands(t *testing.T) {
	s, got, _ := testServer(t)
	env := s.Env(append(os.Environ(), "GH_TOKEN=host-secret", "GITHUB_TOKEN=host-secret", "GH_CONFIG_DIR=/host",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=user.name", "GIT_CONFIG_VALUE_0=kept"))
	for _, kv := range env {
		if strings.Contains(kv, "host-secret") || kv == "GH_CONFIG_DIR=/host" {
			t.Errorf("env has %s", kv)
		}
	}
	dir := t.TempDir()
	run := func(name string, args ...string) (string, error) {
		cmd := exec.Command(name, args...)
		cmd.Dir, cmd.Env = dir, env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	must := func(args ...string) string {
		t.Helper()
		out, err := run("git", args...)
		if err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
		return out
	}
	must("init", "-q", "--bare", "remote")
	must("init", "-q", "work")
	remote := filepath.Join(dir, "remote")
	dir = filepath.Join(dir, "work")
	must("-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "one")
	if who := must("log", "-1", "--format=%an"); who != "kept\n" {
		t.Errorf("the host's own git setting is gone: %q", who)
	}
	must("remote", "add", "origin", remote)
	must("remote", "add", "own", remote)
	must("config", "remote.own.pushurl", remote)
	for _, to := range []string{"origin", "own", remote} {
		if out, err := run("git", "push", to, "HEAD:main"); err == nil {
			t.Errorf("pushed to %s: %s", to, out)
		}
	}
	must("fetch", "origin")
	if out, err := run("git", "ls-remote", remote); err != nil || out != "" {
		t.Errorf("the remote has %q err=%v", out, err)
	}
	if _, err := exec.LookPath("gh"); err != nil {
		t.Skip("no gh")
	}
	if out, err := run("gh", "api", "repos/a/b"); err != nil || !strings.Contains(out, `"ok"`) || (*got)[len(*got)-1].path != "/repos/a/b" {
		t.Errorf("gh api: %s %v", out, err)
	}
	n := len(*got)
	for _, args := range [][]string{{"api", "-X", "PUT", "repos/a/b/pulls/1/merge"}, {"api", "graphql", "-f", "query=mutation{x}"}, {"issue", "create", "-R", "a/b", "-t", "x", "-b", "y"}} {
		if out, err := run("gh", args...); err == nil {
			t.Errorf("gh %v: %s", args, out)
		}
	}
	for _, r := range (*got)[n:] {
		var q struct{ Query string }
		if _ = json.Unmarshal([]byte(r.body), &q); r.method != "GET" && !readsOnly(q.Query) {
			t.Errorf("GitHub got %+v", r)
		}
	}
	// With grokwork gone gh fails, and does not turn to the login of the host.
	s.Close()
	if out, err := run("gh", "api", "user"); err == nil {
		t.Errorf("gh without the server: %s", out)
	}
}

func TestSettingsArePrivate(t *testing.T) {
	s, _, _ := testServer(t)
	for _, p := range []string{s.sock, filepath.Join(s.dir, "config.yml")} {
		fi, err := os.Stat(p)
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", filepath.Base(p), fi.Mode(), err)
		}
	}
	var m map[string]string
	w := httptest.NewRecorder()
	refuse(w, refusal)
	if json.Unmarshal(w.Body.Bytes(), &m) != nil || m["message"] == "" {
		t.Errorf("gh shows the message field: %s", w.Body)
	}
}
