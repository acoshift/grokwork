package web

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
)

// Every config write is for admins, whatever it changes.
func TestConfigAPIWritesNeedAdmin(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	member := signIn(t, srv, "member-1", config.WebRoleMember)
	before := srv.fpConfig()
	for action, args := range map[string]map[string]any{
		"project-disabled":               {"project": "proj", "disabled": true},
		"models":                         {"disabled": []string{"claude-opus-5-high"}},
		"project-team-set":               {"project": "proj", "key": "eng", "capabilities": "builder"},
		"project-deploy-var":             {"project": "proj", "env": "prod", "key": "A", "value": "b"},
		"worktrees":                      {"worktreeIdleTTLDays": 3},
		"project-secret":                 {"project": "proj", "key": "A", "value": "long-enough"},
		"project-secrets-host":           {"project": "proj"},
		"project-errors-watch-workflow":  {"project": "proj", "repo": "acme/app", "workflow": "deploy.yml", "env": "prod"},
		"project-errors-watch-workflows": {"project": "proj"},
		"api-tokens":                     {"label": "x"},
	} {
		member.post("/config/"+action, args).want(403).wantNot("gw_")
	}
	if srv.fpConfig() != before || !cfg.ModelAllowed("claude-opus-5-high") || cfg.ProjectDisabled("proj") {
		t.Fatal("a refused write changed the config")
	}
	if ev := lastAuditRow(t, srv, audit.ActionAccessDeny, false); ev.Actor != "member-1" {
		t.Fatalf("audit=%+v", ev)
	}
}

// With web auth off everyone on the network may write, and the row says so.
func TestConfigAPIWriteWithAuthOff(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := signInOpen(t, srv)
	c.post("/config/worktrees", map[string]any{"worktreeIdleTTLDays": 14, "terminalSessionTTLDays": 0}).want(200)
	if cfg.WorktreeIdleTTLDaysValue() != 14 {
		t.Fatalf("ttl=%d", cfg.WorktreeIdleTTLDaysValue())
	}
	ev := lastAuditRow(t, srv, audit.ActionConfigSettings, true)
	if ev.Actor != audit.ActorAnonymous || ev.Detail["section"] != "worktree" {
		t.Fatalf("audit=%+v", ev)
	}

	// But nobody can be named on a token, so none is made.
	c.post("/config/api-tokens", map[string]any{"label": "x"}).want(404).wantNot("gw_")
}

func TestConfigAPITokenSecretIsShownOnce(t *testing.T) {
	srv, _, _ := authOnServer(t)
	admin := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	var out struct{ Secret, ActorID string }
	admin.post("/config/api-tokens", map[string]any{"label": "cloud-vm", "projects": []string{"proj"}}).want(200, "token:").json(&out)
	if !strings.HasPrefix(out.Secret, "gw_") {
		t.Fatal("no secret in the reply")
	}
	admin.get("/config/api-tokens").want(200, "cloud-vm").wantNot(out.Secret)
	if ev := lastAuditRow(t, srv, audit.ActionAPITokenMint, true); ev.Actor != "admin-1" {
		t.Fatalf("audit=%+v", ev)
	}
	assertAuditDetailOmits(t, srv, out.Secret)
}

func TestConfigAPIProjectDisabled(t *testing.T) {
	srv, cfg, _ := testServer(t)
	cfg.Projects["other"] = config.ProjectConfig{Path: t.TempDir()}
	c := signInOpen(t, srv)
	for _, off := range []bool{true, false} {
		c.post("/config/project-disabled", map[string]any{"project": "proj", "disabled": off}).want(200)
		if cfg.ProjectDisabled("proj") != off || cfg.ProjectDisabled("other") {
			t.Fatalf("disabled=%v: proj=%v other=%v", off, cfg.ProjectDisabled("proj"), cfg.ProjectDisabled("other"))
		}
	}
}

