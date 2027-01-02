package web

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/nextstep"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// stepFixture is projectAgentFixture with a deploy pipeline and one session that has an
// open pull request. allow-user's chat is w_theirs, and allow-user may merge.
func stepFixture(t *testing.T) *authFixture {
	t.Helper()
	f := projectAgentFixture(t)
	f.cfg.GrokBin, f.cfg.ClaudeBin = writeWebFakeGrok(t), writeWebFakeClaude(t)
	f.cfg.WorktreeIsolation, f.cfg.SummarizeThreadTitle = new(false), new(false)
	t.Cleanup(func() { bot.WaitIdleForTest(f.srv.bot, 10*time.Second) })
	dir, _ := f.cfg.ProjectPath("proj")
	if err := execGitInit(t, dir); err != nil {
		t.Fatal(err)
	}
	f.srv.ghRunner = func(_ context.Context, _, name string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.HasPrefix(joined, "ls-tree"):
			return fmt.Appendf(nil, "100644 blob deadbeef  %d\t.grokwork/deploy.yaml", len(testDeployManifest)), nil
		case strings.HasPrefix(joined, "cat-file blob"):
			return []byte(testDeployManifest), nil
		}
		return []byte("{}"), nil
	}
	f.srv.bot.SetGHRunner(func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		if slices.Contains(args, "https://github.com/acme/app/pull/9") {
			return []byte(`{"number":9,"url":"https://github.com/acme/app/pull/9","title":"Upload fix","state":"OPEN","headRefOid":"aaa","headRefName":"up"}`), nil
		}
		return nil, errors.New("not in this test")
	})
	if err := f.cfg.SetProjectDeployEnabled("proj", true); err != nil {
		t.Fatal(err)
	}
	for env, gate := range map[string]string{"prod": "approve", "dev": ""} {
		if err := f.cfg.SetProjectDeployEnvPolicy("proj", env, config.DeployEnvPolicy{RequireCapability: gate, AllowedRefs: []string{"*"}}); err != nil {
			t.Fatal(err)
		}
	}
	e := sessionstore.Entry{Project: "proj", OwnerID: "allow-user", Goal: "Login fix"}
	e.UpsertPR(sessionstore.TrackedPR{Owner: "acme", Repo: "app", Number: 4, URL: "https://github.com/acme/app/pull/4", State: "OPEN", HeadRef: "grokwork/w_login"})
	if err := f.srv.sessions.Set("w_login", e); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *authFixture) step(t *testing.T, actor string, args map[string]any) (bot.NextStepView, error) {
	t.Helper()
	out, err := f.srv.ProjectAgentCall(t.Context(), chatCred(actor), toolNextStepAdd, args)
	if err != nil {
		return bot.NextStepView{}, err
	}
	return out.(map[string]any)["step"].(bot.NextStepView), nil
}

func stepWith(do string, more map[string]any) map[string]any {
	args := map[string]any{"do": do, "after": "w_login"}
	maps.Copy(args, more)
	return args
}

func TestNextStepToolsFollowRoleAndTurn(t *testing.T) {
	f := stepFixture(t)
	steps := func(names []string) []string {
		return slices.DeleteFunc(names, func(n string) bool { return !isNextStepTool(n) })
	}
	for actor, want := range map[string]int{"allow-user": 3, "member-1": 3, "viewer-1": 0} {
		if got := steps(toolNames(t, f.srv, chatCred(actor))); len(got) != want {
			t.Errorf("%s is offered %v", actor, got)
		}
	}
	report := chatCred("allow-user")
	report.Caps.ProjectAgentReadOnly = true
	if got := steps(toolNames(t, f.srv, report)); !slices.Equal(got, []string{toolNextStepsList}) {
		t.Errorf("a report turn is offered %v", got)
	}
	s, err := f.step(t, "allow-user", stepWith("session_start", map[string]any{"prompt": "x"}))
	if err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string]map[string]any{
		toolNextStepAdd:    stepWith("session_start", map[string]any{"prompt": "x"}),
		toolNextStepCancel: {"stepId": s.ID},
	} {
		if _, err := f.srv.ProjectAgentCall(t.Context(), report, name, args); err == nil || !strings.Contains(err.Error(), "only reports") {
			t.Errorf("%s in a report turn: %v", name, err)
		}
		if _, err := f.srv.ProjectAgentCall(t.Context(), chatCred("viewer-1"), name, args); err == nil || !strings.Contains(err.Error(), "for questions") {
			t.Errorf("%s with a role for questions: %v", name, err)
		}
		if _, err := f.srv.callUserMCPTool(t.Context(), userMCPPrincipal{ActorID: "allow-user", Role: config.WebRoleMember}, name, args); err == nil {
			t.Errorf("the user MCP has %s", name)
		}
	}
	if out, err := f.srv.ProjectAgentCall(t.Context(), report, toolNextStepsList, nil); err != nil || len(out.(map[string]any)["steps"].([]bot.NextStepView)) != 1 {
		t.Errorf("a report cannot read the steps: %v %v", out, err)
	}
}

