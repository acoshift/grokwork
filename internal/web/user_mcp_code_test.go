package web

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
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
	f.srv.ghRunner = nil // the real git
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

// codeFound lists the lines that matched in an answer of code_search.
func codeFound(out map[string]any) string {
	var hits []string
	for _, r := range out["repos"].([]map[string]any) {
		files, _ := r["files"].([]codeFileHits)
		for _, file := range files {
			for _, b := range file.Blocks {
				for line := range strings.SplitSeq(b.Text, "\n") {
					n, _, _ := strings.Cut(line, ":")
					if _, err := strconv.Atoi(n); err == nil {
						hits = append(hits, fmt.Sprintf("%s/%s:%s", r["repo"], file.Path, n))
					}
				}
			}
		}
	}
	return strings.Join(hits, " ")
}

func TestCodeSearchCoversTheCatalogOnly(t *testing.T) {
	f, call := codeSearchFixture(t)
	found := codeFound
	out, err := call(usermcp.ToolCodeSearch, map[string]any{"query": "LATE FEE"})
	if err != nil {
		t.Fatal(err)
	}
	if got := found(out); got != "app/fee.go:3 app/long.txt:1500 web/src/fee.ts:1" || out["truncated"] != false {
		t.Errorf("found=%s truncated=%v", got, out["truncated"])
	}
	first := out["repos"].([]map[string]any)[1]["files"].([]codeFileHits)[0]
	if got := first.URL; got != "http://127.0.0.1:8787/projects/proj/code?file=src%2Ffee.ts&repo=acme%2Fweb" {
		t.Errorf("url=%v", got)
	}
	if out, err = call(usermcp.ToolCodeSearch, map[string]any{"query": "late ?fee", "regex": true, "owner": "acme", "repo": "app", "path": "fee.go"}); err != nil || found(out) != "app/fee.go:3 app/fee.go:4" {
		t.Errorf("narrowed: %v err=%v", out, err)
	}
	// A file with many matches shows some, counts the rest, and leaves room for others.
	if out, err = call(usermcp.ToolCodeSearch, map[string]any{"query": "l"}); err != nil || !strings.HasSuffix(found(out), " web/src/fee.ts:1") {
		t.Errorf("many: err=%v found=%v", err, found(out))
	} else if long := out["repos"].([]map[string]any)[0]["files"].([]codeFileHits)[1]; long.Path != "long.txt" || long.More != 1490 {
		t.Errorf("many: %s has %d more", long.Path, long.More)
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

func TestCodeSearchShowsLinesAndSharesTheAnswer(t *testing.T) {
	f, call := codeSearchFixture(t)
	out, err := call(usermcp.ToolCodeSearch, map[string]any{"query": "lateFee", "context": float64(1)})
	if err != nil {
		t.Fatal(err)
	}
	repos := out["repos"].([]map[string]any)
	if len(repos) != 1 || !slices.Equal(out["noMatchIn"].([]string), []string{"acme/web"}) {
		t.Errorf("repos=%v without=%v", repos, out["noMatchIn"])
	}
	if got := repos[0]["files"].([]codeFileHits)[0].Blocks[0]; got != (codeBlockHits{From: 3, Text: "3-// The late fee\n4:const lateFee = 5"}) {
		t.Errorf("block=%+v", got)
	}
	if _, err := call(usermcp.ToolCodeSearch, map[string]any{"query": "x", "context": float64(-1)}); err == nil {
		t.Error("accepted context -1")
	}
	// A word that is everywhere: a few lines from each file, below the size limit,
	// and nothing is left out in silence.
	many := map[string]string{}
	for i := range 90 {
		many[fmt.Sprintf("m/%02d.txt", i)] = strings.Repeat("common "+strings.Repeat("y", 280)+"\n", 30)
	}
	commitFiles(t, filepath.Join(f.cfg.Projects["proj"].Path, "app"), many)
	commitFiles(t, filepath.Join(f.cfg.Projects["proj"].Path, "web"), map[string]string{"few.ts": "common\n"})
	out, err = call(usermcp.ToolCodeSearch, map[string]any{"query": "common"})
	if err != nil || out["truncated"] != true {
		t.Fatalf("truncated=%v err=%v", out["truncated"], err)
	}
	repos = out["repos"].([]map[string]any)
	files, _ := repos[0]["files"].([]codeFileHits)
	also, _ := repos[0]["alsoIn"].([]string)
	if out["context"] != 0 || len(also) == 0 || slices.ContainsFunc(files, func(f codeFileHits) bool { return f.Path == also[0] }) {
		t.Errorf("context=%v also in %v", out["context"], also)
	}
	if len(files) < 5 || files[0].URL != "" || files[0].More != 27 || !strings.HasSuffix(codeFound(out), " web/few.ts:1") {
		t.Errorf("files=%d more=%d", len(files), files[0].More)
	}
	if raw, _ := json.Marshal(out); len(raw) > codeSearchMaxBytes*11/10 {
		t.Errorf("answer has %d bytes", len(raw))
	}
	// One block that is bigger than the whole answer is cut, not dropped.
	commitFiles(t, filepath.Join(f.cfg.Projects["proj"].Path, "app"), map[string]string{"wall.txt": strings.Repeat("wall "+strings.Repeat("y", 290)+"\n", 199)})
	out, err = call(usermcp.ToolCodeSearch, map[string]any{"query": "wall", "path": "wall.txt", "owner": "acme", "repo": "app"})
	if n := strings.Count(codeFound(out), " "); err != nil || out["truncated"] != true || n < 50 {
		t.Errorf("one big block: %d lines, truncated=%v err=%v", n, out["truncated"], err)
	}
}

// An agent that asks for a branch must not get another one, without a word.
func TestCodeToolsReadTheBranchThatIsNamed(t *testing.T) {
	f, call := codeSearchFixture(t)
	dir := filepath.Join(f.cfg.Projects["proj"].Path, "app")
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	first := git("rev-parse", "HEAD")
	git("update-ref", "refs/remotes/origin/main", "HEAD")
	commitFiles(t, dir, map[string]string{"fee.go": "package app\n\nconst lateFee = 9 // on the branch\n"})
	git("update-ref", "refs/remotes/origin/feat/late-fee", "HEAD")
	git("tag", "v1", "HEAD")
	args := func(more map[string]any) map[string]any {
		m := map[string]any{"owner": "acme", "repo": "app", "path": "fee.go", "query": "lateFee"}
		maps.Copy(m, more)
		return m
	}
	for ref, onBranch := range map[string]bool{
		"": false, "HEAD": false, "main": false, "origin/main": false, "refs/heads/main": false, first: false, first[:8]: false,
		"feat/late-fee": true, "origin/feat/late-fee": true, "refs/remotes/origin/feat/late-fee": true, "v1": true, "refs/tags/v1": true,
	} {
		read, err := call(usermcp.ToolCodeRead, args(map[string]any{"ref": ref}))
		content, _ := read["content"].(string)
		if err != nil || strings.Contains(content, "on the branch") != onBranch {
			t.Errorf("read %q: %q err=%v", ref, content, err)
		}
		found, err := call(usermcp.ToolCodeSearch, args(map[string]any{"ref": ref}))
		if want := map[bool]string{false: "app/fee.go:4", true: "app/fee.go:3"}[onBranch]; err != nil || codeFound(found) != want {
			t.Errorf("search %q: %v err=%v", ref, found, err)
		}
		// The link opens what was read, and not the main branch.
		if link, _ := read["url"].(string); strings.Contains(link, "commit=") != (ref != "") {
			t.Errorf("%q: url=%s", ref, link)
		}
	}
	for _, tool := range []string{usermcp.ToolCodeRead, usermcp.ToolCodeSearch, usermcp.ToolCodeList, usermcp.ToolCommitsList} {
		more := map[string]any{"ref": "late-fees"}
		if tool == usermcp.ToolCodeList {
			more["path"] = ""
		}
		if _, err := call(tool, args(more)); err == nil || !strings.Contains(err.Error(), "origin/feat/late-fee") {
			t.Errorf("%s: err=%v", tool, err)
		}
		more["ref"] = "feat/late-fee"
		if _, err := call(tool, args(more)); err != nil {
			t.Errorf("%s: %v", tool, err)
		}
		more["ref"] = strings.Repeat("ab", 20)
		if _, err := call(tool, args(more)); err == nil {
			t.Errorf("%s: accepted a commit that is not here", tool)
		}
	}
	// Two repositories, and the call does not say which.
	for _, tool := range []string{usermcp.ToolCodeRead, usermcp.ToolCodeList, usermcp.ToolCodeSearch} {
		if _, err := call(tool, map[string]any{"path": "fee.go", "query": "late", "ref": "main"}); err == nil || !strings.Contains(err.Error(), "acme/web") {
			t.Errorf("%s without a repository: %v", tool, err)
		}
	}
	// The branches come with the top folder only, and the page's commit menu never.
	for path, want := range map[string]bool{"": true, "m": false} {
		commitFiles(t, dir, map[string]string{"m/a.txt": path + "\n"})
		git("update-ref", "refs/remotes/origin/main", "HEAD")
		out, err := call(usermcp.ToolCodeList, map[string]any{"owner": "acme", "repo": "app", "path": path})
		if _, has := out["branches"]; err != nil || has != want || out["commits"] != nil {
			t.Errorf("list %q: branches=%v commits=%v err=%v", path, has, out["commits"], err)
		}
	}
	// A person's page falls back, because a bookmark may name a branch that is gone.
	person := userMCPPrincipal{ActorID: "member-1", Role: config.WebRoleMember, Source: webAPISource}
	if out, err := f.srv.userMCPCodeRead(person, map[string]any{"project": "proj", "owner": "acme", "repo": "app", "path": "fee.go", "ref": "gone"}); err != nil || out["ref"] != "origin/main" {
		t.Errorf("page: %v err=%v", out["ref"], err)
	}
}

func TestCodeReadSeveralPlaces(t *testing.T) {
	_, call := codeSearchFixture(t)
	out, err := call(usermcp.ToolCodeRead, map[string]any{"owner": "acme", "repo": "app", "files": []any{
		map[string]any{"path": "fee.go", "from": float64(4)},
		map[string]any{"path": "gone.go"},
		map[string]any{"path": "src/fee.ts", "owner": "acme", "repo": "web"},
		map[string]any{"path": "x.go", "owner": "acme", "repo": "private"},
		"fee.go",
		map[string]any{"path": "min.js"},
		map[string]any{"path": "long.txt"},
		map[string]any{"path": "min.js"},
		7,
	}})
	if err != nil {
		t.Fatal(err)
	}
	rows := out["files"].([]map[string]any)
	total := 0
	for _, r := range rows {
		content, _ := r["content"].(string)
		total += len(content)
	}
	if total > codeReadMaxBytes {
		t.Errorf("%d bytes in all", total)
	}
	if rows[0]["content"] != "const lateFee = 5" || rows[0]["repo"] != "app" || rows[2]["content"] != "// late fee" || rows[2]["repo"] != "web" || rows[4]["lines"] != 4 {
		t.Errorf("rows=%v", rows[:5])
	}
	for _, i := range []int{1, 3, 8} {
		if rows[i]["error"] == nil || rows[i]["content"] != nil {
			t.Errorf("row %d: %v", i, rows[i])
		}
	}
	// min.js does not fit behind the others, and the next file still does.
	if rows[5]["clipped"] != true || rows[5]["content"] != nil || rows[6]["to"] != 1000 || rows[7]["clipped"] != true {
		t.Errorf("sizes: %v / %v / %v", rows[5], rows[6]["to"], rows[7])
	}
	for name, args := range map[string]map[string]any{
		"both":     {"path": "fee.go", "files": []any{map[string]any{"path": "fee.go"}}},
		"too many": {"files": slices.Repeat([]any{map[string]any{"path": "fee.go"}}, codeReadMaxFiles+1)},
		"neither":  {"owner": "acme", "repo": "app"},
	} {
		if _, err := call(usermcp.ToolCodeRead, args); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Someone whose role is for questions reads, opens a case, and writes to people. Nothing else works,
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
		if !offered[usermcp.ToolCodeSearch] || !offered[usermcp.ToolCaseCreate] || !offered[usermcp.ToolMessageSend] {
			t.Errorf("%s: cannot search or open a case: %v", role, names)
		}
		for name, need := range projectAgentTools {
			if need == readsOnly || need == writesPeople || name == usermcp.ToolCaseCreate {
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
	for name, need := range projectAgentTools {
		if need != writesPeople {
			continue
		}
		if _, err := f.srv.ProjectAgentCall(t.Context(), cred, name, nil); err == nil || !strings.Contains(err.Error(), "only reports") {
			t.Errorf("a report turn may use %s: %v", name, err)
		}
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