func TestConfigAPIDisabledModels(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := signInOpen(t, srv)
	const off, sibling = "claude-opus-5-high", "claude-haiku-4-5-high"
	c.post("/config/models", map[string]any{"disabled": []string{off}}).want(200)
	if cfg.ModelAllowed(off) || !cfg.ModelAllowed(sibling) {
		t.Fatalf("allowed: %s=%v %s=%v", off, cfg.ModelAllowed(off), sibling, cfg.ModelAllowed(sibling))
	}
	c.post("/config/models", nil).want(200)
	if cfg.ModelAllowed(off) {
		t.Fatal("a call with no list enabled a model")
	}
	c.post("/config/models", map[string]any{"disabled": []string{}}).want(200)
	if !cfg.ModelAllowed(off) {
		t.Fatal("the model was not enabled again")
	}
}

func TestConfigAPIFigmaLabelKeepsTheKey(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := signInOpen(t, srv)
	const secret = "figd_do_not_render"
	c.post("/config/project-figma", map[string]any{"project": "proj", "enabled": true, "accountLabel": "Acme org", "apiKey": secret}).want(200).wantNot(secret)
	c.post("/config/project-figma", map[string]any{"project": "proj", "enabled": true, "accountLabel": "alice", "apiKey": ""}).want(200).wantNot(secret)
	if cfg.ProjectFigmaAPIKey("proj") != secret || cfg.ProjectFigmaAccountLabel("proj") != "alice" {
		t.Fatalf("label=%q key kept=%v", cfg.ProjectFigmaAccountLabel("proj"), cfg.ProjectFigmaAPIKey("proj") == secret)
	}
	assertAuditDetailOmits(t, srv, secret)
}