func TestNextStepAddReadsItsArguments(t *testing.T) {
	f := stepFixture(t)
	start := func(more map[string]any) map[string]any {
		args := stepWith("session_start", map[string]any{"prompt": "Build it", "title": "Logout page"})
		maps.Copy(args, more)
		return args
	}
	first, err := f.step(t, "allow-user", start(nil))
	if err != nil {
		t.Fatal(err)
	}
	if first.What != `Start "Logout page"` || first.Waits != `Waits for the merge of "Login fix"` || first.Message != "Build it" {
		t.Fatalf("%+v", first)
	}
	running, err := f.srv.Deploys().SeedRunForTest(deploy.Run{Project: "proj", Service: "api", Env: "dev", Status: deploy.StatusRunning}, nil)
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := f.srv.Deploys().SeedRunForTest(deploy.Run{Project: "other", Service: "api", Env: "dev", Status: deploy.StatusRunning}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name  string
		actor string
		args  map[string]any
		want  string // a part of the error, or what the step does and waits for
		ok    bool
	}{
		{"named pull request", "", stepWith("pr_merge", map[string]any{"pr": "acme/app#9"}), `Merge #9 "Upload fix"`, true},
		{"its own pull requests", "", stepWith("pr_merge", map[string]any{"after": first.ID, "sessionId": first.ID}), `Waits until "Logout page" has finished`, true},
		{"deploy", "", stepWith("deploy_trigger", map[string]any{"services": []any{"api"}, "env": "dev", "ref": "", "pr": ""}), "Deploy api to dev", true},
		{"after a pull request", "", start(map[string]any{"after": "https://github.com/acme/app/pull/9"}), `merge of #9 "Upload fix"`, true},
		{"after a deploy", "", start(map[string]any{"after": running.ID}), "Waits for the deploy of api to dev", true},

		{"unknown action", "", stepWith("pr_close", map[string]any{"pr": "acme/app#9"}), "do must be one of", false},
		{"argument of another action", "", start(map[string]any{"env": "dev"}), `does not take "env"`, false},
		{"unknown argument", "", start(map[string]any{"when": "friday"}), `does not take "when"`, false},
		{"no message", "", stepWith("session_start", nil), "prompt is required", false},
		{"nothing to wait for", "", start(map[string]any{"after": ""}), "after is required", false},
		{"only a comma", "", start(map[string]any{"after": ", "}), "after is required", false},
		{"unknown until", "", start(map[string]any{"until": "friday"}), "until must be", false},
		{"session of another project", "", start(map[string]any{"after": "w_other"}), "no such session", false},
		{"a chat", "", start(map[string]any{"after": "w_theirs"}), "no such session", false},
		{"continue another project", "", stepWith("session_continue", map[string]any{"prompt": "x", "sessionId": "w_other"}), "no such session", false},
		{"step of somebody else", "member-1", start(map[string]any{"after": first.ID}), "no such step", false},
		{"pull request of another repository", "", stepWith("pr_merge", map[string]any{"pr": "else/where#1"}), "not a repository", false},
		{"merge that waits for itself", "", stepWith("pr_merge", map[string]any{"sessionId": "w_login", "until": "merged"}), "wait for the merge that it has to do", false},
		{"both ways to name it", "", stepWith("pr_merge", map[string]any{"sessionId": "w_login", "pr": "acme/app#9"}), "either pr or sessionId", false},
		{"deploy of another project", "", start(map[string]any{"after": foreign.ID}), "no deploy", false},
		{"gated environment", "", stepWith("deploy_trigger", map[string]any{"services": []any{"api"}, "env": "prod"}), "has a gate", false},
		{"unknown service", "", stepWith("deploy_trigger", map[string]any{"services": []any{"nope"}, "env": "dev"}), "unknown service", false},
		{"another project by name", "", start(map[string]any{"project": "other"}), `works on project "proj" only`, false},

		{"merge without the capability", "member-1", stepWith("pr_merge", map[string]any{"pr": "acme/app#9"}), "merge capability", false},
		{"nobody", "stranger", start(nil), "forbidden", false},
	} {
		actor := tt.actor
		if actor == "" {
			actor = "allow-user"
		}
		s, err := f.step(t, actor, tt.args)
		switch {
		case tt.ok && (err != nil || !strings.Contains(s.What+" "+s.Waits, tt.want)):
			t.Errorf("%s: %+v %v", tt.name, s, err)
		case !tt.ok && (err == nil || !strings.Contains(err.Error(), tt.want)):
			t.Errorf("%s: err=%v, want %q", tt.name, err, tt.want)
		}
	}
	if n := len(f.srv.bot.NextSteps().All()); n != 6 {
		t.Errorf("%d steps", n)
	}
}

