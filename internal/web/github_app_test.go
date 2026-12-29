package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghapp/ghapptest"
)

func TestGitHubAppSettings(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	admin := mintUserAPIAdminToken(t, f.srv)
	gh := ghapptest.New(t, "acme/app")
	f.srv.bot.GitHubApps().Base = gh.URL
	if err := f.cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}, {Owner: "acme", Repo: "other"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectChecks("proj", true, true); err != nil {
		t.Fatal(err)
	}
	secret := strings.Split(gh.Key, "\n")[1]
	do := func(action string, body map[string]any) (int, string) {
		t.Helper()
		raw, _ := json.Marshal(body)
		w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/"+action, admin, "", string(raw))
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("%s shows the key", action)
		}
		return w.Code, w.Body.String()
	}
	get := func() string {
		t.Helper()
		w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=proj", admin, "", "")
		if w.Code != 200 || strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), "PRIVATE KEY") {
			t.Fatalf("config: %d, or it shows the key", w.Code)
		}
		return w.Body.String()
	}
	for name, body := range map[string]map[string]any{
		"no id": {"privateKey": gh.Key}, "no key": {"appId": "42"}, "bad key": {"appId": "42", "privateKey": "x"}, "wrong id": {"appId": "7", "privateKey": gh.Key},
	} {
		if code, out := do("github-app", body); code == 200 {
			t.Errorf("%s: accepted: %s", name, out)
		}
	}
	gh.Lock(func(_, perms map[string]string) { perms["statuses"] = "read" })
	if code, out := do("github-app", map[string]any{"appId": "42", "privateKey": gh.Key}); code == 200 || !strings.Contains(out, "Commit statuses") {
		t.Fatalf("without the permission: %d %s", code, out)
	}
	gh.Lock(func(_, perms map[string]string) { perms["statuses"] = "write" })
	// As a one-line field sends it.
	if code, out := do("github-app", map[string]any{"appId": " 42 ", "privateKey": strings.ReplaceAll(gh.Key, "\n", "")}); code != 200 {
		t.Fatalf("save: %d %s", code, out)
	}
	if out := get(); !strings.Contains(out, `"uses":"Grok Work Acme"`) || !strings.Contains(out, `"mode":"default"`) {
		t.Fatalf("config=%s", out)
	}
	// Saving again without a key keeps it.
	if code, out := do("github-app", map[string]any{"appId": "42"}); code != 200 {
		t.Fatalf("again: %d %s", code, out)
	}
	code, out := do("github-app-check", nil)
	var got struct {
		Repos []struct {
			Repo, Error string
			OK          bool
		}
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || code != 200 || len(got.Repos) != 2 || !got.Repos[0].OK || got.Repos[1].OK || !strings.Contains(got.Repos[1].Error, "not installed") {
		t.Fatalf("check: %d %s", code, out)
	}
	if code, out := do("project-github-app", map[string]any{"project": "proj", "mode": "own"}); code == 200 {
		t.Fatalf("own app without a key: %s", out)
	}
	for _, mode := range []map[string]any{{"mode": "own", "appId": "42", "privateKey": gh.Key}, {"mode": "off"}, {"mode": "default"}} {
		mode["project"] = "proj"
		if code, out := do("project-github-app", mode); code != 200 {
			t.Fatalf("%v: %d %s", mode["mode"], code, out)
		}
		if now, _ := f.cfg.ProjectGitHubAppMode("proj"); now != mode["mode"] {
			t.Fatalf("mode=%s want %s", now, mode["mode"])
		}
	}
	if code, _ := do("github-app", map[string]any{"clear": true}); code != 200 {
		t.Fatal("clear")
	}
	if _, ok := f.cfg.GlobalGitHubApp(); ok {
		t.Fatal("still there")
	}
	evs, _ := f.srv.audit.ReadDay(time.Now())
	rows := 0
	for _, ev := range evs {
		raw, _ := json.Marshal(ev)
		if strings.Contains(string(raw), secret) {
			t.Fatalf("the audit log has the key: %s", ev.Action)
		}
		if ev.Action == audit.ActionConfigSetGitHubApp || ev.Action == audit.ActionConfigSetProjectGitHubApp {
			rows++
		}
	}
	if rows != 12 {
		t.Fatalf("%d audit rows", rows)
	}
	member := mintMemberLoginToken(t, f.srv)
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/github-app-check", member, "", "{}"); w.Code != http.StatusForbidden {
		t.Fatalf("member: %d", w.Code)
	}
}