func TestConfigAPIDeployPath(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := signInOpen(t, srv)
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, "sdk", "bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(dir, "gcloud")
	if err := os.WriteFile(program, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	before := srv.fpConfig()
	c.post("/config/deploys", map[string]any{"path": []string{dir + "/", "~/sdk/bin", " "}}).want(200)
	if got := cfg.DeployPathValue(); !slices.Equal(got, []string{dir}) || srv.fpConfig() == before {
		t.Fatalf("path = %q", got)
	}
	c.get("/config").want(200, dir)
	for bad, why := range map[string]string{
		program: "is a file", home + "/nope": "no folder", "sdk/bin": "full path", dir + ":/bin": "full path",
	} {
		c.post("/config/deploys", map[string]any{"path": []string{bad}}).want(400, why)
	}
	c.post("/config/deploys", nil).want(400)
	if got := cfg.DeployPathValue(); !slices.Equal(got, []string{dir}) {
		t.Fatalf("a refused write left %q", got)
	}
	// It has to survive a restart.
	raw, err := os.ReadFile(cfg.ConfigPath)
	if err != nil || !strings.Contains(string(raw), `"deployPath"`) {
		t.Fatalf("not in config.json: %v", err)
	}
	c.post("/config/deploys", map[string]any{"path": []string{}}).want(200)
	if got := cfg.DeployPathValue(); len(got) != 0 {
		t.Fatalf("not cleared: %q", got)
	}
}

// The value of a deploy variable goes in and never comes out, secret or not.
func TestConfigAPIDeployVariables(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := signInOpen(t, srv)
	c.post("/config/project-deploy-var", map[string]any{"project": "proj", "env": "prod", "key": "DB_URL", "value": deploySecretValue, "secret": true}).want(200).wantNot("hunter2")
	c.post("/config/project-deploy-var", map[string]any{"project": "proj", "env": "prod", "key": "K8S_NAMESPACE", "value": "shop-prod"}).want(200)
	env, _ := cfg.ProjectDeployEnv("proj", "prod")
	if env.Env["DB_URL"] != deploySecretValue || !env.IsSecretKey("DB_URL") || env.IsSecretKey("K8S_NAMESPACE") {
		t.Fatalf("stored keys=%v", env.SecretKeys)
	}
	c.get("/config?project=proj").want(200, "DB_URL", "K8S_NAMESPACE").wantNot("hunter2", "shop-prod")
	for _, path := range []string{"/config", "/projects/proj/deploys", "/projects", "/projects/proj"} {
		c.get(path).want(200).wantNot("hunter2", "shop-prod")
	}
	assertAuditAction(t, srv, "config.set_project_deploy_env_var", true)
	assertAuditDetailContains(t, srv, "DB_URL")
	assertAuditDetailOmits(t, srv, "hunter2")

	// A new value alone keeps the variable secret.
	c.post("/config/project-deploy-var", map[string]any{"project": "proj", "env": "prod", "key": "DB_URL", "value": "rotated"}).want(200)
	if env, _ := cfg.ProjectDeployEnv("proj", "prod"); !env.IsSecretKey("DB_URL") || env.Env["DB_URL"] != "rotated" {
		t.Fatal("a new value changed the secret mark")
	}
	c.post("/config/project-deploy-var-remove", map[string]any{"project": "proj", "env": "prod", "key": "DB_URL"}).want(200)
	if env, _ := cfg.ProjectDeployEnv("proj", "prod"); env.Env["DB_URL"] != "" {
		t.Fatal("variable survived removal")
	}
	assertAuditAction(t, srv, "config.remove_project_deploy_env_var", true)
}

// A secret goes in and never comes out, and a refused one is not in the audit log either,
// also when somebody mixes the two fields up.
func TestConfigAPISecrets(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := signInOpen(t, srv)
	const value = "db-hunter2-secret"
	c.post("/config/project-secret", map[string]any{"project": "proj", "key": "TEST_DB_URL", "value": value}).want(200).wantNot("hunter2")
	if got := cfg.ProjectSecrets("proj").Values(); !slices.Equal(got, []string{value}) {
		t.Fatalf("stored %d", len(got))
	}
	c.get("/config?project=proj").want(200, "TEST_DB_URL", "changedAt").wantNot("hunter2")
	for _, path := range []string{"/config", "/projects/proj/deploys", "/projects", "/projects/proj"} {
		c.get(path).want(200).wantNot("hunter2")
	}
	c.post("/config/project-secret", map[string]any{"project": "proj", "key": "db-hunter2-secret", "value": "TEST_DB_URL"}).want(400).wantNot("hunter2")
	c.post("/config/project-secret", map[string]any{"project": "proj", "key": "PATH", "value": value}).want(400).wantNot("hunter2")
	c.post("/config/project-secret", map[string]any{"project": "proj", "key": "github_pat_hunter2", "value": value}).want(400).wantNot("hunter2")
	c.post("/config/project-secret-remove", map[string]any{"project": "proj", "key": "db-hunter2-secret"}).want(400).wantNot("hunter2")
	assertAuditAction(t, srv, audit.ActionConfigSetProjectSecret, true)
	assertAuditAction(t, srv, audit.ActionConfigSetProjectSecret, false)
	assertAuditDetailContains(t, srv, "TEST_DB_URL")
	assertAuditDetailOmits(t, srv, "hunter2")
	c.post("/config/project-secret-remove", map[string]any{"project": "proj", "key": "TEST_DB_URL"}).want(200)
	if names := cfg.ProjectSecrets("proj").Names(); len(names) != 0 {
		t.Fatalf("left: %q", names)
	}
	assertAuditAction(t, srv, audit.ActionConfigRemoveProjectSecret, true)
	c.post("/config/project-secrets-host", map[string]any{"project": "proj"}).want(200, `"names":[]`)
}

func TestConfigAPIDeployEnvironment(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := signInOpen(t, srv)
	c.post("/config/project-deploy-env", map[string]any{"project": "proj", "env": "prod", "requireCapability": "wizard"}).want(400)
	if _, ok := cfg.ProjectDeployEnv("proj", "prod"); ok {
		t.Fatal("environment created despite an invalid capability")
	}
	c.post("/config/project-deploy-env", map[string]any{
		"project": "proj", "env": "prod", "requireCapability": "approve",
		"allowedRefs": []string{"main", "release/*"}, "stepTimeoutMaxMs": 1_200_000,
	}).want(200)
	env, _ := cfg.ProjectDeployEnv("proj", "prod")
	if env.RequireCapability != "approve" || !slices.Equal(env.AllowedRefs, []string{"main", "release/*"}) ||
		env.StepTimeoutMaxMs == nil || *env.StepTimeoutMaxMs != 1_200_000 {
		t.Fatalf("policy=%+v", env)
	}
}

func TestConfigAPIDeploysTokenIsStoredAndNotShown(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := signInOpen(t, srv)
	const action = "/config/project-errors-deploys-generate-token"
	calls, gotProject := 0, ""
	var cliErr error
	srv.deploysCLI = func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls++
		if i := slices.Index(args, "-project"); name == "deploys" && i >= 0 && i+1 < len(args) {
			gotProject = args[i+1]
		}
		return []byte(`{"token":"` + mintedDeploysToken + `","expiresAt":"2026-08-25T15:04:00Z"}`), cliErr
	}

	c.post(action, map[string]any{"name": "nope", "enabled": true, "deploysProject": "acme"}).want(404)
	c.post(action, map[string]any{"name": "proj", "enabled": true, "deploysProject": "  "}).want(400)
	if calls != 0 {
		t.Fatal("minted a token that has no project to go to")
	}
	cliErr = errors.New("forbidden")
	c.post(action, map[string]any{"name": "proj", "enabled": true, "deploysProject": "acme"}).want(400).wantNot(mintedDeploysToken)
	if cfg.ProjectDeploysAPIToken("proj") != "" {
		t.Fatal("stored a token after the CLI failed")
	}
	assertAuditAction(t, srv, audit.ActionConfigGenerateErrorsDeploysToken, false)

	cliErr = nil
	c.post(action, map[string]any{
		"name": "proj", "enabled": true, "deploysProject": "acme", "location": "gke.cluster-rcf2", "deployment": "api",
	}).want(200, "2026-08-25").wantNot(mintedDeploysToken)
	d := cfg.ProjectDeploysErrors("proj")
	if gotProject != "acme" || cfg.ProjectDeploysAPIToken("proj") != mintedDeploysToken ||
		d == nil || !d.Enabled || d.Project != "acme" || d.Location != "gke.cluster-rcf2" || d.Deployment != "api" {
		t.Fatalf("cli project=%q", gotProject)
	}
	c.get("/config?project=proj").want(200).wantNot(mintedDeploysToken)
	assertAuditAction(t, srv, audit.ActionConfigGenerateErrorsDeploysToken, true)
	assertAuditDetailOmits(t, srv, mintedDeploysToken)
}

