package web

import (
	"net/http"
	"testing"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestUserAPIShipListIncludesOwnerIDAndGoal(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_ship", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", Goal: "ship api",
		PRs: []sessionstore.TrackedPR{{
			Number: 9, State: "OPEN", URL: "https://github.com/acme/app/pull/9",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	got := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/ship?state=all", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("ship status=%d body=%s", got.Code, got.Body.String())
	}
	out := userAPIDecodeMap(t, got.Body)
	rows, _ := out["rows"].([]any)
	if len(rows) == 0 {
		t.Fatalf("ship empty: %s", got.Body.String())
	}
	row, _ := rows[0].(map[string]any)
	if row["ownerId"] != "member-1" {
		t.Fatalf("ownerId=%v row=%v", row["ownerId"], row)
	}
	if row["goal"] != "ship api" {
		t.Fatalf("goal=%v row=%v", row["goal"], row)
	}
	if title, _ := row["title"].(string); title != "" {
		t.Fatalf("title=%v", row["title"])
	}
}

func TestUserAPISessionResetRefusesBusyRun(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	if err := f.srv.sessions.Set("w_busy", sessionstore.Entry{
		Project: "proj", OwnerID: "member-1", OwnerName: "Member", Goal: "live",
	}); err != nil {
		t.Fatal(err)
	}
	if err := bot.SeedActiveRunForTest(f.srv.bot, "w_busy", "proj", "prompt", "live"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bot.FinishRunForTest(f.srv.bot, "w_busy") })
	got := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/sessions/w_busy/reset", mintMemberLoginToken(t, f.srv), "", "")
	if got.Code == http.StatusOK {
		t.Fatalf("busy reset succeeded: %s", got.Body.String())
	}
	if _, ok := f.srv.sessions.Get("w_busy"); !ok {
		t.Fatal("busy reset must not delete the session")
	}
}
