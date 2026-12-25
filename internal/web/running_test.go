package web

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// The Running page and its count are the runs of the project list, so the list
// must hold no run the viewer may not open.
func TestProjectListRunsAreTheViewersOwn(t *testing.T) {
	srv := twoProjectAuthServer(t)
	chat := func(project, owner string) sessionstore.Entry {
		return sessionstore.Entry{Project: project, OwnerID: owner, OwnerName: owner, SessionKind: sessionstore.SessionKindProjectAgent}
	}
	for id, e := range map[string]sessionstore.Entry{
		"own-chat":    chat("public", "member-1"),
		"other-chat":  chat("public", "member-2"),
		"started-run": {Project: "public", Goal: "fix the login", CreatedBy: "member-2", CreatedByName: "Bee", OwnerID: "member-3", OwnerName: "Cee"},
	} {
		if err := srv.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	for id, project := range map[string]string{
		"own-chat": "public", "other-chat": "public", "started-run": "public", "th-secret": "secret",
	} {
		cancel, err := srv.bot.InjectActiveRunForTest(id, project)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(cancel)
	}

	sid, _ := webAPISession(t, srv, "member-1", config.WebRoleMember)
	w := webAPIReq(t, srv, http.MethodGet, "/projects", sid, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
	var out struct {
		Runs []struct {
			SessionID     string `json:"sessionId"`
			Goal          string `json:"goal"`
			StartedByName string `json:"startedByName"`
			StartedAt     string `json:"startedAt"`
			SessionKind   string `json:"sessionKind"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for i, r := range out.Runs {
		got[r.SessionID] = i
	}
	if ids := slices.Sorted(maps.Keys(got)); !slices.Equal(ids, []string{"own-chat", "started-run"}) {
		t.Fatalf("runs = %v", ids)
	}
	if r := out.Runs[got["started-run"]]; r.Goal != "fix the login" || r.StartedByName != "Bee" || r.StartedAt == "" {
		t.Fatalf("started run = %+v", r)
	}
	if r := out.Runs[got["own-chat"]]; r.SessionKind != sessionstore.SessionKindProjectAgent {
		t.Fatalf("own chat = %+v", r)
	}
}
