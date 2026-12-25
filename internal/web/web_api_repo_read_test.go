package web

import (
	"context"
	"encoding/base64"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/codetree"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestWebAPICode(t *testing.T) {
	fx := newCodeFixture(t)
	c := webAPIOpen(fx.srv)
	const at = "?owner=acme&repo=app"
	list := func(query string) webAPIReply {
		t.Helper()
		return c.get(t, "/projects/proj/code"+at+query).want(t, 200)
	}
	read := func(query string) webAPIReply {
		t.Helper()
		return c.get(t, "/projects/proj/code/file"+at+query).want(t, 200)
	}

	root := list("")
	names := []string{}
	for _, e := range root.rows("entries") {
		names = append(names, e["name"].(string))
	}
	// Folders first.
	if mods, src, hidden := slices.Index(names, "mods"), slices.Index(names, "src"), slices.Index(names, ".hidden"); mods < 0 || src < mods || hidden < src {
		t.Fatalf("entries=%v", names)
	}
	if root.str("ref") != "origin/main" || root.str("commit") != fx.head {
		t.Fatalf("root is %s at %s", root.str("ref"), root.str("commit"))
	}
	if api := c.get(t, "/projects/proj/code?owner=acme&repo=api").want(t, 200); !slices.Contains(jsonStrings(api.rows("entries"), "name"), "from-api.txt") {
		t.Fatalf("api=%s", api.raw)
	}
	for _, tc := range []struct{ query, want string }{
		{"&path=src/main.go", "package main"},
		{"&path=%2A", "star"}, // a name, not a pattern
		{"&path=README", "two"},
		{"&path=README&commit=" + fx.first, "hi"},
		{"&path=README&ref=origin/feature", "hi"},
		{"&path=README&ref=refs/tags/v1", "two"},
		{"&path=pointer", "version https://git-lfs.github.com/spec/v1"},
	} {
		if got := read(tc.query); !strings.HasPrefix(got.str("content"), tc.want) {
			t.Errorf("%s: %q", tc.query, got.str("content"))
		}
	}
	for query, flag := range map[string]string{"&path=bin.dat": "binary", "&path=big.bin": "tooBig", "&path=long.txt": "tooMany", "&path=pointer": "lfs", "&path=link": "symlink", "&path=mods/lib": "submodule"} {
		got := read(query)
		if got.body[flag] != true || (flag != "lfs" && got.body["content"] != nil) {
			t.Errorf("%s is not marked %s: %.300s", query, flag, got.raw)
		}
	}
	// A path that this commit does not have.
	c.get(t, "/projects/proj/code/file"+at+"&path=page.html&commit="+fx.first).want(t, 404)
}

func TestWebAPICodeRaw(t *testing.T) {
	fx := newCodeFixture(t)
	c := webAPIOpen(fx.srv)
	raw := func(path string) webAPIReply {
		t.Helper()
		return c.get(t, "/projects/proj/code/raw?owner=acme&repo=app&path="+path)
	}
	// A page from the repo is text, never markup.
	if html := raw("page.html").want(t, 200); html.str("contentType") != "text/plain; charset=utf-8" || !strings.Contains(html.str("content"), "<script>alert(1)</script>") {
		t.Fatalf("html=%s", html.raw)
	}
	bin := raw("bin.dat").want(t, 200)
	if body, err := base64.StdEncoding.DecodeString(bin.str("content")); err != nil || string(body) != "a\x00b" || bin.str("contentType") != "application/octet-stream" {
		t.Fatalf("binary=%s", bin.raw)
	}
	raw("big.bin").refused(t, 400, "too large")
	raw("src").refused(t, 400, "not a file")
	raw("").refused(t, 400, "path is required")
	raw("no/such").want(t, 404)
}

