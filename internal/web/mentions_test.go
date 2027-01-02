package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func mentionInserts(t *testing.T, c webAPIClient, project string) (string, []map[string]any) {
	t.Helper()
	rows := c.get(t, "/projects/"+project+"/mentions").want(t, 200).rows("rows")
	var out []string
	for _, r := range rows {
		out = append(out, r["kind"].(string)+" "+r["insert"].(string))
	}
	return strings.Join(out, "\n"), rows
}

func TestMentions(t *testing.T) {
	srv, cfg, asked := refsServer(t, nil)
	set := func(id string, e sessionstore.Entry, prs ...sessionstore.TrackedPR) {
		t.Helper()
		for _, pr := range prs {
			e.UpsertPR(pr)
		}
		if err := srv.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	pr := func(repo string, n int, state string) sessionstore.TrackedPR {
		return sessionstore.TrackedPR{Owner: "acme", Repo: repo, Number: n, State: state, Title: "T" + repo}
	}
	set("w_1", sessionstore.Entry{Project: "proj", Goal: "# Fix [the] `cart`\nlong text", UpdatedAt: "2026-12-03T00:00:00Z"}, pr("app", 9, "MERGED"), pr("app", 4, "OPEN"), pr("app", 7, "OPEN"))
	set("w_2", sessionstore.Entry{Project: "proj", Mode: "case", CaseKey: "PROJ-1", CustomerTitle: "No receipt", Phase: sessionstore.PhaseFixing, UpdatedAt: "2026-12-02T00:00:00Z"})
	// None of these are for member-1 to pick.
	set("w_3", sessionstore.Entry{Project: "proj", Goal: "private", OwnerID: "someone", SessionKind: sessionstore.SessionKindProjectAgent})
	set("w_4", sessionstore.Entry{Project: "proj", Goal: "imported", SessionKind: sessionstore.SessionKindImportedPR}, pr("gone", 1, "OPEN"))
	set("w_5", sessionstore.Entry{Project: "hidden", Goal: "secret"}, pr("secret", 2, "OPEN"))

	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	got, rows := mentionInserts(t, c, "proj")
	want := "pr #7\npr #4\npr #9\ncase [PROJ-1](/c/PROJ-1)\nsession [Fix (the) cart](/sessions/w_1)"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if rows[0]["status"] != "Open" || rows[2]["status"] != "Merged" || rows[2]["tone"] != "merged" || rows[3]["status"] != "Fixing" || rows[3]["title"] != "No receipt" || rows[4]["title"] != "Fix [the] `cart`" {
		t.Fatalf("rows=%v", rows)
	}
	c.get(t, "/projects/hidden/mentions").want(t, 404)

	// With several repositories a number needs the name that only one of them has.
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}, {Owner: "other", Repo: "app"}, {Owner: "acme", Repo: "gone"}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := mentionInserts(t, c, "proj"); !strings.HasPrefix(got, "pr acme/app#7\npr acme/app#4\npr gone#1\npr acme/app#9\n") {
		t.Fatalf("got:\n%s", got)
	}
	if len(asked()) != 0 {
		t.Fatalf("GitHub was asked: %v", asked())
	}
}

func TestProjectSkillsList(t *testing.T) {
	srv, _, _ := refsServer(t, nil)
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".claude", "skills", "tidy")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\ndescription: Cleans up\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	res := c.get(t, "/projects/proj/skills").want(t, 200)
	rows := res.rows("rows")
	if len(rows) != 1 || rows[0]["insert"] != "/tidy" || rows[0]["title"] != "Cleans up" || rows[0]["status"] != "Server" {
		t.Fatalf("rows=%v", rows)
	}
	c.get(t, "/projects/hidden/skills").want(t, 404)
	if rows := webAPIAs(t, srv, "viewer-1", config.WebRoleViewer).get(t, "/projects/proj/skills").want(t, 200).rows("rows"); len(rows) != 0 {
		t.Fatalf("a viewer got %v", rows)
	}
}
