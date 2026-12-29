package web

import (
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/usermcp"
)

func TestPRWait(t *testing.T) {
	f := waitFixture(t)
	set := func(state, checks string) {
		t.Helper()
		if err := f.srv.sessions.Set("w_pr", sessionstore.Entry{Project: "proj", OwnerID: "member-1", PRs: []sessionstore.TrackedPR{
			{Owner: "acme", Repo: "app", Number: 7, State: state, HeadSHA: "abc1234", Checks: checks},
		}}); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(until string, number, seconds int) (map[string]any, error) {
		return f.srv.userMCPPRWait(t.Context(), waitMember, map[string]any{
			"project": "proj", "owner": "acme", "repo": "app", "number": number, "until": until, "timeoutSeconds": seconds,
		})
	}
	set("OPEN", "… 1")
	for _, until := range []string{"any", "checks", "merged"} {
		if out, err := wait(until, 7, 0); err != nil || out["reason"] != "timeout" {
			t.Fatalf("%s: %v %v", until, out, err)
		}
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		set("OPEN", "✓ 1")
	}()
	if out, err := wait("any", 7, 20); err != nil || out["reason"] != "checks_passed" || out["checks"] != "passed" {
		t.Fatalf("any: %v %v", out, err)
	}
	if out, err := wait("checks", 7, 20); err != nil || out["reason"] != "checks_passed" {
		t.Fatalf("checks, over already: %v %v", out, err)
	}
	if out, err := wait("merged", 7, 0); err != nil || out["reason"] != "timeout" {
		t.Fatalf("merged: %v %v", out, err)
	}
	set("MERGED", "✓ 1")
	for _, until := range []string{"any", "checks", "merged"} {
		if out, err := wait(until, 7, 20); err != nil || out["reason"] != "merged" {
			t.Fatalf("%s: %v %v", until, out, err)
		}
	}
	if _, err := wait("nonsense", 7, 0); err == nil {
		t.Error("until is not checked")
	}
	if _, err := wait("any", 8, 0); err == nil || !strings.Contains(err.Error(), "does not follow") {
		t.Errorf("unknown pull request: %v", err)
	}
	if n := len(f.srv.mcpWaits.n); n != 0 {
		t.Errorf("%d waits left open", n)
	}
	stranger := waitMember
	stranger.ActorID = "nobody"
	if _, err := f.srv.userMCPPRWait(t.Context(), stranger, map[string]any{"project": "proj", "owner": "acme", "repo": "app", "number": 7}); err == nil {
		t.Error("answered somebody without access")
	}
}

func TestProjectAgentHearsHowItsDeployEnds(t *testing.T) {
	f := projectAgentFixture(t)
	notices := func() (out []string) {
		th, _ := f.srv.history.Get("w_mine")
		for _, turn := range th.Turns {
			out = append(out, turn.Response)
		}
		return out
	}
	run := func(status deploy.Status) deploy.Run {
		t.Helper()
		now := time.Now().UTC().Format(time.RFC3339)
		r, err := f.srv.Deploys().SeedRunForTest(deploy.Run{Project: "proj", Service: "api", Env: "prod", SHA: "abc1234", ShortSHA: "abc1234", Status: status, QueuedAt: now, StartedAt: now, EndedAt: now}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	started := run(deploy.StatusRunning)
	f.srv.followForChat("w_mine", usermcp.ToolDeployTrigger, nil, userMCPDeployRunJSON(started))
	if n := notices(); len(n) != 0 {
		t.Fatalf("told before it ended: %q", n)
	}
	started.Status = deploy.StatusFailed
	f.srv.tellDeployAsker(started)
	f.srv.tellDeployAsker(started)
	if n := notices(); len(n) != 1 || !strings.Contains(n[0], "api to prod at abc1234: failed") {
		t.Fatalf("notices=%q", n)
	}
	// It ended before the chat could follow it.
	f.srv.followForChat("w_mine", usermcp.ToolDeployRedeploy, nil, userMCPDeployRunJSON(run(deploy.StatusSucceeded)))
	if n := notices(); len(n) != 2 || !strings.Contains(n[1], "succeeded") {
		t.Fatalf("notices=%q", n)
	}
	f.srv.tellDeployAsker(run(deploy.StatusSucceeded)) // somebody else's
	if n := notices(); len(n) != 2 {
		t.Fatalf("notices=%q", n)
	}
}
