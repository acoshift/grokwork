package web

import (
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/weekly"
)

func TestWeeklyNoticeSwitch(t *testing.T) {
	f := newAuthFixture(t, nil)
	member, viewer := signIn(t, f.srv, "member-1", config.WebRoleMember), signIn(t, f.srv, "viewer-1", config.WebRoleViewer)
	const path = "/weekly/notice"
	member.get("/weekly").want(200, `"available":true`, `"on":false`)
	// Naming somebody else changes nothing for them.
	member.post(path, map[string]any{"on": true, "actorId": "viewer-1"}).want(200, `"on":true`)
	viewer.get("/weekly").want(200, `"on":false`)
	if ev := lastAuditRow(t, f.srv, audit.ActionWeeklyNoticeSet, true); ev.Actor != "member-1" || ev.Detail["on"] != true {
		t.Fatalf("audit=%+v", ev)
	}
	member.post(path, map[string]any{"on": "yes"}).want(400)
	member.get("/weekly").want(200, `"on":true`)
	member.post(path, map[string]any{"on": false}).want(200, `"on":false`)
	member.get("/weekly?week=soon").want(400)
	member.get("/weekly?week=2999-01-01").want(200, `"current":true`)
}

func TestWeeklyWithoutAccounts(t *testing.T) {
	srv, _, _ := testServer(t)
	c := signInOpen(t, srv)
	c.get("/weekly").want(200, `"available":false`)
	c.post("/weekly/notice", map[string]any{"on": true}).want(400)
}

func TestLinkMovesWeeklyNotice(t *testing.T) {
	f := newAuthFixture(t, withProviders(true, false))
	linkFixture(t, f, nil)
	sid, _ := f.login(t, "member-1", config.WebRoleMember)
	if err := f.srv.bot.SetWeeklyNotice("google:sub-1", true); err != nil {
		t.Fatal(err)
	}
	if msg := redirectErr(t, linkVia(t, f, config.ActorKindGoogle, "g-admin", sid)); msg != "" {
		t.Fatal(msg)
	}
	if !f.srv.bot.WeeklyNoticeOn("member-1") || f.srv.bot.WeeklyNoticeOn("google:sub-1") {
		t.Fatal("the switch did not move to the account")
	}
}

// A member's summary has nothing of a hidden project, in a list or in a sum.
func TestWeeklyHidesOtherProjects(t *testing.T) {
	srv := twoProjectAuthServer(t)
	at := weekly.Start(time.Now()).AddDate(0, 0, -7)
	for i, project := range []string{"public", "secret"} {
		if err := srv.sessions.Set("w_week_"+project, sessionstore.Entry{Project: project, PRs: []sessionstore.TrackedPR{{
			Number: 90 + i, State: "MERGED", Title: "merged in " + project, Owner: "acme", Repo: project,
			CreatedAt: at.Add(time.Hour), EndedAt: at.Add(5 * time.Hour),
		}}}); err != nil {
			t.Fatal(err)
		}
		addTurn(t, srv, "w_week_"+project, at.Add(3*time.Hour).Format(time.RFC3339), usageTurn(project, "u1", "alice", "m", &history.Usage{InputTokens: 5}))
	}
	path := "/weekly?week=" + at.Format(time.DateOnly)
	for actor, want := range map[string]int{"member-1": 1, "admin-1": 2} {
		role := config.WebRoleMember
		if want == 2 {
			role = config.WebRoleAdmin
		}
		c := webAPIAs(t, srv, actor, role)
		got := c.get(t, path).want(t, 200)
		total := got.body["total"].(map[string]any)
		if total["merged"] != float64(want) || total["runs"] != float64(want) || total["rework"] != float64(want) || total["unpriced"] != float64(want) || len(got.rows("merges")) != want || len(got.rows("projects")) != want {
			t.Errorf("%s: %s", actor, got.raw)
		}
		if want == 1 {
			if strings.Contains(got.raw, "secret") {
				t.Errorf("%s sees the hidden project: %s", actor, got.raw)
			}
			if got := c.get(t, path+"&project=secret"); got.code != 404 {
				t.Errorf("naming it: %d %s", got.code, got.raw)
			}
		}
	}
}

// The week's cost is what the spend page has for the same runs, those outside of
// sessions included.
func TestWeeklySpendIsTheSpendPage(t *testing.T) {
	srv, cfg, _ := testServer(t)
	opusRates(t, cfg)
	now := time.Now().UTC()
	addTurn(t, srv, "t1", now.Format(time.RFC3339), usageTurn("proj", "u1", "alice", "claude-opus-5", &history.Usage{InputTokens: 1_000_000}))
	title := usageTurn("proj", "", "Title", "claude-opus-5", &history.Usage{InputTokens: 2_000_000})
	title.At = ""
	if err := srv.bot.QuickReviews().AddTurns(now, "proj", title); err != nil {
		t.Fatal(err)
	}
	c := signInOpen(t, srv)
	var got struct{ Total struct{ Dollars float64 } }
	c.get("/weekly").want(200).json(&got)
	if page := getSpendAPI(c, "/spend"); got.Total.Dollars != 15 || page.Total.Dollars != 15 {
		t.Fatalf("weekly=%v spend=%v", got.Total.Dollars, page.Total.Dollars)
	}
}