// What the caller types never becomes a git option, a ref that is not
// offered, or a path outside the tree.
func TestWebAPICodeRefusesOddInput(t *testing.T) {
	fx := newCodeFixture(t)
	c := webAPIOpen(fx.srv)
	var args [][]string
	fx.srv.codeRunner = recordCodeRun(t, &args)
	for _, route := range []string{"/code", "/code/file", "/code/raw"} {
		for query, bad := range map[string]string{"commit=-abcdef1&path=README": "-abcdef1", "path=../etc/passwd": "..", "path=/etc/passwd": "/etc"} {
			args = nil
			if got := c.get(t, "/projects/proj"+route+"?owner=acme&repo=app&"+query); got.code != 400 || !strings.Contains(got.raw, "invalid") {
				t.Errorf("%s?%s: %d %s", route, query, got.code, got.raw)
			}
			assertArgsOmit(t, args, bad)
		}
	}
	for _, ref := range []string{"refs/heads/main", "HEAD", "-upload-pack=evil"} {
		args = nil
		got := c.get(t, "/projects/proj/code?owner=acme&repo=app&ref="+url.QueryEscape(ref)).want(t, 200)
		if got.str("ref") != "origin/main" {
			t.Errorf("ref %q shows %q", ref, got.str("ref"))
		}
		assertArgsOmit(t, args, ref)
	}
	fx.srv.codeRunner = func(_ context.Context, dir string, _ int64, args ...string) ([]byte, error) {
		t.Errorf("git ran in %s: %v", dir, args)
		return nil, codetree.ErrNotFound
	}
	if err := fx.cfg.SetProjectGitHubRepos("proj", nil); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"../secret-leak", "..", "foo/bar"} {
		c.get(t, "/projects/proj/code?owner=acme&repo="+url.QueryEscape(repo)).want(t, 400)
	}
}

// A search by name looks in the tree on screen.
func TestWebAPICodeQueryFollowsTheTree(t *testing.T) {
	fx := newCodeFixture(t)
	c := webAPIOpen(fx.srv)
	find := func(query string) string {
		t.Helper()
		return c.get(t, "/projects/proj/code?owner=acme&repo=app&q=view.go"+query).want(t, 200).raw
	}
	if got := find(""); !strings.Contains(got, "src/view.go") {
		t.Fatalf("head: %s", got)
	}
	for _, query := range []string{"&commit=" + fx.first, "&ref=origin/feature"} {
		if got := find(query); strings.Contains(got, "src/view.go") {
			t.Errorf("%s: found a file that this tree does not have", query)
		}
	}
}

// diffDirs records where the server runs git diff.
func diffDirs(srv *Server) *[]string {
	dirs := &[]string{}
	inner := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "git" && args[0] == "diff" {
			*dirs = append(*dirs, dir)
		}
		return inner(ctx, dir, name, args...)
	}
	return dirs
}

