package web

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func mintViewerLoginToken(t *testing.T, srv *Server) string {
	t.Helper()
	sid, _, err := srv.LoginAs("viewer-1", "Viewer", config.WebRoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	return createLoginToken(t, h, sid, csrfFor(t, h, sid), "")
}

func TestUserMCPViewerCanProjectGet(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	secret := mintViewerLoginToken(t, f.srv)

	out, isErr, w := mcpTool(t, f.srv, secret, "project_get", map[string]any{"project": "proj"})
	if w.Code != 200 || isErr {
		t.Fatalf("viewer project_get status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), out)
	}
	if out["project"] != "proj" {
		t.Fatalf("project=%v", out["project"])
	}
}

func TestUserMCPBrowseHiddenProjectNotFound(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		projPath := cfg.Projects["proj"].Path
		secretPath := filepath.Join(filepath.Dir(projPath), "secret")
		if err := os.MkdirAll(secretPath, 0o755); err != nil {
			t.Fatal(err)
		}
		cfg.Projects["secret"] = config.ProjectConfig{
			Path:           secretPath,
			AllowedUserIDs: []string{"other-user"},
		}
	})
	enableUserMCP(t, f.cfg)
	secret := mintMemberLoginToken(t, f.srv)

	out, isErr, w := mcpTool(t, f.srv, secret, "project_get", map[string]any{"project": "secret"})
	if w.Code != 200 {
		t.Fatalf("hidden project_get HTTP status=%d body=%s", w.Code, w.Body.String())
	}
	if !isErr {
		t.Fatalf("hidden project_get succeeded: %v", out)
	}
	if errText, _ := out["error"].(string); errText != "not found" {
		t.Fatalf("hidden project error=%q want not found", errText)
	}

	missing, missingErr, _ := mcpTool(t, f.srv, secret, "project_get", map[string]any{"project": "no-such"})
	if !missingErr {
		t.Fatalf("missing project_get succeeded: %v", missing)
	}
	if errText, _ := missing["error"].(string); errText != "not found" {
		t.Fatalf("missing project error=%q want not found", errText)
	}
}

func TestUserMCPSearchVisibility(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		projPath := cfg.Projects["proj"].Path
		secretPath := filepath.Join(filepath.Dir(projPath), "secret")
		if err := os.MkdirAll(secretPath, 0o755); err != nil {
			t.Fatal(err)
		}
		cfg.Projects["secret"] = config.ProjectConfig{
			Path:           secretPath,
			AllowedUserIDs: []string{"other-user"},
		}
	})
	enableUserMCP(t, f.cfg)
	if err := f.srv.sessions.Set("case-secret", sessionstore.Entry{
		Project: "secret", Mode: "case", Phase: sessionstore.PhaseIntake,
		CaseKey: "SECRET-1", CustomerTitle: "zebra outage", CustomerRef: "ZD-9",
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.sessions.Set("case-public", sessionstore.Entry{
		Project: "proj", Mode: "case", Phase: sessionstore.PhaseIntake,
		CaseKey: "PROJ-1", CustomerTitle: "public zebra note",
	}); err != nil {
		t.Fatal(err)
	}
	secret := mintMemberLoginToken(t, f.srv)

	out, isErr, w := mcpTool(t, f.srv, secret, "search", map[string]any{"q": "zebra"})
	if w.Code != 200 || isErr {
		t.Fatalf("search status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), out)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	if !strings.Contains(body, "public zebra note") {
		t.Fatalf("member search lost visible match: %s", body)
	}
	for _, leak := range []string{"zebra outage", "case-secret", "SECRET-1", "ZD-9"} {
		if strings.Contains(body, leak) {
			t.Fatalf("member search leaked %q from a hidden project: %s", leak, body)
		}
	}

	filtered, filteredErr, _ := mcpTool(t, f.srv, secret, "search", map[string]any{
		"q": "zebra", "project": "secret",
	})
	if filteredErr {
		t.Fatalf("hidden project filter errored: %v", filtered)
	}
	filteredRaw, err := json.Marshal(filtered)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"zebra outage", "case-secret", "SECRET-1"} {
		if strings.Contains(string(filteredRaw), leak) {
			t.Fatalf("project filter leaked %q: %s", leak, filteredRaw)
		}
	}
}

func TestUserMCPWorktreesListOmitsPaths(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserMCP(t, f.cfg)
	wt := filepath.Join(f.cfg.WorktreesRoot(), "proj", "thread-wt")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := f.srv.sessions.Set("thread-wt", sessionstore.Entry{
		Project:        "proj",
		Goal:           "keep the worktree",
		Cwd:            wt,
		MainCwd:        f.cfg.Projects["proj"].Path,
		WorktreeBranch: "grokwork/thread-wt",
	}); err != nil {
		t.Fatal(err)
	}
	secret := mintMemberLoginToken(t, f.srv)

	out, isErr, w := mcpTool(t, f.srv, secret, "worktrees_list", nil)
	if w.Code != 200 || isErr {
		t.Fatalf("worktrees_list status=%d err=%v body=%s out=%v", w.Code, isErr, w.Body.String(), out)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	if strings.Contains(body, wt) {
		t.Fatalf("worktrees_list leaked worktree path %q: %s", wt, body)
	}
	if strings.Contains(body, f.cfg.Projects["proj"].Path) {
		t.Fatalf("worktrees_list leaked project checkout path: %s", body)
	}
	if strings.Contains(body, `"path"`) || strings.Contains(body, `"cwd"`) || strings.Contains(body, `"Cwd"`) || strings.Contains(body, `"MainCwd"`) {
		t.Fatalf("worktrees_list included a path field: %s", body)
	}
	rows, _ := out["worktrees"].([]any)
	found := false
	for _, row := range rows {
		m, _ := row.(map[string]any)
		if m["threadId"] == "thread-wt" {
			found = true
			if _, ok := m["path"]; ok {
				t.Fatalf("worktree row still has path: %v", m)
			}
		}
	}
	if !found {
		t.Fatalf("worktrees_list missing thread-wt: %s", body)
	}
}