// A team is both the way in and the capabilities of everyone in it.
func TestConfigAPITeams(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	cfg.Projects["other"] = config.ProjectConfig{Path: t.TempDir(), AllowedUserIDs: []string{"stranger-1"}}
	admin := signIn(t, srv, "admin-1", config.WebRoleAdmin)
	post := func(action string, args map[string]any) webReply {
		t.Helper()
		args["project"] = "proj"
		return admin.post("/config/project-team-"+action, args)
	}
	post("set", map[string]any{"key": "Support", "label": "Support", "capabilities": "investigator"}).want(200)
	if tm, ok := cfg.ProjectTeams("proj")["support"]; !ok || tm.Label != "Support" || tm.Capabilities != "investigator" || len(tm.Members) != 0 {
		t.Fatalf("teams=%+v", cfg.ProjectTeams("proj"))
	}
	post("member-add", map[string]any{"key": "support", "id": "discord:sup-1"}).want(200)
	if caps := cfg.ResolveCapabilities("proj", "sup-1"); !cfg.AccessAllowed("proj", "sup-1") || !caps.FileEscalation || caps.CanShip() {
		t.Fatalf("a member of an investigator team has %+v", caps)
	}

	// Someone on a team only opens the project; someone on nothing does not.
	member := signIn(t, srv, "sup-1", config.WebRoleMember)
	member.get("/projects").want(200, `"proj"`)
	member.get("/projects/proj").want(200)
	stranger := signIn(t, srv, "stranger-1", config.WebRoleMember)
	stranger.get("/projects").want(200, `"other"`).wantNot(`"proj"`)
	stranger.get("/projects/proj").want(404)

	// A new template reaches the people already in the team.
	post("set", map[string]any{"key": "support", "label": "Support & Success", "capabilities": "builder"}).want(200)
	if tm := cfg.ProjectTeams("proj")["support"]; len(tm.Members) != 1 || tm.Label != "Support & Success" || !cfg.ResolveCapabilities("proj", "sup-1").CanShip() {
		t.Fatalf("team=%+v", tm)
	}
	post("set", map[string]any{"key": "support", "capabilities": "buildr"}).want(400)
	if got := cfg.ProjectTeams("proj")["support"].Capabilities; got != "builder" {
		t.Fatalf("a refused write set capabilities=%q", got)
	}
	lastAuditRow(t, srv, audit.ActionConfigSetTeam, false)

	post("member-remove", map[string]any{"key": "support", "id": "sup-1"}).want(200)
	if cfg.AccessAllowed("proj", "sup-1") {
		t.Fatal("removed team member still has access")
	}
	member.get("/projects/proj").want(403)
	post("remove", map[string]any{"key": "support"}).want(200)
	if _, ok := cfg.ProjectTeams("proj")["support"]; ok {
		t.Fatal("team not removed")
	}
	for _, action := range []string{audit.ActionConfigAddTeamMember, audit.ActionConfigRemoveTeamMember, audit.ActionConfigRemoveTeam} {
		if ev := lastAuditRow(t, srv, action, true); ev.Detail["project"] != "proj" || ev.Actor != "admin-1" {
			t.Fatalf("%s audit=%+v", action, ev)
		}
	}
}

