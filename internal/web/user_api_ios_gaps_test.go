package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// The phone calls these routes with a gl_ Bearer token. Cookie tests of the
// same handlers do not prove that mount.
func TestUserAPIIOSGapRoutesAnswerBearer(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features.StartSessions = true
		cfg.WebAuth.Features.ProjectAgent = true
	})
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_gap", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "ship it",
		LastVerify:  &sessionstore.LastVerify{Name: "unit", OK: true, Summary: "unit pass", RunID: "run-1"},
		ShipBlocked: "checks failed",
	}); err != nil {
		t.Fatal(err)
	}

	member := mintMemberLoginToken(t, f.srv)
	viewer := mintViewerLoginToken(t, f.srv)
	admin := mintUserAPIAdminToken(t, f.srv)

	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/sessions/w_gap", member, "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("session get status=%d body=%s", got.Code, got.Body.String())
	}
	var session map[string]any
	if err := json.Unmarshal(got.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if session["shipBlocked"] != "checks failed" {
		t.Fatalf("shipBlocked=%v", session["shipBlocked"])
	}
	verify, _ := session["lastVerify"].(map[string]any)
	if verify["runId"] != "run-1" {
		t.Fatalf("lastVerify=%v", session["lastVerify"])
	}

	for _, path := range []string{
		"/api/user/v1/projects/proj/checks",
		"/api/user/v1/projects/proj/checks-file",
		"/api/user/v1/projects/proj/memory-suggestions",
		"/api/user/v1/agent-chats",
	} {
		w := userAPIReq(t, f.srv, http.MethodGet, path, member, "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, w.Code, w.Body.String())
		}
	}

	if w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/agent-chats", viewer, "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("viewer agent-chats status=%d body=%s", w.Code, w.Body.String())
	}

	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/missing/verify", member, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("verify missing status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_gap/verify", viewer, "", ""); w.Code != http.StatusForbidden {
		t.Fatalf("viewer verify status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/missing/ship", member, "", `{"anyway":false}`); w.Code != http.StatusNotFound {
		t.Fatalf("ship missing status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_gap/ship", viewer, "", `{"anyway":true}`); w.Code != http.StatusForbidden && w.Code != http.StatusNotFound {
		t.Fatalf("viewer ship status=%d body=%s", w.Code, w.Body.String())
	}

	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/checks/missing/stop", member, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("stop missing status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/checks/missing", member, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("get missing run status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/projects/proj/checks/missing/log?check=a", member, "", ""); w.Code != http.StatusNotFound {
		t.Fatalf("log missing status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/prs/acme/app/1/checks", member, "", ""); w.Code == http.StatusUnauthorized || w.Code >= 500 {
		t.Fatalf("pr checks status=%d body=%s", w.Code, w.Body.String())
	}

	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/memory-suggestions/sg_missing/keep", member, "", `{"name":"n","description":"d","body":"b"}`); w.Code != http.StatusNotFound && w.Code != http.StatusForbidden {
		t.Fatalf("keep missing status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/memory-suggestions/sg_missing/reject", member, "", `{}`); w.Code != http.StatusNotFound && w.Code != http.StatusForbidden {
		t.Fatalf("reject missing status=%d body=%s", w.Code, w.Body.String())
	}

	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-checks", member, "", `{"project":"proj","enabled":true}`); w.Code != http.StatusForbidden {
		t.Fatalf("member project-checks status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/checks", member, "", `{"paused":true}`); w.Code != http.StatusForbidden {
		t.Fatalf("member checks settings status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/project-checks", admin, "", `{"project":"proj","enabled":true,"report":true}`); w.Code != http.StatusOK {
		t.Fatalf("admin project-checks status=%d body=%s", w.Code, w.Body.String())
	}
	if w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/config/checks", admin, "", `{"paused":true}`); w.Code != http.StatusOK {
		t.Fatalf("admin checks settings status=%d body=%s", w.Code, w.Body.String())
	}
	cfg := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config?project=proj", admin, "", "")
	if cfg.Code != http.StatusOK {
		t.Fatalf("config get status=%d body=%s", cfg.Code, cfg.Body.String())
	}
	body := cfg.Body.String()
	for _, want := range []string{`"checksEnabled":true`, `"checksReport":true`, `"paused":true`} {
		if !strings.Contains(body, want) {
			t.Fatalf("config GET missing %s: %s", want, body)
		}
	}
}

func TestUserAPIAgentChatsOffIs404(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/agent-chats", mintMemberLoginToken(t, f.srv), "", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("feature off status=%d body=%s", w.Code, w.Body.String())
	}
}
