package web

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/usermcp"
)

func commitFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	for name, data := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q")
	run("add", ".")
	run("commit", "-qm", "files")
}

// codeSearchFixture has a project with two repositories in its catalog and a third
// checkout that is not in it.
func codeSearchFixture(t *testing.T) (f *authFixture, call func(tool string, args map[string]any) (map[string]any, error)) {
	t.Helper()
	f = projectAgentFixture(t)
	pc := f.cfg.Projects["proj"]
	pc.GitHub = &config.ProjectGitHubConfig{Repos: []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}, {Owner: "acme", Repo: "web"}}}
	f.cfg.Projects["proj"] = pc
	long := strings.Repeat("filler\n", 1499) + "late fee at the end\n"
	commitFiles(t, filepath.Join(pc.Path, "app"), map[string]string{
		"fee.go": "package app\n\n// The late fee\nconst lateFee = 5\n", "long.txt": long, "min.js": strings.Repeat("ก", 40_000),
	})
	commitFiles(t, filepath.Join(pc.Path, "web"), map[string]string{"src/fee.ts": "// late fee\n"})
	commitFiles(t, filepath.Join(pc.Path, "private"), map[string]string{"x.go": "// late fee\n"})
	return f, func(tool string, args map[string]any) (map[string]any, error) {
		out, err := f.srv.ProjectAgentCall(t.Context(), chatCred("viewer-1"), tool, args)
		m, _ := out.(map[string]any)
		return m, err
	}
}

func TestCodeSearchCoversTheCatalogOnly(t *testing.T) {
	f, call := codeSearchFixture(t)
	found := func(out map[string]any) string {
		var hits []string
		for _, r := range out["repos"].([]map[string]any) {
			for _, file := range r["files"].([]map[string]any) {
				for _, l := range file["lines"].([]map[string]any) {
					hits = append(hits, fmt.Sprintf("%s/%s:%d", r["repo"], file["path"], l["line"]))
				}
			}
		}
		return strings.Join(hits, " ")
	}
	out, err := call(usermcp.ToolCodeSearch, map[string]any{"query": "LATE FEE"})
	if err != nil {
		t.Fatal(err)
	}
	if got := found(out); got != "app/fee.go:3 app/long.txt:1500 web/src/fee.ts:1" || out["truncated"] != false {
		t.Errorf("found=%s truncated=%v", got, out["truncated"])
	}
	first := out["repos"].([]map[string]any)[1]["files"].([]map[string]any)[0]
	if got := first["url"]; got != "http://127.0.0.1:8787/projects/proj/code?file=src%2Ffee.ts&repo=acme%2Fweb" {
		t.Errorf("url=%v", got)
	}
	if out, err = call(usermcp.ToolCodeSearch, map[string]any{"query": "late ?fee", "regex": true, "owner": "acme", "repo": "app", "path": "fee.go"}); err != nil || found(out) != "app/fee.go:3 app/fee.go:4" {
		t.Errorf("narrowed: %v err=%v", out, err)
	}
	// One repository with many matches leaves room for the next.
	if out, err = call(usermcp.ToolCodeSearch, map[string]any{"query": "l"}); err != nil || out["truncated"] != true || !strings.HasSuffix(found(out), " web/src/fee.ts:1") {
		t.Errorf("many: err=%v truncated=%v", err, out["truncated"])
	}
	for name, args := range map[string]map[string]any{
		"a checkout that is not in the catalog": {"query": "late", "owner": "acme", "repo": "private"},
		"another folder":                        {"query": "late", "owner": "acme", "repo": "../proj/private"},
		"a path outside":                        {"query": "late", "path": "../private"},
		"no query":                              {"query": " "},
		"a broken pattern":                      {"query": "(", "regex": true},
	} {
		if out, err := call(usermcp.ToolCodeSearch, args); err == nil {
			t.Errorf("%s: %v", name, out)
		}
	}
	if _, err := f.srv.userMCPCodeSearch(userMCPPrincipal{ActorID: "stranger", Role: config.WebRoleMember}, map[string]any{"project": "proj", "query": "late"}); err == nil {
		t.Error("a person without access searched the project")
	}
	// A repository that cannot be read is named: silence would read as "not there".
	if err := os.RemoveAll(filepath.Join(f.cfg.Projects["proj"].Path, "web")); err != nil {
		t.Fatal(err)
	}
	out, err = call(usermcp.ToolCodeSearch, map[string]any{"query": "late fee"})
	if err != nil || out["repos"].([]map[string]any)[1]["error"] == nil {
		t.Errorf("a missing repository: %v err=%v", out, err)
	}
}

