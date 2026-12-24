package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
)

func TestUserAPIDeploysBoardIncludesSummaryAndLaneFields(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Deploy = true
	})
	enableUserAPI(t, f.cfg)
	live := seedDeployRun(t, f.srv, deploy.Run{
		Project: "proj", Service: "api", Env: "prod", Repo: "acme/app",
		SHA: "abcdef0123456789", ShortSHA: "abcdef0", Subject: "ship api",
		ActorID: "member-1", ActorName: "Member",
		Status: deploy.StatusSucceeded, QueuedAt: "2026-12-24T01:00:00Z",
		EndedAt: "2026-12-24T01:05:00Z",
	})
	_ = live
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/deploys", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("board status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if out["projects"] != float64(1) || out["live"] != float64(1) {
		t.Fatalf("summary=%v", out)
	}
	if _, ok := out["attention"]; !ok {
		t.Fatalf("attention missing: %s", got.Body.String())
	}
	lanes, _ := out["lanes"].([]any)
	if len(lanes) != 1 {
		t.Fatalf("lanes=%v", out["lanes"])
	}
	lane, _ := lanes[0].(map[string]any)
	if lane["repo"] != "acme/app" || lane["subject"] != "ship api" || lane["actor"] != "Member" {
		t.Fatalf("lane=%v", lane)
	}
	if age, _ := lane["age"].(string); age == "" {
		t.Fatalf("age missing: %v", lane)
	}
	if lane["currentUnknown"] != false || lane["hasCurrent"] != true {
		t.Fatalf("live flags=%v", lane)
	}
}

func TestUserAPIDeploysBoardIncludesShortSHA(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Deploy = true
	})
	enableUserAPI(t, f.cfg)
	seedDeployRun(t, f.srv, deploy.Run{
		Project: "proj", Service: "api", Env: "prod", Repo: "acme/app",
		SHA: "abcdef0123456789", ShortSHA: "abcdef0", Subject: "ship api",
		ActorID: "member-1", ActorName: "Member",
		Status: deploy.StatusSucceeded, QueuedAt: "2026-12-24T01:00:00Z",
		EndedAt: "2026-12-24T01:05:00Z",
	})
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/deploys", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("board status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	lanes, _ := out["lanes"].([]any)
	if len(lanes) != 1 {
		t.Fatalf("lanes=%v", out["lanes"])
	}
	lane, _ := lanes[0].(map[string]any)
	if lane["shortSha"] != "abcdef0" {
		t.Fatalf("shortSha=%v lane=%v", lane["shortSha"], lane)
	}
	if lane["sha"] != "abcdef0123456789" {
		t.Fatalf("sha=%v", lane["sha"])
	}

	seedDeployRun(t, f.srv, deploy.Run{
		Project: "proj", Service: "web", Env: "dev", Repo: "acme/app",
		SHA:    "1234567890abcdef",
		Status: deploy.StatusSucceeded, QueuedAt: "2026-12-24T02:00:00Z",
		EndedAt: "2026-12-24T02:05:00Z",
	})
	derived := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/deploys", mintMemberLoginToken(t, f.srv), "", "")
	dout := userAPIDecodeMap(t, derived.Body)
	found := false
	for _, raw := range dout["lanes"].([]any) {
		row, _ := raw.(map[string]any)
		if row["service"] == "web" {
			found = true
			if row["shortSha"] != "1234567" {
				t.Fatalf("derived shortSha=%v", row["shortSha"])
			}
		}
	}
	if !found {
		t.Fatalf("web lane missing: %v", dout["lanes"])
	}
}

func TestUserAPIDeploysBoardMarksCurrentUnknownOnClippedScan(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Deploy = true
	})
	enableUserAPI(t, f.cfg)
	f.srv.deployScanLimit = 1
	old := seedDeployRun(t, f.srv, deploy.Run{
		Project: "proj", Service: "api", Env: "prod",
		SHA: "0ldl1ve", Status: deploy.StatusSucceeded,
		QueuedAt: "2026-06-01T00:00:00Z", EndedAt: "2026-06-01T00:05:00Z",
	})
	inFlight := seedDeployRun(t, f.srv, deploy.Run{
		Project: "proj", Service: "api", Env: "prod",
		SHA: "n3wshaa", Status: deploy.StatusRunning,
		QueuedAt: "2026-07-20T00:00:00Z",
	})
	touchDeployRun(t, f.srv, old.ID, time.Now().Add(-42*24*time.Hour))
	touchDeployRun(t, f.srv, inFlight.ID, time.Now())

	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/deploys", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("board status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if out["truncated"] != true {
		t.Fatalf("truncated=%v", out["truncated"])
	}
	lanes, _ := out["lanes"].([]any)
	if len(lanes) != 1 {
		t.Fatalf("lanes=%v", out["lanes"])
	}
	lane, _ := lanes[0].(map[string]any)
	if lane["hasCurrent"] != false || lane["currentUnknown"] != true {
		t.Fatalf("clipped lane=%v", lane)
	}
}

func TestUserAPIDeployRunJSONIncludesLogTrunc(t *testing.T) {
	out := userMCPDeployRunJSON(deploy.Run{
		ID: "r1", Service: "api", Env: "prod", Status: deploy.StatusFailed, Error: "step failed",
		Steps: []deploy.StepRecord{{Name: "build", Status: deploy.StatusFailed, LogTrunc: true}},
	})
	if out["error"] != "step failed" {
		t.Fatalf("error=%v", out["error"])
	}
	steps, _ := out["steps"].([]map[string]any)
	if len(steps) != 1 || steps[0]["logTrunc"] != true {
		t.Fatalf("steps=%v", out["steps"])
	}
}

func TestUserAPIDeployListIncludesRepoRelativeManifestPath(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Deploy = true
	})
	enableUserAPI(t, f.cfg)
	member := mintMemberLoginToken(t, f.srv)
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/deploys", member, "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("deploy list status=%d body=%s", got.Code, got.Body.String())
	}
	if strings.Contains(got.Body.String(), f.cfg.Projects["proj"].Path) {
		t.Fatalf("deploy list leaked path: %s", got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	if out["manifestPath"] != deploy.DefaultManifestPath {
		t.Fatalf("manifestPath=%v", out["manifestPath"])
	}

	if err := f.cfg.SetProjectDeployManifestPath("proj", "ci/deploy.yaml"); err != nil {
		t.Fatal(err)
	}
	custom := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/deploys", member, "", "")
	cout := userAPIDecodeMap(t, custom.Body)
	if cout["manifestPath"] != "ci/deploy.yaml" {
		t.Fatalf("custom manifestPath=%v", cout["manifestPath"])
	}
}
