package web

import (
	"testing"

	"github.com/acoshift/grokwork/internal/deploy"
)

func seedRun(t *testing.T, srv *Server, status deploy.Status, logBody string) deploy.Run {
	t.Helper()
	run, err := srv.Deploys().SeedRunForTest(deploy.Run{
		Project: "proj", Repo: "acme/api", Service: "api", Env: "prod",
		Ref: "main", SHA: "abcdef1234567890", ShortSHA: "abcdef1",
		Status: status, ActorName: "Alice", QueuedAt: "2026-07-20T10:00:00Z",
		Steps: []deploy.StepRecord{
			{Name: "build", Command: "docker build .", Status: deploy.StatusSucceeded, ExitCode: 0},
			{Name: "rollout", Command: "kubectl apply", Status: status},
		},
		CurrentStep: 1,
	}, map[int]string{1: logBody})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func TestLiveRevsIncludesDeploy(t *testing.T) {
	srv := deploysServer(t, testDeployManifest)
	before := srv.computeLiveRevs()
	if before.Deploy == "" {
		t.Fatal("deploy domain has no fingerprint")
	}
	// A run that starts and finishes inside one tick must still move the rev, or
	// a passive viewer's board never refreshes for it.
	seedRun(t, srv, deploy.StatusSucceeded, "")
	after := srv.computeLiveRevs()
	if after.Deploy == before.Deploy {
		t.Fatal("deploy fingerprint did not change after a run was recorded")
	}
}