func TestCodeReadGivesAgentsPartOfABigFile(t *testing.T) {
	f, call := codeSearchFixture(t)
	app := func(file string, more map[string]any) map[string]any {
		args := map[string]any{"owner": "acme", "repo": "app", "path": file}
		for k, v := range more {
			args[k] = v
		}
		return args
	}
	for _, tt := range []struct {
		name            string
		args            map[string]any
		from, to, lines int
		clipped         bool
		end             string
	}{
		{"small file", app("fee.go", nil), 1, 4, 4, false, "const lateFee = 5"},
		{"lines", app("fee.go", map[string]any{"from": float64(2), "to": float64(3)}), 2, 3, 4, false, "// The late fee"},
		{"past the end", app("fee.go", map[string]any{"from": float64(4), "to": float64(99)}), 4, 4, 4, false, "const lateFee = 5"},
		{"big file", app("long.txt", nil), 1, 1000, 1500, true, "filler"},
		{"the rest of it", app("long.txt", map[string]any{"from": float64(1001)}), 1001, 1500, 1500, false, "late fee at the end"},
	} {
		out, err := call(usermcp.ToolCodeRead, tt.args)
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		content, _ := out["content"].(string)
		if out["from"] != tt.from || out["to"] != tt.to || out["lines"] != tt.lines || out["clipped"] != tt.clipped ||
			strings.Count(content, "\n") != tt.to-tt.from || !strings.HasSuffix(content, tt.end) {
			t.Errorf("%s: from=%v to=%v lines=%v clipped=%v content=%.80q", tt.name, out["from"], out["to"], out["lines"], out["clipped"], content)
		}
	}
	out, err := call(usermcp.ToolCodeRead, app("min.js", nil))
	if content, _ := out["content"].(string); err != nil || out["lineCut"] != true || len(content) > codeReadMaxBytes || strings.Trim(content, "ก") != "" {
		t.Errorf("one long line: err=%v cut=%v len=%d", err, out["lineCut"], len(content))
	}
	for _, args := range []map[string]any{app("fee.go", map[string]any{"from": float64(5)}), app("fee.go", map[string]any{"from": float64(0)}), app("fee.go", map[string]any{"from": float64(3), "to": float64(2)})} {
		if _, err := call(usermcp.ToolCodeRead, args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	// The code page still gets the whole file.
	whole, err := f.srv.userMCPCodeRead(userMCPPrincipal{ActorID: "member-1", Role: config.WebRoleMember}, map[string]any{"project": "proj", "owner": "acme", "repo": "app", "path": "long.txt"})
	if err != nil || whole["lines"] != 1500 {
		t.Errorf("page: lines=%v err=%v", whole["lines"], err)
	}
}

// Someone whose role is for questions reads and opens a case. Nothing else works,
// whatever the web role would allow, and also for a role that no longer exists.
func TestProjectAgentForQuestionsOnly(t *testing.T) {
	f := projectAgentFixture(t)
	f.cfg.WebAuth.MemberDiscordIDs = append(f.cfg.WebAuth.MemberDiscordIDs, "viewer-1")
	f.cfg.WebAuth.ViewerDiscordIDs = nil
	for _, role := range []string{"operator", "gone"} {
		f.cfg.Projects["proj"].CapabilityByUser["viewer-1"] = role
		names := toolNames(t, f.srv, chatCred("viewer-1"))
		offered := map[string]bool{}
		for _, n := range names {
			offered[n] = true
		}
		if !offered[usermcp.ToolCodeSearch] || !offered[usermcp.ToolCaseCreate] {
			t.Errorf("%s: cannot search or open a case: %v", role, names)
		}
		for name, need := range projectAgentTools {
			if need == readsOnly || name == usermcp.ToolCaseCreate {
				continue
			}
			if offered[name] {
				t.Errorf("%s: offered %s", role, name)
			}
			if _, err := f.srv.ProjectAgentCall(t.Context(), chatCred("viewer-1"), name, map[string]any{"sessionId": "w_here"}); err == nil || !strings.Contains(err.Error(), "is for questions") {
				t.Errorf("%s: %s: err=%v", role, name, err)
			}
		}
	}
	if err := needsGitHubWrites.errFor(chatCred("x"), config.BuiltinCapabilityTemplates["investigator"]); err == nil || !strings.Contains(err.Error(), "GitHub writes") {
		t.Errorf("investigator: %v", err)
	}
	cred := chatCred("viewer-1")
	cred.Caps = agentauth.Caps{ProjectAgent: true, ProjectAgentReadOnly: true}
	if _, err := f.srv.ProjectAgentCall(t.Context(), cred, usermcp.ToolCaseCreate, map[string]any{"title": "x"}); err == nil {
		t.Error("a report turn opened a case")
	}
}

func TestProjectAgentPageSaysWhenGrokIsNotForThisRole(t *testing.T) {
	f := projectAgentFixture(t)
	f.cfg.ProjectAgentModel = "grok-4.6-high"
	for actor, off := range map[string]bool{"viewer-1": true, "member-1": false} {
		out := f.srv.userAPIProjectAgentJSON("proj", userMCPPrincipal{ActorID: actor, Role: config.WebRoleMember}, false)
		if _, has := out["off"]; has != off {
			t.Errorf("%s: off=%v", actor, out["off"])
		}
	}
}
