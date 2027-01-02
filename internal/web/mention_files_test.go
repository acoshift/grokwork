package web

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestFindMentionFiles(t *testing.T) {
	folders := []mentionFolder{
		{name: "app", paths: []string{"cart.go", "cart/api.go", "deep/er/cart_test.go", "main.go", "odd`name.go", "src/shopcart.go"}, recent: []string{"main.go", "gone.go", "cart/api.go", "main.go"}},
		{name: "web", paths: []string{"Cart.svelte"}},
		{files: true, paths: []string{"notes/cart.md"}},
	}
	for q, want := range map[string]string{
		"cart":     "`app/cart.go` `web/Cart.svelte` `notes/cart.md` (project files) `app/deep/er/cart_test.go` `app/src/shopcart.go` `app/cart/api.go`",
		"cart/a":   "`app/cart/api.go`",
		"web/cart": "`web/Cart.svelte`",
		"":         "`app/main.go` `notes/cart.md` (project files) `app/cart/api.go`",
		"odd":      "",
		"nothing":  "",
	} {
		var got []string
		for _, r := range findMentionFiles(folders, q) {
			got = append(got, r.Insert)
		}
		if g := strings.Join(got, " "); g != want {
			t.Errorf("%q:\n got %s\nwant %s", q, g, want)
		}
	}
}

func TestMentionFiles(t *testing.T) {
	f, _ := codeSearchFixture(t)
	root := f.cfg.Projects["proj"].Path
	app := filepath.Join(root, "app")
	wt := filepath.Join(t.TempDir(), "wt")
	gitRun(t, app, "worktree", "add", "-b", "grokwork/w_1", wt)
	commitFiles(t, wt, map[string]string{"fresh/feed.go": "package fresh\n"})
	entry := sessionstore.Entry{Project: "proj", OwnerID: "someone", MainCwd: app, Cwd: wt, WorktreeBranch: "grokwork/w_1"}
	for id, kind := range map[string]string{"w_1": "", "w_private": sessionstore.SessionKindProjectAgent} {
		e := entry
		e.SessionKind = kind
		if err := f.srv.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	c := webAPIAs(t, f.srv, "member-1", config.WebRoleMember)
	find := func(query string) string {
		var got []string
		for _, r := range c.get(t, "/projects/proj/mention-files?"+query).want(t, 200).rows("rows") {
			got = append(got, r["insert"].(string))
		}
		return strings.Join(got, " ")
	}
	for query, want := range map[string]string{
		// Not private/x.go, whose repository the project does not list.
		"q=fee":                    "`app/fee.go` `web/src/fee.ts`",
		"q=x.go":                   "",
		"q=feed":                   "",
		"q=feed&session=w_1":       "`app/fresh/feed.go`",
		"q=feed&session=w_private": "", // another person's chat
		"q=feed&session=w_none":    "",
	} {
		if got := find(query); got != want {
			t.Errorf("%s: got %s, want %s", query, got, want)
		}
	}
	if got := find("session=w_1"); !strings.Contains(got, "`app/fresh/feed.go`") || !strings.Contains(got, "`web/src/fee.ts`") {
		t.Errorf("newest files: %s", got)
	}
}
