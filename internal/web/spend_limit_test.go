package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
)

type spendLimitReply struct {
	Limit *struct {
		LimitUSD, UsedUSD float64
		Percent           int
		AtLimit, Month    string
		ResetsAt          time.Time
		Reached, Minimum  bool
		Unpriced          int
		UnpricedModels    []string
	}
}

func TestSpendLimitAPI(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c, api := signInOpen(t, srv), webAPIOpen(srv)
	get := func(path string) spendLimitReply {
		t.Helper()
		var out spendLimitReply
		c.get(path).want(200).json(&out)
		return out
	}
	if got := get("/projects/proj/spend"); got.Limit != nil {
		t.Fatalf("a limit by default: %+v", got.Limit)
	}
	save := func(code int, body map[string]any) {
		t.Helper()
		body["project"] = "proj"
		api.post(t, "/config/project-spend-limit", body).want(t, code)
	}
	save(200, map[string]any{"monthlyUsd": 12.5, "atLimit": "stop"})
	addTurn(t, srv, "t", time.Now().UTC().Format(time.RFC3339), usageTurn("proj", "u1", "alice", "claude-opus-5", &history.Usage{InputTokens: 1_000_000}))
	got := get("/projects/proj/spend").Limit
	if got == nil || got.LimitUSD != 12.5 || got.UsedUSD != 0 || got.AtLimit != "stop" || got.Reached || !got.Minimum || got.Unpriced != 1 || len(got.UnpricedModels) != 1 {
		t.Fatalf("limit=%+v", got)
	}
	if got.Month != time.Now().UTC().Format("2006-01") || got.ResetsAt.Day() != 1 || !got.ResetsAt.After(time.Now()) {
		t.Fatalf("month=%s resets=%s", got.Month, got.ResetsAt)
	}
	// A price counts at once, for what has run already too.
	api.post(t, "/config/model-rates", map[string]any{"rates": map[string]any{"claude-opus-5": map[string]any{"inputPerMTok": 15}}}).want(t, 200)
	if got = get("/projects/proj/spend").Limit; !got.Reached || got.Percent != 120 || got.Minimum {
		t.Fatalf("limit=%+v", got)
	}
	if got := get("/spend"); got.Limit != nil {
		t.Fatal("the page of all projects has one project's limit")
	}
	// A field that is left out stays.
	save(200, map[string]any{"monthlyUsd": 20})
	if l, _ := cfg.ProjectSpendLimit("proj"); *l.MonthlyUSD != 20 || !l.Stops() {
		t.Fatalf("limit=%+v", l)
	}
	for _, bad := range []any{0, -5, "ten"} {
		save(400, map[string]any{"monthlyUsd": bad})
	}
	save(400, map[string]any{"atLimit": "halt"})
	save(200, map[string]any{"monthlyUsd": nil})
	if _, ok := cfg.ProjectSpendLimit("proj"); ok {
		t.Fatal("the limit is still there")
	}
}

func TestSpendLimitIsForWebAdmins(t *testing.T) {
	f := newAuthFixture(t, func(cfg *config.Config) {
		pc := cfg.Projects["proj"]
		// An admin of the project is told of the limit, and cannot move it.
		pc.CapabilityByUser = map[string]string{"member-1": "admin"}
		cfg.Projects["proj"] = pc
		cfg.WebAuth.Features.StartSessions = true
		cfg.ModelRates = map[string]config.ModelRate{"claude-opus-5": {InputPerMTok: new(50.0)}}
	})
	enableUserAPI(t, f.cfg)
	body := `{"project":"proj","monthlyUsd":50,"atLimit":"stop"}`
	last := func() audit.Event {
		t.Helper()
		evs, err := f.srv.audit.ReadDay(time.Now())
		if err != nil || len(evs) == 0 {
			t.Fatalf("evs=%v err=%v", evs, err)
		}
		return evs[len(evs)-1]
	}
	if code, _ := configAPI(t, f, mintMemberLoginToken(t, f.srv), "project-spend-limit", body); code != http.StatusForbidden {
		t.Fatalf("member: %d", code)
	}
	if ev := last(); ev.Action != audit.ActionAccessDeny || ev.OK {
		t.Fatalf("audit=%+v", ev)
	}
	if _, ok := f.cfg.ProjectSpendLimit("proj"); ok {
		t.Fatal("a member set the limit")
	}
	admin := mintUserAPIAdminToken(t, f.srv)
	if code, out := configAPI(t, f, admin, "project-spend-limit", body); code != http.StatusOK {
		t.Fatalf("admin: %d %v", code, out)
	}
	if ev := last(); ev.Action != audit.ActionConfigSetProjectSpendLimit || !ev.OK || ev.Detail["monthlyUsd"] != 50.0 || ev.Detail["atLimit"] != "stop" {
		t.Fatalf("audit=%+v", ev)
	}

	addTurn(t, f.srv, "t", time.Now().UTC().Format(time.RFC3339), usageTurn("proj", "u1", "alice", "claude-opus-5", &history.Usage{InputTokens: 1_000_000}))
	w := userAPIReq(t, f.srv, http.MethodPost, "/api/user/v1/projects/proj/sessions", admin, "", `{"prompt":"x"}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "spend_limit") || !strings.Contains(w.Body.String(), "$50.00 of $50.00 used") {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	if ev := last(); ev.Action != audit.ActionSessionStart || ev.OK || !strings.Contains(ev.Error, "spending limit") {
		t.Fatalf("audit=%+v", ev)
	}
}