func TestWebAPISessionDiffDirectory(t *testing.T) {
	srv := workflowServer(t)
	proj, _ := srv.cfg.ProjectPath("proj")
	if err := execGitInit(t, proj); err != nil {
		t.Fatal(err)
	}
	trees := filepath.Join(srv.cfg.DataDir, "worktrees", "proj")
	if err := os.MkdirAll(trees, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"has-tree", "bare-entry"} {
		runGitWeb(t, proj, "worktree", "add", "-b", "grokwork/"+id, filepath.Join(trees, id))
	}
	seedSessions(t, srv, map[string]sessionstore.Entry{
		"has-tree": {Project: "proj", Cwd: filepath.Join(trees, "has-tree"), MainCwd: proj, WorktreeBranch: "grokwork/has-tree"},
		// A damaged record: the worktree is found by its id.
		"bare-entry": {Issues: []sessionstore.TrackedIssue{{Number: 514}}},
		"in-main":    {Project: "proj", Cwd: proj, MainCwd: proj},
		"gone":       {Project: "proj", Cwd: filepath.Join(trees, "gone"), MainCwd: proj, WorktreeBranch: "grokwork/gone"},
		"nowhere":    {Issues: []sessionstore.TrackedIssue{{Number: 1}}},
	})
	dirs := diffDirs(srv)
	c := webAPIOpen(srv)
	for id, want := range map[string]string{"has-tree": filepath.Join(trees, "has-tree"), "bare-entry": filepath.Join(trees, "bare-entry"), "in-main": proj} {
		*dirs = nil
		index := c.get(t, "/sessions/"+id+"/diff").want(t, 200)
		if files := jsonStrings(index.rows("files"), "path"); !slices.Equal(files, []string{"wt.go"}) {
			t.Errorf("%s: files=%v", id, files)
		}
		if file := c.get(t, "/sessions/"+id+"/diff?path=wt.go").want(t, 200); !strings.Contains(file.raw, `"+b"`) && !strings.Contains(file.raw, `+b`) {
			t.Errorf("%s: file=%s", id, file.raw)
		}
		for _, dir := range *dirs {
			if dir != want {
				t.Errorf("%s: diff in %s, want %s", id, dir, want)
			}
		}
		if len(*dirs) == 0 {
			t.Errorf("%s: no diff ran", id)
		}
	}
	// Never the main checkout, or the folder the bot runs in, in its place.
	for _, id := range []string{"gone", "nowhere"} {
		*dirs = nil
		c.get(t, "/sessions/"+id+"/diff").refused(t, 400, "worktree no longer on disk")
		c.get(t, "/sessions/"+id+"/diff?path=wt.go").refused(t, 400, "worktree no longer on disk")
		if len(*dirs) != 0 {
			t.Errorf("%s: diff ran in %v", id, *dirs)
		}
	}
	for _, path := range []string{"../../etc/passwd", "/etc/passwd"} {
		c.get(t, "/sessions/has-tree/diff?path="+path).refused(t, 400, "invalid path")
	}
}

// In a folder of checkouts the diff belongs to the one that has the PR's
// branch, and to none when no checkout has it.
func TestWebAPISessionDiffInAFolderOfRepos(t *testing.T) {
	srv := workflowServer(t)
	proj, _ := srv.cfg.ProjectPath("proj")
	if err := os.RemoveAll(filepath.Join(proj, ".git")); err != nil {
		t.Fatal(err)
	}
	landing, other := filepath.Join(proj, "landing"), filepath.Join(proj, "other")
	for dir, branch := range map[string]string{landing: "blog", other: "unrelated"} {
		if err := execGitInit(t, dir); err != nil {
			t.Fatal(err)
		}
		runGitWeb(t, dir, "checkout", "-b", branch)
	}
	seedSessions(t, srv, map[string]sessionstore.Entry{"multi": {
		Project: "proj", Cwd: proj, MainCwd: proj,
		PRs: []sessionstore.TrackedPR{{URL: "https://github.com/acme/landing/pull/75", Number: 75, State: "OPEN", Owner: "acme", Repo: "landing", HeadRef: "blog"}},
	}})
	dirs := diffDirs(srv)
	c := webAPIOpen(srv)
	c.get(t, "/sessions/multi/diff").want(t, 200)
	c.get(t, "/sessions/multi/diff?path=wt.go").want(t, 200)
	if len(*dirs) == 0 || slices.ContainsFunc(*dirs, func(d string) bool { return d != landing }) {
		t.Fatalf("diff ran in %v", *dirs)
	}
	runGitWeb(t, landing, "checkout", "-b", "elsewhere")
	*dirs = nil
	c.get(t, "/sessions/multi/diff").refused(t, 400, "worktree no longer on disk")
	if len(*dirs) != 0 {
		t.Fatalf("diff ran in %v", *dirs)
	}
}