// cloneTo is a clone that works.
func cloneTo(_ context.Context, _, dest, _ string) error {
	return os.Mkdir(filepath.Join(dest, ".git"), 0o755)
}

func TestConfigAPIProjectCloneNames(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := signInOpen(t, srv)
	ran := false
	srv.cloneRepo = func(ctx context.Context, remote, dest, branch string) error {
		ran = true
		return cloneTo(ctx, remote, dest, branch)
	}
	clone := func(name, remote string) webReply {
		t.Helper()
		return c.post("/config/project-clone", map[string]any{"name": name, "remote": remote})
	}
	for _, name := range []string{"../x", ".incoming", "app/ui", ".git", "-app", ""} {
		clone(name, "acoshift/grokwork").want(400)
		if ran {
			t.Fatalf("cloned for the name %q", name)
		}
	}
	// A remote that is refused may be a private path, so no row holds it.
	clone("app", "file:///tmp/secret-repo").want(400).wantNot("secret-repo")
	if ev := lastAuditRow(t, srv, audit.ActionConfigAddProject, false); ran || ev.Detail["via"] != "create" || ev.Detail["remote"] != nil {
		t.Fatalf("ran=%v audit=%+v", ran, ev)
	}
	c.post("/config/project-add", map[string]any{"name": "nope", "path": "relative/path"}).want(400)
	if _, ok := cfg.ProjectPath("nope"); ok {
		t.Fatal("added a project with a relative path")
	}

	// Names that differ in case are two projects.
	elsewhere := t.TempDir()
	if err := cfg.AddProject("App", elsewhere, ""); err != nil {
		t.Fatal(err)
	}
	clone("app", "acoshift/grokwork").want(200)
	srv.repoJobs.wg.Wait()
	if _, ok := cfg.ProjectPath("app"); !ok {
		t.Fatal("clone not registered")
	}
	if got, _ := cfg.ProjectPath("App"); got != elsewhere {
		t.Fatalf("the other project moved to %q", got)
	}
}

