package web

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/codetree"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// Following next must show every file once, whatever ended each answer.
func TestCodeSearchPagesReachEverything(t *testing.T) {
	f, call := codeSearchFixture(t)
	many := map[string]string{}
	var want []string
	folder := strings.Repeat("m", 200) // long names fill an answer with few files
	for i := range 200 {
		name := fmt.Sprintf("%s/%03d.go", folder, i)
		many[name] = strings.Repeat("common "+strings.Repeat("y", i)+"\n", 1+i%4)
		want = append(want, name)
	}
	many[folder+"/skip_test.go"] = "common\n"
	commitFiles(t, filepath.Join(f.cfg.Projects["proj"].Path, "app"), many)
	args := map[string]any{"query": "common", "owner": "acme", "repo": "app", "glob": "*.go", "exclude": "*_test.go"}
	for _, filesOnly := range []bool{false, true} {
		args["filesOnly"] = filesOnly
		delete(args, "after")
		var got []string
		for page := 0; ; page++ {
			if page > 40 {
				t.Fatal("no end")
			}
			out, err := call(usermcp.ToolCodeSearch, args)
			if err != nil {
				t.Fatal(err)
			}
			row := out["repos"].([]map[string]any)[0]
			if filesOnly {
				for _, c := range row["files"].([]codetree.FileCount) {
					got = append(got, c.Path)
				}
			} else {
				for _, h := range row["files"].([]codeFileHits) {
					got = append(got, h.Path)
				}
			}
			if raw, _ := json.Marshal(out); len(raw) > codeSearchMaxBytes*13/10 {
				t.Errorf("page %d has %d bytes", page, len(raw))
			}
			if out["truncated"] != true {
				if page == 0 {
					t.Errorf("filesOnly=%v: all of it fitted in one answer", filesOnly)
				}
				break
			}
			args["after"] = row["next"]
		}
		// A file that was cut off is shown again on the next page.
		if got = slices.Compact(got); !slices.Equal(got, want) {
			t.Errorf("filesOnly=%v: %d files, want %d", filesOnly, len(got), len(want))
		}
	}
	delete(args, "owner")
	delete(args, "repo")
	delete(args, "after")
	if _, err := call(usermcp.ToolCodeSearch, args); err != nil {
		t.Errorf("no after, no repository: %v", err)
	}
	args["after"] = folder + "/001.go"
	if _, err := call(usermcp.ToolCodeSearch, args); err == nil {
		t.Error("after without a repository was accepted")
	}
	out, err := call(usermcp.ToolCodeSearch, map[string]any{"query": "late", "glob": "*.ts,!fee.*"})
	if err != nil || codeFound(out) != "" || len(out["noMatchIn"].([]string)) != 2 {
		t.Errorf("a pattern to leave out: %v err=%v", out, err)
	}
	if _, err := call(usermcp.ToolCodeSearch, map[string]any{"query": "late", "glob": "../*"}); err == nil {
		t.Error("accepted a glob outside the repository")
	}
}

