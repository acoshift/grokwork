package web

import (
	"net/http"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
)

// The host's gh login reaches more repositories than any one project. A project
// that lists none and has none in its folder must not open them all.
func TestProjectWithoutRepositoriesOpensNone(t *testing.T) {
	srv := twoProjectAuthServer(t)
	mu, calls := stubGH(srv)
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	q := "?project=public&owner=acme&repo=private"
	for _, path := range []string{
		"/prs/acme/private/7?project=public",
		"/prs/acme/private/7/diff?project=public",
		"/projects/public/issues" + q,
		"/projects/public/issues/7" + q,
		"/projects/public/actions" + q,
		"/projects/public/actions/runs/7" + q,
	} {
		if got := c.do(t, http.MethodGet, path, nil); got.code < 400 {
			t.Errorf("%s = %d %s", path, got.code, got.raw)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*calls) != 0 {
		t.Fatalf("gh ran: %v", *calls)
	}
}

// setProjectRepos lists what a project may open. One that lists nothing refuses
// every repository.
func setProjectRepos(cfg *config.Config, project string, repos ...config.GitHubRepoRef) {
	pc := cfg.Projects[project]
	pc.GitHub = &config.ProjectGitHubConfig{Repos: repos}
	cfg.Projects[project] = pc
}