// A backport is compared with the branch its PR goes to.
func TestWebAPISessionDiffBase(t *testing.T) {
	srv := workflowServer(t)
	proj, _ := srv.cfg.ProjectPath("proj")
	runGitWeb(t, proj, "init")
	runGitWeb(t, proj, "commit", "--allow-empty", "-m", "one")
	runGitWeb(t, proj, "update-ref", "refs/remotes/origin/main", "HEAD")
	runGitWeb(t, proj, "commit", "--allow-empty", "-m", "two")
	runGitWeb(t, proj, "update-ref", "refs/remotes/origin/prod", "HEAD")
	wt := filepath.Join(srv.cfg.DataDir, "worktrees", "proj", "backport")
	runGitWeb(t, proj, "worktree", "add", "-b", "grokwork/backport", wt)
	if err := os.WriteFile(filepath.Join(wt, "imagine.go"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitWeb(t, wt, "add", ".")
	runGitWeb(t, wt, "commit", "-m", "three")
	seedSessions(t, srv, map[string]sessionstore.Entry{"backport": {
		Project: "proj", Cwd: wt, MainCwd: proj, WorktreeBranch: "grokwork/backport",
		PRs: []sessionstore.TrackedPR{{URL: "https://github.com/acme/app/pull/529", Number: 529, State: "OPEN", Owner: "acme", Repo: "app"}},
	}})
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "gh" {
			return []byte(`{"baseRefName":"prod"}`), nil
		}
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = dir
		return cmd.Output()
	}
	got := webAPIOpen(srv).get(t, "/sessions/backport/diff").want(t, 200)
	if got.str("base") != "origin/prod" || !slices.Equal(jsonStrings(got.rows("files"), "path"), []string{"imagine.go"}) {
		t.Fatalf("diff=%s", got.raw)
	}
}

func TestWebAPIPRDiffReadsThePatchOnce(t *testing.T) {
	srv := workflowServer(t)
	inner := srv.ghRunner
	diffs := 0
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "gh" && args[0] == "pr" && args[1] == "diff" {
			diffs++
		}
		return inner(ctx, dir, name, args...)
	}
	c := webAPIOpen(srv)
	const pr = "/prs/acme/app/9/diff?project=proj"
	if got := c.get(t, pr).want(t, 200); !slices.Equal(jsonStrings(got.rows("files"), "path"), []string{"foo.go"}) {
		t.Fatalf("index=%s", got.raw)
	}
	if got := c.get(t, pr+"&path=foo.go").want(t, 200); !strings.Contains(got.raw, "-old") || !strings.Contains(got.raw, "+new") {
		t.Fatalf("file=%s", got.raw)
	}
	if diffs != 1 {
		t.Fatalf("gh pr diff ran %d times", diffs)
	}
	c.get(t, pr+"&path=../secret").refused(t, 400, "invalid path")
	c.get(t, "/prs/acme/app/0?project=proj").want(t, 400)
	c.get(t, "/prs/acme/other/9?project=proj").refused(t, 400, "catalog")
}

func TestWebAPIGitHubImages(t *testing.T) {
	const asset = "https://github.com/user-attachments/assets/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	for _, tc := range []struct {
		name, project, url, ctype string
		body                      []byte
		code, fetches             int
	}{
		{"an image, once for two reads", "proj", asset, "image/png", githubImagePNG, 200, 1},
		{"an image with a vague type", "proj", asset, "application/octet-stream", githubImagePNG, 200, 1},
		{"a page", "proj", asset, "text/html", []byte("<html>nope</html>"), 415, 2},
		{"a file of a repo", "proj", "https://github.com/acme/app/raw/main/secret.png", "image/png", githubImagePNG, 400, 0},
		{"an unknown project", "nope", asset, "image/png", githubImagePNG, 404, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := workflowServer(t)
			fetches := 0
			srv.githubImageGet = func(_ context.Context, raw string) (string, []byte, error) {
				fetches++
				if raw != tc.url {
					t.Errorf("fetched %s", raw)
				}
				return tc.ctype, tc.body, nil
			}
			path := "/projects/" + tc.project + "/github-images?u=" + url.QueryEscape(tc.url)
			for range 2 {
				w := webAPIReq(t, srv, "GET", path, "", "", "")
				if w.Code != tc.code {
					t.Fatalf("status=%d body=%s", w.Code, w.Body)
				}
				if tc.code == 200 && (w.Header().Get("Content-Type") != "image/png" || w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Body.String() != string(tc.body)) {
					t.Fatalf("headers=%v", w.Header())
				}
			}
			if fetches != tc.fetches {
				t.Fatalf("fetched %d times, want %d", fetches, tc.fetches)
			}
		})
	}
}
