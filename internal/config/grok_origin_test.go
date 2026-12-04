package config

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreferGrokOriginRoundTrip(t *testing.T) {
	dir := t.TempDir()
	shared := filepath.Join(dir, "app")
	cfg := &Config{
		Projects: ProjectsMap{
			"zebra": {Path: shared, PreferGrokOrigin: true},
			"alpha": {Path: shared},
			"quiet": {Path: shared, Disabled: true, PreferGrokOrigin: true},
		},
		ConfigPath: filepath.Join(dir, "config.json"),
	}
	if cfg.ProjectPreferGrokOrigin("alpha") || cfg.ProjectPreferGrokOrigin("missing") {
		t.Fatal("unset project should not prefer")
	}
	// Disabled zebra-order: alpha is the first enabled project on the path.
	if cfg.PreferGrokOriginForPath(shared) {
		t.Fatal("first enabled project does not prefer")
	}
	cfg.Projects["alpha"] = ProjectConfig{Path: shared, PreferGrokOrigin: true}
	if !cfg.PreferGrokOriginForPath(shared) {
		t.Fatal("first enabled project prefers")
	}
	cfg.Projects["alpha"] = ProjectConfig{Path: shared, Disabled: true, PreferGrokOrigin: true}
	cfg.Projects["zebra"] = ProjectConfig{Path: shared, PreferGrokOrigin: true, GrokOriginRepo: "user/app"}
	got := cfg.GrokOriginSettingsForPath(shared)
	if !got.Prefer || got.Repo != "user/app" {
		t.Fatalf("disabled project must not hide a later enabled one: %+v", got)
	}

	if err := cfg.SetProjectRepoFetch("zebra", 15, true, "user/app.git"); err != nil {
		t.Fatal(err)
	}
	if !cfg.ProjectPreferGrokOrigin("zebra") || cfg.ProjectRepoFetchIntervalMinutes("zebra") != 15 {
		t.Fatal("setter did not store both fields")
	}
	if got := cfg.ProjectGrokOriginSettings("zebra").Repo; got != "user/app" {
		t.Fatalf("repo %q", got)
	}
	if err := cfg.SetProjectPrimaryBranch("zebra", "prod"); err != nil {
		t.Fatal(err)
	}
	again := reloadConfig(t, cfg.ConfigPath)
	if !again.ProjectPreferGrokOrigin("zebra") {
		t.Fatal("unrelated save dropped preferGrokOrigin")
	}
	if again.ProjectGrokOriginSettings("zebra").Repo != "user/app" {
		t.Fatal("unrelated save dropped grokOriginRepo")
	}
	if again.ProjectRepoFetchIntervalMinutes("zebra") != 15 {
		t.Fatalf("interval=%d", again.ProjectRepoFetchIntervalMinutes("zebra"))
	}
	raw, err := again.Projects.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"preferGrokOrigin":true`) {
		t.Fatalf("marshal dropped preferGrokOrigin: %s", raw)
	}
	if got := cloneProjectsMap(again.Projects)["zebra"].PreferGrokOrigin; !got {
		t.Fatal("clone dropped preferGrokOrigin")
	}
	var targetsPrefer bool
	for _, tgt := range again.IdleRepoFetchTargets() {
		if tgt.Name == "zebra" {
			targetsPrefer = tgt.PreferGrokOrigin
		}
	}
	if !targetsPrefer {
		t.Fatal("idle target lost preferGrokOrigin")
	}

	if err := cfg.SetProjectRepoFetch("zebra", 15, false, ""); err != nil {
		t.Fatal(err)
	}
	cleared := reloadConfig(t, cfg.ConfigPath)
	if cleared.ProjectPreferGrokOrigin("zebra") {
		t.Fatal("saving the form unchecked should clear the flag")
	}
	if cleared.ProjectGrokOriginSettings("zebra").Repo != "" {
		t.Fatal("blank grokOriginRepo was stored")
	}
	if cleared.ProjectRepoFetchIntervalMinutes("zebra") != 15 {
		t.Fatal("clearing the flag changed the interval")
	}
	clearedRaw, err := cleared.Projects.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(clearedRaw, &decoded); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(decoded["zebra"]), "preferGrokOrigin") {
		t.Fatalf("false flag was stored on zebra: %s", decoded["zebra"])
	}

	if err := cfg.SetProjectRepoFetch("zebra", 15, false, "user/app"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectRepoFetchIntervalMinutes("zebra", 9); err != nil {
		t.Fatal(err)
	}
	if cfg.ProjectPreferGrokOrigin("zebra") {
		t.Fatal("interval-only save turned the flag back on")
	}
	if cfg.ProjectGrokOriginSettings("zebra").Repo != "user/app" {
		t.Fatal("interval-only save cleared grokOriginRepo")
	}
	if err := cfg.SetProjectRepoFetch("missing", 5, true, ""); err == nil {
		t.Fatal("expected unknown project error")
	}
	if err := cfg.SetProjectRepoFetch("zebra", -1, true, ""); err == nil {
		t.Fatal("expected negative interval error")
	}
	if err := cfg.SetProjectRepoFetch("zebra", 9, false, "not a repo"); err == nil {
		t.Fatal("expected invalid grokOriginRepo error")
	}
	if cfg.ProjectGrokOriginSettings("zebra").Repo != "user/app" {
		t.Fatal("invalid save changed grokOriginRepo")
	}
	var bad ProjectsMap
	if err := json.Unmarshal([]byte(`{"p":{"path":"/tmp/x","grokOriginRepo":"org/app/extra"}}`), &bad); err == nil {
		t.Fatal("load accepted a grokOriginRepo with an extra path")
	}
	var good ProjectsMap
	if err := json.Unmarshal([]byte(`{"p":{"path":"/tmp/x","grokOriginRepo":"user/app.git"}}`), &good); err != nil {
		t.Fatal(err)
	}
	if good["p"].GrokOriginRepo != "user/app" {
		t.Fatalf("normalized %q", good["p"].GrokOriginRepo)
	}
}
