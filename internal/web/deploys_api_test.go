package web

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
)

const deploysAPI = "/projects/proj/deploys"

type apiDeployCell struct {
	Env        string
	Deployable bool
	Steps      int
}

type apiDeployList struct {
	NotConfigured bool
	PipelineError string
	Environments  []string
	Gated         map[string]bool
	CanDeploy     map[string]bool
	CanGenerate   bool
	Rows          []struct {
		Service, Dir string
		Cells        []apiDeployCell
	}
}

func TestDeploysAPIListReadsTheManifest(t *testing.T) {
	var got apiDeployList
	signInOpen(t, deploysServer(t, testDeployManifest)).get(deploysAPI).
		want(http.StatusOK, "docker manifest inspect").json(&got)
	if strings.Join(got.Environments, " ") != "dev stag prod" {
		t.Fatalf("environments = %v", got.Environments)
	}
	want := map[string][]apiDeployCell{
		// api/prod has a pipeline of its own; web does not deploy to stag.
		"api services/api": {{"dev", true, 2}, {"stag", true, 2}, {"prod", true, 3}},
		"web apps/web":     {{"dev", true, 1}, {"stag", false, 0}, {"prod", true, 2}},
	}
	if len(got.Rows) != len(want) {
		t.Fatalf("rows = %+v", got.Rows)
	}
	for _, row := range got.Rows {
		cells := want[row.Service+" "+row.Dir]
		if len(row.Cells) != len(cells) {
			t.Fatalf("row = %+v", row)
		}
		for i := range cells {
			if row.Cells[i] != cells[i] {
				t.Fatalf("%s cell = %+v, want %+v", row.Service, row.Cells[i], cells[i])
			}
		}
	}
}

// "No pipeline yet" is normal; a broken one, or a folder that is no checkout, is
// not, and must say so.
func TestDeploysAPIListWithoutAPipeline(t *testing.T) {
	plain, _, _ := testServer(t)
	for _, tc := range []struct {
		name          string
		srv           *Server
		notConfigured bool
		reason        string
	}{
		{"no manifest", deploysServer(t, ""), true, ""},
		{"typo", deploysServer(t, "version: 1\nenvironments: [dev]\nservices:\n  api: {dir: ., stpes: []}\n"), false, "stpes"},
		{"not a git folder", plain, false, "not a git repository"},
	} {
		var got apiDeployList
		signInOpen(t, tc.srv).get(deploysAPI).want(http.StatusOK).json(&got)
		if got.NotConfigured != tc.notConfigured || !strings.Contains(got.PipelineError, tc.reason) || (tc.reason == "") != (got.PipelineError == "") {
			t.Fatalf("%s = %+v", tc.name, got)
		}
	}
}

func TestDeploysAPIRunBelongsToItsProject(t *testing.T) {
	srv := twoProjectAuthServer(t)
	run, err := srv.Deploys().SeedRunForTest(deploy.Run{
		Project: "secret", Service: "vault", Env: "prod", Status: deploy.StatusRunning,
		Steps: []deploy.StepRecord{{Name: "build", Status: deploy.StatusRunning}},
	}, map[int]string{0: "SECRET-OUTPUT\n"})
	if err != nil {
		t.Fatal(err)
	}
	srv.cfg.WebAuth.Features.Deploy = true
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	// A run id is not a pass: neither its own project nor another one opens it.
	for _, project := range []string{"secret", "public", "nope"} {
		base := "/projects/" + project + "/deploys/" + run.ID
		c.get(base).want(http.StatusNotFound)
		c.get(base + "/log").want(http.StatusNotFound).wantNot("SECRET-OUTPUT")
		c.post(base+"/cancel", nil).want(http.StatusNotFound)
		c.post(base+"/redeploy", nil).want(http.StatusNotFound)
	}
	for _, project := range []string{"secret", "nope"} {
		c.get("/projects/" + project + "/deploys").want(http.StatusNotFound)
		c.post("/projects/"+project+"/deploys", map[string]any{"service": "api", "env": "dev", "ref": "main"}).want(http.StatusNotFound)
	}
	if got, _, _ := srv.Deploys().Store().Get(run.ID); got.Status != deploy.StatusRunning {
		t.Fatalf("status = %q", got.Status)
	}
}

func TestDeploysAPILogFollowsTheCurrentStep(t *testing.T) {
	srv := deploysServer(t, testDeployManifest)
	run, err := srv.Deploys().SeedRunForTest(deploy.Run{
		Project: "proj", Service: "api", Env: "prod", Status: deploy.StatusRunning, CurrentStep: 1,
		Steps: []deploy.StepRecord{
			{Name: "build", Status: deploy.StatusSucceeded}, {Name: "rollout", Status: deploy.StatusRunning},
		},
	}, map[int]string{0: "FIRST-STEP\n", 1: "SECOND-STEP\n"})
	if err != nil {
		t.Fatal(err)
	}
	c := signInOpen(t, srv)
	c.get(deploysAPI+"/"+run.ID+"/log").want(http.StatusOK, "SECOND-STEP").wantNot("FIRST-STEP")
	c.get(deploysAPI+"/"+run.ID+"/log?step=0").want(http.StatusOK, "FIRST-STEP").wantNot("SECOND-STEP")
}

