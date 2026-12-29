package web

import (
	"net/http"
	"slices"
	"testing"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestSessionAPIOverlaps(t *testing.T) {
	srv := twoProjectAuthServer(t)
	for id, e := range map[string]sessionstore.Entry{
		"w_mine":  {Project: "public", Goal: "mine"},
		"w_other": {Project: "public", Goal: "OTHER", OwnerName: "Kai", PRs: []sessionstore.TrackedPR{{URL: "https://github.com/acme/app/pull/3", Number: 3, State: "OPEN"}}},
		// It moved to a project that this person cannot see.
		"w_secret": {Project: "secret", Goal: "SECRET-GOAL"},
	} {
		if err := srv.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	before := srv.computeLiveRevs().History
	files := slices.Repeat([]string{"a.go"}, 30)
	bot.SetOverlapsForTest(srv.bot, map[string][]bot.Overlap{"w_mine": {
		{ThreadID: "w_secret", State: bot.OverlapConflict, Files: files}, {ThreadID: "w_gone", State: bot.OverlapClean, Files: files},
		{ThreadID: "w_other", State: bot.OverlapConflict, Files: files},
	}})
	if srv.computeLiveRevs().History == before {
		t.Error("an open session page does not hear of a new overlap")
	}
	c := signIn(t, srv, "member-1", config.WebRoleMember)
	var got struct {
		Overlaps []struct {
			SessionID, Goal, State string
			Files                  []string
			FileCount              int
			PR                     struct {
				Owner  string
				Number int
			}
		}
	}
	c.get("/sessions/w_mine").want(http.StatusOK).wantNot("SECRET-GOAL", "w_secret").json(&got)
	if len(got.Overlaps) != 1 || got.Overlaps[0].Goal != "OTHER" || got.Overlaps[0].State != "conflict" || len(got.Overlaps[0].Files) != 20 || got.Overlaps[0].FileCount != 30 || got.Overlaps[0].PR.Owner != "acme" || got.Overlaps[0].PR.Number != 3 {
		t.Fatalf("got=%+v", got)
	}
	c.get("/sessions/w_other").want(http.StatusOK, `"overlaps":[]`)
}
