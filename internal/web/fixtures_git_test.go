package web

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/acoshift/grokwork/internal/codetree"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
)

const testDispatchWorkflowYAML = `name: Deploy
on:
  workflow_dispatch:
    inputs:
      env:
        type: choice
        options: [dev, prod]
        default: dev
`

const testPushOnlyWorkflowYAML = `name: CI
on:
  push:
jobs:
  t:
    runs-on: ubuntu-latest
    steps: [{run: echo hi}]
`

type actionsGHCall struct {
	name string
	args []string
}

// actionsServer is a githubWrites-enabled fixture with a single-repo catalog,
// git-init'd project path, and a fake gh/git runner that serves workflows +
// optionally records dispatch argv.
func actionsServer(t *testing.T) (*Server, *config.Config, *[]actionsGHCall) {
	t.Helper()
	srv, cfg, _ := authOnServer(t)
	cfg.WebAuth.Features.GitHubWrites = true
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	projPath, ok := cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("proj path missing")
	}
	if err := execGitInit(t, projPath); err != nil {
		t.Fatal(err)
	}
	calls := make([]actionsGHCall, 0, 8)
	srv.ghRunner = func(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
		calls = append(calls, actionsGHCall{name: name, args: append([]string(nil), args...)})
		joined := name + " " + strings.Join(args, " ")
		switch {
		case name == "gh" && strings.HasPrefix(strings.Join(args, " "), "workflow list"):
			return []byte(`[
				{"id":11,"name":"Deploy","path":".github/workflows/deploy.yml","state":"active"},
				{"id":12,"name":"CI","path":".github/workflows/ci.yml","state":"active"}
			]`), nil
		case name == "gh" && strings.HasPrefix(strings.Join(args, " "), "run list"):
			return []byte(`[
				{"databaseId":99,"number":3,"attempt":1,"displayTitle":"Deploy run",
				 "workflowName":"Deploy","workflowDatabaseId":11,"headBranch":"main",
				 "headSha":"abcdef0123456789","event":"workflow_dispatch","status":"completed",
				 "conclusion":"success","url":"https://github.com/acme/app/actions/runs/99",
				 "createdAt":"2026-08-01T12:00:00Z","updatedAt":"2026-08-01T12:05:00Z"}
			]`), nil
		case name == "gh" && strings.Contains(joined, "workflow run"):
			return nil, nil
		case name == "git" && strings.Contains(joined, "rev-parse --verify"):
			return []byte("abc123deadbeef\n"), nil
		case name == "git" && strings.Contains(joined, "cat-file blob"):
			if strings.Contains(joined, "deploy.yml") {
				return []byte(testDispatchWorkflowYAML), nil
			}
			if strings.Contains(joined, "ci.yml") {
				return []byte(testPushOnlyWorkflowYAML), nil
			}
			return nil, fmt.Errorf("unknown blob: %s", joined)
		case name == "git" && strings.Contains(joined, "for-each-ref"):
			return []byte("main\nfeature\nHEAD\nproduction\n"), nil
		case name == "gh" && strings.Contains(joined, "run view") && strings.Contains(joined, "--log"):
			// Long unwrapped line exercises the log-block overflow constraint;
			// buildx push lines feed the Build summary section.
			return []byte(strings.Join([]string{
				"build\tCheckout\t" + strings.Repeat("x", 400),
				"build\tBuild and push\t#18 pushing manifest for ghcr.io/acme/app:main@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				"build\tCheckout\tok",
			}, "\n")), nil
		case name == "gh" && strings.Contains(joined, "run view"):
			return []byte(`{
				"attempt":1,"displayTitle":"Deploy run","workflowName":"Deploy",
				"headBranch":"main","headSha":"abcdef0","event":"workflow_dispatch",
				"status":"completed","conclusion":"success",
				"url":"https://github.com/acme/app/actions/runs/99",
				"createdAt":"2026-08-01T12:00:00Z","updatedAt":"2026-08-01T12:05:00Z",
				"jobs":[{"databaseId":1,"name":"build","status":"completed","conclusion":"success",
				  "url":"https://github.com/acme/app/actions/runs/99/job/1",
				  "startedAt":"2026-08-01T12:00:00Z","completedAt":"2026-08-01T12:01:00Z",
				  "steps":[{"name":"Checkout","status":"completed","conclusion":"success","number":1}]}]
			}`), nil
		}
		return nil, fmt.Errorf("unexpected command: %s", joined)
	}
	return srv, cfg, &calls
}