// Every right is asked again when a step runs, by the code that the agent's tools use.
func TestNextStepChecksItsOwnerAgain(t *testing.T) {
	merge := nextstep.Step{Project: "proj", OwnerID: "allow-user", Do: nextstep.Do{Tool: nextstep.Merge, PR: &nextstep.PR{Owner: "acme", Repo: "app", Number: 9}}}
	start, dep := merge, merge
	start.Do = nextstep.Do{Tool: nextstep.StartSession, Prompt: "x"}
	dep.Do = nextstep.Do{Tool: nextstep.Deploy, Services: []string{"api"}, Env: "dev"}
	role := func(name string) func(*config.Config) {
		return func(c *config.Config) { c.Projects["proj"].CapabilityByUser["allow-user"] = name }
	}
	for _, tt := range []struct {
		name string
		step nextstep.Step
		edit func(*config.Config)
		want string
	}{
		{"no merge capability", merge, role("approver"), "merge capability"},
		{"only questions", start, role("operator"), "for questions"},
		{"no access", start, func(c *config.Config) {
			pc := c.Projects["proj"]
			pc.AllowedUserIDs = []string{"member-1"}
			c.Projects["proj"] = pc
		}, "no access"},
		{"project agent off", start, func(c *config.Config) { c.WebAuth.Features.ProjectAgent = false }, ""},
		{"merging off", merge, func(c *config.Config) { c.WebAuth.Features.Merge = false }, "turned off"},
		{"sessions off", start, func(c *config.Config) { c.WebAuth.Features.StartSessions = false }, "turned off"},
		{"deploys off", dep, func(c *config.Config) { c.WebAuth.Features.Deploy = false }, ""},
		{"environment got a gate", dep, func(c *config.Config) {
			if err := c.SetProjectDeployEnvPolicy("proj", "dev", config.DeployEnvPolicy{RequireCapability: "approve"}); err != nil {
				t.Fatal(err)
			}
		}, "has a gate"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := stepFixture(t)
			if err := f.srv.CheckNextStep(tt.step); err != nil {
				t.Fatalf("before: %v", err)
			}
			tt.edit(f.cfg)
			if err := f.srv.CheckNextStep(tt.step); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("check: %v", err)
			}
			// The tool itself refuses too. A gate is the exception, since its own check
			// needs the commit that a person has seen.
			args := map[string]any{"prompt": "x", "owner": "acme", "repo": "app", "number": 9, "services": []string{"api"}, "env": "dev"}
			if _, err := f.srv.RunNextStep(t.Context(), "w_theirs", tt.step, args); err == nil {
				t.Fatal("it ran")
			}
		})
	}
}

