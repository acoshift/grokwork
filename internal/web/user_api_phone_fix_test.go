package web

import (
	"net/http"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
)

func TestUserAPIDeployListFillsActorDisplayName(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.Deploy = true
	})
	enableUserAPI(t, f.cfg)
	member := mintMemberLoginToken(t, f.srv)
	empty := seedDeployRun(t, f.srv, deploy.Run{
		ID: deploy.NewRunID(), Project: "proj", Service: "web", Env: "dev",
		SHA: "abcdef0123456789", ActorID: "member-1", Status: deploy.StatusSucceeded,
		QueuedAt: "2026-12-23T22:48:52Z",
	})
	asID := seedDeployRun(t, f.srv, deploy.Run{
		ID: deploy.NewRunID(), Project: "proj", Service: "web", Env: "dev",
		SHA: "abcdef0123456789", ActorID: "member-1", ActorName: "member-1",
		Status: deploy.StatusSucceeded, QueuedAt: "2026-12-23T22:44:53Z",
	})
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/deploys", member, "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("deploy list status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	runs, _ := out["runs"].([]any)
	found := map[string]map[string]any{}
	for _, item := range runs {
		row, _ := item.(map[string]any)
		id, _ := row["id"].(string)
		found[id] = row
	}
	for _, id := range []string{empty.ID, asID.ID} {
		row := found[id]
		if row == nil {
			t.Fatalf("missing run %s: %s", id, got.Body.String())
		}
		if row["actorName"] != "Member" {
			t.Fatalf("run %s actorName=%v", id, row["actorName"])
		}
	}
}