func actionsDispatchCall(calls []actionsGHCall) (actionsGHCall, bool) {
	for _, c := range calls {
		if c.name == "gh" && len(c.args) > 0 && c.args[0] == "workflow" && len(c.args) > 1 && c.args[1] == "run" {
			return c, true
		}
	}
	return actionsGHCall{}, false
}

type codeFixture struct {
	srv   *Server
	cfg   *config.Config
	app   string
	first string
	head  string
}

func newCodeFixture(t *testing.T) codeFixture {
	t.Helper()
	srv, cfg, _ := testServer(t)
	root, ok := cfg.ProjectPath("proj")
	if !ok {
		t.Fatal("proj path")
	}
	app := filepath.Join(root, "app")
	api := filepath.Join(root, "api")
	if err := execGitInit(t, app); err != nil {
		t.Fatal(err)
	}
	if err := execGitInit(t, api); err != nil {
		t.Fatal(err)
	}
	first := strings.TrimSpace(gitOut(t, app, "rev-parse", "HEAD"))

	write := func(name string, body []byte) {
		t.Helper()
		path := filepath.Join(app, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("README", []byte("two\n"))
	write("src/main.go", []byte("package main\n"))
	write("src/view.go", []byte(strings.Join([]string{
		"package view",
		"",
		`import "fmt"`,
		"",
		"// one",
		"// two",
		"// three",
		"// four",
		"func show() string {",
		`	return fmt.Sprintf("%s", "<script>alert(1)</script>")`,
		"}",
		"// end",
	}, "\n")+"\n"))
	write("page.html", []byte("<html><script>alert(1)</script></html>\n"))
	write(".hidden", []byte("dot\n"))
	write("*", []byte("star\n"))
	write("bin.dat", []byte{'a', 0, 'b'})
	write("big.bin", bytes.Repeat([]byte{'a'}, codetree.MaxBlobBytes+1))
	write("long.txt", []byte(strings.Repeat("x\n", codeMaxLines+1)))
	write("pointer", []byte("version https://git-lfs.github.com/spec/v1\noid sha256:4d7a214614ab2935c943f9e0ff69d22eadbb8f32b1258daaa5e2ca24d17e2393\nsize 12345\n"))
	if err := os.Symlink("../outside", filepath.Join(app, "link")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, app, "--literal-pathspecs", "add", "--", ".")
	gitIn(t, app, "update-index", "--add", "--cacheinfo", "160000,"+first+",mods/lib")
	gitIn(t, app, "commit", "-m", "files")
	head := strings.TrimSpace(gitOut(t, app, "rev-parse", "HEAD"))
	gitIn(t, app, "tag", "v1")
	gitIn(t, app, "update-ref", "refs/remotes/origin/main", "HEAD")
	gitIn(t, app, "update-ref", "refs/remotes/origin/feature", first)
	gitIn(t, app, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	if err := os.WriteFile(filepath.Join(api, "from-api.txt"), []byte("from api\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, api, "add", "from-api.txt")
	gitIn(t, api, "commit", "-m", "api file")
	gitIn(t, api, "update-ref", "refs/remotes/origin/main", "HEAD")
	gitIn(t, api, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{
		{Owner: "acme", Repo: "app"},
		{Owner: "acme", Repo: "api"},
	}); err != nil {
		t.Fatal(err)
	}
	return codeFixture{srv: srv, cfg: cfg, app: app, first: first, head: head}
}

func recordCodeRun(t *testing.T, dst *[][]string) codetree.Runner {
	t.Helper()
	return func(ctx context.Context, dir string, maxOut int64, args ...string) ([]byte, error) {
		*dst = append(*dst, append([]string(nil), args...))
		return codetree.Run(ctx, dir, maxOut, args...)
	}
}

func assertArgsOmit(t *testing.T, args [][]string, bad string) {
	t.Helper()
	for _, cmd := range args {
		for _, arg := range cmd {
			if strings.Contains(arg, bad) {
				t.Fatalf("git arg %q contains %q in %q", arg, bad, cmd)
			}
		}
	}
}

func auditFile(t *testing.T, dataDir string) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dataDir, "audit", "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 {
		t.Fatalf("audit files %v", matches)
	}
	return matches[0]
}

func gitworktreeOutput(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func setupWebCherryPickRepo(t *testing.T) (remote, main string) {
	t.Helper()
	remote = filepath.Join(t.TempDir(), "remote.git")
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run(t.TempDir(), "init", "--bare", remote)
	seed := t.TempDir()
	run(seed, "init")
	run(seed, "branch", "-M", "main")
	run(seed, "config", "user.name", "test")
	run(seed, "config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(seed, "README"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(seed, "add", "README")
	run(seed, "commit", "-m", "init")
	run(seed, "remote", "add", "origin", remote)
	run(seed, "push", "-u", "origin", "main")
	run(seed, "branch", "staging")
	run(seed, "push", "-u", "origin", "staging")
	run(seed, "checkout", "main")
	if err := os.WriteFile(filepath.Join(seed, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(seed, "add", "b.txt")
	run(seed, "commit", "-m", "b")
	run(seed, "push", "origin", "main")

	main = filepath.Join(t.TempDir(), "main")
	cmd := exec.Command("git", "clone", remote, main)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("clone: %v\n%s", err, out)
	}
	run(main, "checkout", "main")
	run(main, "config", "user.name", "test")
	run(main, "config", "user.email", "test@example.com")
	return remote, main
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=t@e.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=t@e.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func pointMergeProjectAt(cfg *config.Config, clone string) {
	pc := cfg.Projects["proj"]
	pc.Path = clone
	pc.RepoFetchIntervalMinutes = new(0)
	cfg.Projects["proj"] = pc
}

func advanceRemote(t *testing.T, seed string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(seed, "a.txt"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, seed, "add", "a.txt")
	gitRun(t, seed, "commit", "-m", "v2")
	gitRun(t, seed, "push", "origin", "main")
}

func testRemotePair(t *testing.T) (remote, seed string) {
	t.Helper()
	remote = t.TempDir()
	gitRun(t, remote, "init", "--bare")
	// The receiving side of a push does not see setTestGitConfig: git clears
	// that environment for it.
	gitRun(t, remote, "config", "receive.autogc", "false")
	seed = t.TempDir()
	gitRun(t, seed, "init")
	if err := os.WriteFile(filepath.Join(seed, "a.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, seed, "add", "a.txt")
	gitRun(t, seed, "commit", "-m", "v1")
	gitRun(t, seed, "branch", "-M", "main")
	gitRun(t, seed, "remote", "add", "origin", remote)
	gitRun(t, seed, "push", "-u", "origin", "main")
	gitRun(t, remote, "symbolic-ref", "HEAD", "refs/heads/main")
	return remote, seed
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

const (
	branchHead = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	branchBase = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	branchNode = "PR_kwDOAtest"
)

func rememberBranch(t *testing.T, srv *Server, status, mergeable string) {
	t.Helper()
	if !srv.bot.RememberMergeStatus("acme", "app", 9, ghpr.MergeStatus{
		HeadSHA: branchHead, BaseTip: branchBase,
		Mergeable: mergeable, MergeStateStatus: status,
	}, branchHead, branchBase) {
		t.Fatal("remember")
	}
}

func installBranchView(t *testing.T, srv *Server, state, headName string) {
	t.Helper()
	installBranchViewCalls(t, srv, state, headName, nil, nil)
}

func installBranchViewCalls(t *testing.T, srv *Server, state, headName string, mu *sync.Mutex, calls *[]string) {
	t.Helper()
	view := fmt.Sprintf(`{"number":9,"url":"https://github.com/acme/app/pull/9","title":"Ship","state":%q,"isDraft":false,"reviewDecision":"","headRefOid":%q,"headRefName":%q,"baseRefName":"main","baseRefOid":%q,"body":"b","author":{"login":"z"},"additions":1,"deletions":0,"changedFiles":1,"comments":[],"id":%q}`,
		state, branchHead, headName, branchBase, branchNode)
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := name + " " + strings.Join(args, " ")
		if mu != nil && calls != nil {
			mu.Lock()
			*calls = append(*calls, joined)
			mu.Unlock()
		}
		if strings.Contains(joined, "api graphql") {
			return []byte(`{"data":{"updatePullRequestBranch":{"pullRequest":{"url":"https://github.com/acme/app/pull/9"}}}}`), nil
		}
		if strings.Contains(joined, "pr view") {
			return []byte(view), nil
		}
		return []byte("{}"), nil
	}
}