// A step that runs is the agent's own tool call in its owner's name, marked as one that
// nobody asked for now.
func TestNextStepRunsAsItsOwnerUnattended(t *testing.T) {
	f := stepFixture(t)
	if err := f.srv.sessions.Delete("w_mine"); err != nil {
		t.Fatal(err)
	}
	c := webAPIAs(t, f.srv, "allow-user", config.WebRoleMember)
	other := webAPIAs(t, f.srv, "member-1", config.WebRoleMember)
	a, err := f.step(t, "allow-user", stepWith("session_start", map[string]any{"prompt": "Build the zebra page", "title": "Zebra", "mode": "fix"}))
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.step(t, "allow-user", stepWith("session_continue", map[string]any{"after": a.ID, "sessionId": a.ID, "prompt": "more"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.get(t, agentPath).want(t, 200).rows("steps"); len(got) != 2 || got[0]["message"] != "Build the zebra page" || got[0]["state"] != "waiting" {
		t.Fatalf("steps=%v", got)
	}

	// Somebody else's chat does not have them.
	if got := other.get(t, agentPath).want(t, 200).rows("steps"); len(got) != 0 {
		t.Fatalf("other=%v", got)
	}
	for _, act := range []string{"start", "cancel"} {
		other.post(t, agentPath+"/steps/"+a.ID+"/"+act, nil).want(t, 404)
		c.post(t, agentPath+"/steps/step_none/"+act, nil).want(t, 404)
	}
	// This one needs the session that the first one starts.
	c.post(t, agentPath+"/steps/"+b.ID+"/start", nil).want(t, 400)

	var got []bot.StartTaskOpts
	bot.SetStartTaskHookForTest(f.srv.bot, func(o bot.StartTaskOpts) { got = append(got, o) })
	c.post(t, agentPath+"/steps/"+a.ID+"/start", nil).want(t, 200)
	c.post(t, agentPath+"/steps/"+a.ID+"/start", nil).want(t, 400)
	if len(got) != 1 || got[0].Actor.ID != "allow-user" || got[0].Actor.Via != bot.ViaNextStep || !strings.Contains(got[0].Prompt, "zebra page") {
		t.Fatalf("started=%+v", got)
	}
	step, _ := f.srv.bot.NextSteps().Get(a.ID)
	e, ok := f.srv.sessions.Get(step.Result.Session)
	if step.State != nextstep.Ran || !ok || e.Goal != "Zebra" || !slices.Equal(e.AgentUnits, []string{"w_theirs"}) {
		t.Fatalf("%+v %+v", step, e)
	}
	if steps := c.get(t, agentPath).want(t, 200).rows("steps"); len(steps) != 1 || steps[0]["id"] != b.ID {
		t.Fatalf("steps=%v", steps)
	}
	c.post(t, agentPath+"/steps/"+b.ID+"/cancel", nil).want(t, 200)
	if steps := c.get(t, agentPath).want(t, 200).rows("steps"); len(steps) != 0 {
		t.Fatalf("steps=%v", steps)
	}
	for _, action := range []string{audit.ActionNextStepAdd, audit.ActionNextStepRun, audit.ActionNextStepCancel} {
		wantAuditRow(t, c, action, true)
	}
	if !auditContains(t, f.srv, `"via":"next step"`) {
		t.Error("the row of the tool does not say who called it")
	}
	if auditContains(t, f.srv, "zebra") || auditContains(t, f.srv, "Zebra") {
		t.Error("a message reached the audit log")
	}
}

func TestStoppedStepsAreShownUntilCleared(t *testing.T) {
	f := stepFixture(t)
	c := webAPIAs(t, f.srv, "allow-user", config.WebRoleMember)
	a, err := f.step(t, "allow-user", stepWith("session_start", map[string]any{"prompt": "x"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.bot.NextSteps().Stop(a.ID, []nextstep.State{nextstep.Waiting}, nextstep.Cancelled, "It was closed.", time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := c.get(t, agentPath).want(t, 200).rows("steps"); len(got) != 1 || got[0]["state"] != "cancelled" || got[0]["why"] != "It was closed." {
		t.Fatalf("steps=%v", got)
	}
	before := f.srv.computeLiveRevs().History
	c.post(t, agentPath+"/steps/clear", nil).want(t, 200)
	if got := c.get(t, agentPath).want(t, 200).rows("steps"); len(got) != 0 {
		t.Fatalf("steps=%v", got)
	}
	if f.srv.computeLiveRevs().History == before {
		t.Error("an open page does not hear of it")
	}
}