func TestCodeOverview(t *testing.T) {
	f, call := codeSearchFixture(t)
	app := filepath.Join(f.cfg.Projects["proj"].Path, "app")
	commitFiles(t, app, map[string]string{
		"README.md": "# App\n" + strings.Repeat("ก", codeOverviewReadme), "AGENTS.md": "agents\n", "api/README.md": "api\n",
		"api/fee/a.go": "a\n", "api/fee/b.go": "b\n", "api/x.go": "x\n", "web/p.ts": "p\n", "readme.go": "no\n",
	})
	out, err := call(usermcp.ToolCodeOverview, map[string]any{"owner": "acme", "repo": "app"})
	if err != nil {
		t.Fatal(err)
	}
	row := out["repos"].([]map[string]any)[0]
	if got := fmt.Sprint(row["folders"]); got != "[{api 4} {api/fee 2} {web 1}]" {
		t.Errorf("folders=%s", got)
	}
	if got := fmt.Sprint(row["docs"]); got != "[README.md AGENTS.md api/README.md]" {
		t.Errorf("docs=%s", got)
	}
	start := row["start"].(map[string]any)
	if text := start["content"].(string); start["path"] != "README.md" || start["clipped"] != true || !strings.HasPrefix(text, "# App\n") || strings.Contains(text, "\uFFFD") || len(text) > codeOverviewReadme {
		t.Errorf("start: %v %d bytes", start["path"], len(text))
	}
	if !strings.Contains(fmt.Sprint(row["types"]), "{*.go 5}") || row["files"] != 11 {
		t.Errorf("types=%v files=%v", row["types"], row["files"])
	}
	// All repositories: short, and the one outside the catalog is not there.
	out, err = call(usermcp.ToolCodeOverview, nil)
	if err != nil {
		t.Fatal(err)
	}
	rows := out["repos"].([]map[string]any)
	if len(rows) != 2 || rows[0]["repo"] != "app" || rows[0]["start"] != nil || rows[1]["repo"] != "web" {
		t.Errorf("rows=%v", rows)
	}
	if _, err := call(usermcp.ToolCodeOverview, map[string]any{"owner": "acme", "repo": "private"}); err == nil {
		t.Error("read a checkout that is not in the catalog")
	}
	if _, err := call(usermcp.ToolCodeOverview, map[string]any{"owner": "acme", "repo": "app", "ref": "gone"}); err == nil {
		t.Error("answered for a branch that is not there")
	}
}

func TestCommitsListOfAFileAndLines(t *testing.T) {
	f, call := codeSearchFixture(t)
	dir := filepath.Join(f.cfg.Projects["proj"].Path, "app")
	change := func(subject, body string) {
		t.Helper()
		commitFiles(t, dir, map[string]string{"fee.go": body})
		if out, err := exec.Command("git", "-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--amend", "-m", subject).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	change("Raise the fee (#12)", "package app\n\n// The late fee\nconst lateFee = 7\n")
	change("Say more (#13)", "package app // money\n\n// The late fee\nconst lateFee = 7\n")
	args := func(more map[string]any) map[string]any {
		m := map[string]any{"owner": "acme", "repo": "app"}
		for k, v := range more {
			m[k] = v
		}
		return m
	}
	subjects := func(more map[string]any) string {
		t.Helper()
		out, err := call(usermcp.ToolCommitsList, args(more))
		if err != nil {
			t.Fatal(err)
		}
		if out["refs"] != nil {
			t.Error("the answer has all branches")
		}
		var s []string
		for _, c := range out["commits"].([]map[string]any) {
			s = append(s, fmt.Sprintf("%v %v", c["subject"], c["pullRequest"]))
		}
		return strings.Join(s, "|")
	}
	if got := subjects(map[string]any{"path": "fee.go"}); got != "Say more (#13) 13|Raise the fee (#12) 12|files <nil>" {
		t.Errorf("file: %s", got)
	}
	if got := subjects(map[string]any{"path": "fee.go", "from": float64(4)}); got != "Raise the fee (#12) 12|files <nil>" {
		t.Errorf("line 4: %s", got)
	}
	if got := subjects(map[string]any{"path": "long.txt"}); got != "files <nil>" {
		t.Errorf("other file: %s", got)
	}
	for want, more := range map[string]map[string]any{
		"has 4 lines":     {"path": "fee.go", "from": float64(9)},
		"line numbers":    {"path": "fee.go", "from": float64(3), "to": float64(2)},
		"file in path":    {"from": float64(3)},
		"no history":      {"path": "gone.go", "from": float64(1)},
		"no commit":       {"path": "gone.go"},
		"invalid path":    {"path": "../web/src/fee.ts"},
		"no branch or ta": {"path": "fee.go", "ref": "gone"},
	} {
		if _, err := call(usermcp.ToolCommitsList, args(more)); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), dir) {
			t.Errorf("%v: err=%v, want %q", more, err, want)
		}
	}
	if _, err := call(usermcp.ToolCommitsList, map[string]any{"path": "fee.go"}); err == nil {
		t.Error("two repositories and none named")
	}
}