func TestDeploysAPIWritesNeedTheFeatureAndRole(t *testing.T) {
	srv, cfg := deployFeatureServer(t)
	run := seedRun(t, srv, deploy.StatusRunning, "")
	writes := map[string]map[string]any{
		deploysAPI:                              {"service": "api", "env": "dev", "ref": "main"},
		deploysAPI + "/" + run.ID + "/cancel":   nil,
		deploysAPI + "/" + run.ID + "/redeploy": nil,
	}
	viewer := signIn(t, srv, "viewer-1", config.WebRoleViewer)
	for path, args := range writes {
		viewer.post(path, args).want(http.StatusForbidden)
	}
	cfg.WebAuth.Features.Deploy = false
	member := signIn(t, srv, "member-1", config.WebRoleMember)
	for path, args := range writes {
		member.post(path, args).want(http.StatusNotFound)
	}
	lastAuditRow(t, srv, audit.ActionAccessDeny, false)

	// With web auth off there is nobody to hold a capability.
	open := deploysServer(t, testDeployManifest)
	signInOpen(t, open).post(deploysAPI, map[string]any{"service": "api", "env": "dev", "ref": "main"}).want(http.StatusNotFound)
	for _, s := range []*Server{srv, open} {
		if runs, _ := s.Deploys().Store().List(); len(runs) > 1 {
			t.Fatalf("a refused trigger left %d runs", len(runs))
		}
	}
}

// A gated environment ships the commit the person was shown, so the trigger has
// to name it.
func TestDeploysAPIGatedEnvironment(t *testing.T) {
	srv, cfg := deployFeatureServer(t)
	setCapability(t, cfg, "proj", "member-1", "investigator")
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	var got apiDeployList
	c.get(deploysAPI).want(http.StatusOK).json(&got)
	if !got.Gated["prod"] || got.Gated["dev"] || got.CanDeploy["prod"] {
		t.Fatalf("gated=%v canDeploy=%v", got.Gated, got.CanDeploy)
	}
	args := map[string]any{"service": "api", "env": "prod", "ref": "main", "owner": "acme", "repo": "app"}
	c.post(deploysAPI, args).want(http.StatusBadRequest, "expectSha")
	if ev := lastAuditRow(t, srv, "deploy.trigger", false); ev.Detail["env"] != "prod" {
		t.Fatalf("audit = %+v", ev)
	}
	// Naming the commit does not replace the capability.
	args["expectSha"] = "abcdef1234567890"
	if r := c.post(deploysAPI, args); r.Code == http.StatusOK {
		t.Fatalf("deployed without the capability: %s", r.Body)
	}
	lastAuditRow(t, srv, "deploy.trigger", false)
	if runs, _ := srv.Deploys().Store().List(); len(runs) != 0 {
		t.Fatalf("runs = %+v", runs)
	}
}

// Several services go out at one commit, each as its own run and audit row.
func TestDeploysAPISeveralServices(t *testing.T) {
	srv, cfg := deployFeatureServer(t)
	cfg.MaxConcurrentDeploys = new(1)
	// The engine reads the pipeline from git itself, so it needs a real commit. The
	// steps here do run.
	proj, _ := cfg.ProjectPath("proj")
	file := filepath.Join(proj, deploy.DefaultManifestPath)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(`version: 1
environments: [dev, prod]
services:
  api: { steps: [{ name: go, run: "true" }] }
  web: { steps: [{ name: go, run: "true" }] }
`), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitWeb(t, proj, "checkout", "-q", "-B", "main")
	runGitWeb(t, proj, "add", "-A")
	runGitWeb(t, proj, "commit", "-q", "-m", "pipeline")
	t.Cleanup(func() { srv.Deploys().Stop(context.Background()) })
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	args := func(services ...string) map[string]any {
		return map[string]any{"services": services, "env": "dev", "ref": "main", "owner": "acme", "repo": "app"}
	}
	both := args("api")
	both["service"] = "web"
	c.post(deploysAPI, both).want(http.StatusBadRequest, "not both")
	gated := args("api", "web")
	gated["env"] = "prod"
	c.post(deploysAPI, gated).want(http.StatusBadRequest, "expectSha")
	c.post(deploysAPI, args("api", "nope")).want(http.StatusBadRequest, "nope")
	if ev := lastAuditRow(t, srv, "deploy.trigger", false); ev.Detail["service"] != "api, nope" {
		t.Fatalf("audit = %+v", ev)
	}
	if runs, _ := srv.Deploys().Store().List(); len(runs) != 0 {
		t.Fatalf("%d runs after refusals", len(runs))
	}

	var got struct {
		SHA  string
		Runs []struct{ ID, Service, SHA string }
	}
	c.post(deploysAPI, args("api", "web")).want(http.StatusOK).json(&got)
	if len(got.Runs) != 2 || got.Runs[0].Service != "api" || got.Runs[1].Service != "web" || got.SHA == "" ||
		got.Runs[0].SHA != got.SHA || got.Runs[1].SHA != got.SHA {
		t.Fatalf("got %+v", got)
	}
	if ev := lastAuditRow(t, srv, "deploy.trigger", true); ev.Detail["service"] != "web" || ev.Detail["runId"] != got.Runs[1].ID {
		t.Fatalf("audit = %+v", ev)
	}
}