// An empty project works without a repository, and a removed project's name is free.
func TestConfigAPIProjectCreateEmpty(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := signInOpen(t, srv)
	c.post("/config/project-create", map[string]any{"name": "shop"}).want(200)
	// With web auth off there is nobody to name as a member.
	if pc := cfg.Projects["shop"]; len(pc.AllowedUserIDs) != 0 || len(pc.CapabilityByUser) != 0 {
		t.Fatalf("members=%v caps=%v", pc.AllowedUserIDs, pc.CapabilityByUser)
	}
	first, _ := cfg.ProjectRoot("shop")
	if repos := srv.projectReposJSON(t.Context(), "shop"); repos == nil || len(repos) != 0 {
		t.Fatalf("repos=%v", repos)
	}
	c.post("/config/project-create", map[string]any{"name": "shop"}).want(400, "already exists")
	if err := cfg.RemoveProject("shop"); err != nil {
		t.Fatal(err)
	}
	c.post("/config/project-create", map[string]any{"name": "shop"}).want(200)
	second, _ := cfg.ProjectRoot("shop")
	if filepath.Base(first) != "shop" || filepath.Base(second) != "shop-2" {
		t.Fatalf("first=%q second=%q", first, second)
	}
	// A folder that was already on the host is not ours to change.
	c.post("/config/project-repo-add", map[string]any{"project": "proj", "remote": "a/b"}).want(400, "create a new project")
	c.post("/config/project-repo-add", map[string]any{"project": "none", "remote": "a/b"}).want(404)
}