// Writing the pipeline is agent work, so it is open before deploys are on.
func TestDeploysAPIGenerate(t *testing.T) {
	srv, cfg := generateServer(t, "")
	if cfg.FeatureDeploy() {
		t.Fatal("the fixture has deploys on")
	}
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	args := map[string]any{"requirements": "prod must promote the stag image", "owner": "acme", "repo": "app"}
	generate := func() webReply { return c.post(deploysAPI+"/generate", args) }
	canGenerate := func() bool {
		var got apiDeployList
		c.get(deploysAPI).want(http.StatusOK).json(&got)
		return got.CanGenerate
	}

	c.post("/projects/nope/deploys/generate", args).want(http.StatusNotFound)
	signIn(t, srv, "viewer-1", config.WebRoleViewer).post(deploysAPI+"/generate", args).want(http.StatusForbidden)
	setCapability(t, cfg, "proj", "member-1", "investigator")
	if canGenerate() {
		t.Fatal("offered to an investigator")
	}
	generate().want(http.StatusBadRequest, "permission")
	lastAuditRow(t, srv, audit.ActionSessionStart, false)
	if n := srv.sessions.Count(); n != 0 {
		t.Fatalf("%d sessions after refusals", n)
	}

	setCapability(t, cfg, "proj", "member-1", "builder")
	if !canGenerate() {
		t.Fatal("not offered to a builder")
	}
	started(generate())
	if ev := lastAuditRow(t, srv, audit.ActionSessionStart, true); ev.Detail["kind"] != "deploy.manifest" {
		t.Fatalf("audit = %+v", ev)
	}

	cfg.WebAuth.Features.StartSessions = false
	generate().want(http.StatusNotFound)
}

func boardRun(project, service, sha string, status deploy.Status, day string) deploy.Run {
	return deploy.Run{
		Project: project, Service: service, Env: "prod", SHA: sha, ShortSHA: sha, Status: status,
		QueuedAt: day + "T00:00:00Z", EndedAt: day + "T00:05:00Z", ActorName: "Dana Ops",
	}
}

type apiDeployBoard struct {
	Live, Attention int
	Truncated       bool
	Lanes           []struct {
		Service, SHA, RunID, LatestRunID, LatestStatus string
		HasCurrent, CurrentUnknown                     bool
	}
}

func TestDeploysAPIBoardShowsWhatIsLive(t *testing.T) {
	srv, _, _ := testServer(t)
	old := boardRun("proj", "api", "aaa1111", deploy.StatusSucceeded, "2026-07-01")
	old.SupersededBy = "later"
	old = seedDeployRun(t, srv, old)
	live := seedDeployRun(t, srv, boardRun("proj", "api", "bbb2222", deploy.StatusSucceeded, "2026-07-02"))
	failed := seedDeployRun(t, srv, boardRun("proj", "api", "ccc3333", deploy.StatusFailed, "2026-07-03"))
	seedDeployRun(t, srv, boardRun("proj", "web", "ddd4444", deploy.StatusFailed, "2026-07-02"))
	// A project that is no longer in the config stays gone.
	seedDeployRun(t, srv, boardRun("deleted-project", "ghost", "eee5555", deploy.StatusSucceeded, "2026-07-02"))

	var got apiDeployBoard
	signInOpen(t, srv).get("/deploys").want(http.StatusOK, "Dana Ops").
		wantNot(old.ID, "aaa1111", "ccc3333", "ghost", "eee5555").json(&got)
	if len(got.Lanes) != 2 || got.Live != 1 || got.Attention != 2 || got.Truncated {
		t.Fatalf("board = %+v", got)
	}
	for _, lane := range got.Lanes {
		switch lane.Service {
		case "api": // still on the older commit, with the failed try on top
			if lane.SHA != "bbb2222" || lane.RunID != live.ID || lane.LatestRunID != failed.ID || lane.LatestStatus != "failed" {
				t.Fatalf("api = %+v", lane)
			}
		case "web":
			if lane.HasCurrent || lane.CurrentUnknown || lane.LatestStatus != "failed" {
				t.Fatalf("web = %+v", lane)
			}
		}
	}
}

func TestDeploysAPIBoardHidesOtherProjects(t *testing.T) {
	srv := twoProjectAuthServer(t)
	seedDeployRun(t, srv, boardRun("public", "api", "pub1234", deploy.StatusSucceeded, "2026-07-01"))
	seedDeployRun(t, srv, boardRun("secret", "vault", "sec9876", deploy.StatusSucceeded, "2026-07-01"))
	signIn(t, srv, "member-1", config.WebRoleMember).get("/deploys").
		want(http.StatusOK, "pub1234", `"live":1`, `"projects":1`).wantNot("sec9876", "vault", "secret")
	signIn(t, srv, "admin-1", config.WebRoleAdmin).get("/deploys").want(http.StatusOK, "pub1234", "sec9876")
}