// A restart in the middle of a clone leaves nothing behind.
func TestSweepIncoming(t *testing.T) {
	root := t.TempDir()
	left := filepath.Join(root, ".incoming", "c-1")
	if err := os.MkdirAll(filepath.Join(left, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	sweepIncoming(root)
	for range 200 {
		if _, err := os.Lstat(left); os.IsNotExist(err) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("still there")
}

// A clone that fails leaves the project with an error, and harms nothing.
func TestConfigAPIProjectCloneFailures(t *testing.T) {
	args := map[string]any{"name": "app", "remote": "acoshift/grokwork"}
	t.Run("swapped for a symlink", func(t *testing.T) {
		srv, cfg, _ := testServer(t)
		keep := t.TempDir()
		marker := filepath.Join(keep, "marker")
		if err := os.WriteFile(marker, []byte("stay"), 0o644); err != nil {
			t.Fatal(err)
		}
		srv.cloneRepo = func(_ context.Context, _, dest, _ string) error {
			if err := os.Remove(dest); err != nil {
				return err
			}
			return os.Symlink(keep, dest)
		}
		signInOpen(t, srv).post("/config/project-clone", args).want(200)
		srv.repoJobs.wg.Wait()
		if b, err := os.ReadFile(marker); err != nil || string(b) != "stay" {
			t.Fatalf("symlink target damaged: %v %q", err, b)
		}
		if repos := srv.projectReposJSON(t.Context(), "app"); len(repos) != 1 || repos[0]["state"] != repoStateFailed {
			t.Fatalf("repos=%v", repos)
		}
		root, _ := cfg.ProjectRoot("app")
		if _, err := os.Lstat(filepath.Join(root, "grokwork")); !os.IsNotExist(err) {
			t.Fatalf("checkout left behind: %v", err)
		}
	})
	t.Run("then tried again", func(t *testing.T) {
		srv, cfg, _ := testServer(t)
		fail := true
		srv.cloneRepo = func(ctx context.Context, remote, dest, branch string) error {
			if fail {
				return errors.New("no access to " + dest)
			}
			return cloneTo(ctx, remote, dest, branch)
		}
		c := signInOpen(t, srv)
		c.post("/config/project-create", args).want(200)
		srv.repoJobs.wg.Wait()
		repos := srv.projectReposJSON(t.Context(), "app")
		if len(repos) != 1 || repos[0]["error"] != "no access to grokwork" {
			t.Fatalf("repos=%v", repos)
		}
		if ev := lastAuditRow(t, srv, audit.ActionConfigAddProjectRepo, false); ev.Detail["name"] != "app" {
			t.Fatalf("audit=%+v", ev)
		}
		fail = false
		again := map[string]any{"project": "app", "remote": "acoshift/grokwork"}
		c.post("/config/project-repo-add", again).want(200)
		srv.repoJobs.wg.Wait()
		root, _ := cfg.ProjectRoot("app")
		if got, _ := cfg.ProjectPath("app"); got != filepath.Join(root, "grokwork") {
			t.Fatalf("path=%q", got)
		}
		c.post("/config/project-repo-add", again).want(400)
		// With a second one, sessions work in the folder that holds both.
		c.post("/config/project-repo-add", map[string]any{"project": "app", "remote": "acoshift/other"}).want(200)
		srv.repoJobs.wg.Wait()
		if got, _ := cfg.ProjectPath("app"); got != root {
			t.Fatalf("path=%q", got)
		}
	})
	t.Run("project removed meanwhile", func(t *testing.T) {
		srv, cfg, _ := testServer(t)
		started, finish := make(chan struct{}), make(chan struct{})
		srv.cloneRepo = func(ctx context.Context, remote, dest, branch string) error {
			close(started)
			<-finish
			return cloneTo(ctx, remote, dest, branch)
		}
		signInOpen(t, srv).post("/config/project-create", args).want(200)
		<-started
		root, _ := cfg.ProjectRoot("app")
		if err := cfg.RemoveProject("app"); err != nil {
			t.Fatal(err)
		}
		close(finish)
		srv.repoJobs.wg.Wait()
		if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
			t.Fatalf("%v %v", entries, err)
		}
	})
	t.Run("into the worktree folder", func(t *testing.T) {
		srv, cfg, _ := testServer(t)
		root := cfg.ReposRoot()
		if err := cfg.SetWorktreeDir(root); err != nil {
			t.Fatal(err)
		}
		srv.cloneRepo = func(context.Context, string, string, string) error {
			t.Error("cloned into the worktree folder")
			return nil
		}
		signInOpen(t, srv).post("/config/project-clone", args).want(400, "worktree")
		for _, name := range []string{".incoming", "app"} {
			if _, err := os.Lstat(filepath.Join(root, name)); !os.IsNotExist(err) {
				t.Fatalf("%s created: %v", name, err)
			}
		}
	})
}

// Whoever makes a project can use all of it at once, merging included. Adding an
// existing one again must not hand out a grant.
func TestConfigAPIProjectCreatorIsAdmin(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	cfg.WebAuth.AdminDiscordIDs = append(cfg.WebAuth.AdminDiscordIDs, "maker-1", "other-1")
	c := signIn(t, srv, "maker-1", config.WebRoleAdmin)
	dir := t.TempDir()
	c.post("/config/project-create", map[string]any{"name": "made"}).want(200)
	c.post("/config/project-add", map[string]any{"name": "added", "path": dir}).want(200)
	for _, name := range []string{"made", "added"} {
		if !cfg.AccessAllowed(name, "maker-1") || cfg.AccessAllowed(name, "member-1") {
			t.Errorf("%s: wrong members", name)
		}
		if caps := cfg.ResolveCapabilities(name, "maker-1"); !caps.Merge || !caps.AdminProject {
			t.Errorf("%s: caps=%+v", name, caps)
		}
	}
	signIn(t, srv, "other-1", config.WebRoleAdmin).post("/config/project-add", map[string]any{"name": "added", "path": dir}).want(200)
	if cfg.AccessAllowed("added", "other-1") {
		t.Error("adding an existing project again granted access")
	}
}
