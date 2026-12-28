package web

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
)

type spendRow struct {
	Key      string
	Turns    int
	Tokens   int
	Dollars  float64
	Priced   int
	Unpriced int
}

type spendReply struct {
	Total                                  spendRow
	ByProject, ByActor, BySession, ByMonth []spendRow
	UnpricedModels                         []string
	Partial                                bool
}

func spendKeys(rows []spendRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Key)
	}
	return out
}

func getSpendAPI(c webClient, path string) spendReply {
	c.t.Helper()
	var out spendReply
	c.get(path).want(200).json(&out)
	return out
}

func addTurn(t *testing.T, srv *Server, thread, at string, turn history.Turn) {
	t.Helper()
	if at != "" {
		turn.At = at
	}
	if err := srv.history.Append(thread, turn); err != nil {
		t.Fatal(err)
	}
}

// Tokens and dollars are separate answers: a model with no rate counts its
// tokens, is named, and makes the total a floor instead of a low number.
func TestSpendAPIReportsAFloorForUnpricedModels(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := signInOpen(t, srv)
	july, august := "2026-07-20T10:00:00Z", "2026-08-02T08:00:00Z"
	addTurn(t, srv, "t-cost", july, usageTurn("proj", "u1", "alice", "claude-opus-5", &history.Usage{InputTokens: 1_000_000}))
	addTurn(t, srv, "t-cost", august, usageTurn("proj", "u2", "bob", "claude-opus-5", &history.Usage{OutputTokens: 1_000_000}))

	got := getSpendAPI(c, "/spend")
	if got.Total.Tokens != 2_000_000 || got.Total.Priced != 0 || got.Total.Unpriced != 2 || got.Total.Dollars != 0 {
		t.Fatalf("no rates: total=%+v", got.Total)
	}

	opusRates(t, cfg)
	if got := getSpendAPI(c, "/spend"); got.Partial || got.Total.Dollars != 30 || len(got.UnpricedModels) != 0 {
		t.Fatalf("all priced: %+v", got)
	}
	addTurn(t, srv, "t-nocost", july, usageTurn("proj", "u1", "alice", "grok-4.5", &history.Usage{InputTokens: 500_000, OutputTokens: 10_000}))
	got = getSpendAPI(c, "/spend")
	if !got.Partial || got.Total.Dollars != 30 || got.Total.Turns != 3 || got.Total.Unpriced != 1 || got.Total.Tokens != 2_510_000 {
		t.Fatalf("mixed: partial=%v total=%+v", got.Partial, got.Total)
	}
	if !slices.Equal(got.UnpricedModels, []string{"grok-4.5"}) {
		t.Fatalf("unpriced models=%v", got.UnpricedModels)
	}
	if !slices.Equal(spendKeys(got.ByMonth), []string{"2026-08", "2026-07"}) || got.ByMonth[0].Dollars != 25 || got.ByMonth[1].Dollars != 5 {
		t.Fatalf("months=%+v", got.ByMonth)
	}
	// testServer's thread-99 has turns with no usage. They are not measured, so
	// they are not free turns either.
	if keys := spendKeys(got.BySession); slices.Contains(keys, "thread-99") || len(keys) != 2 {
		t.Fatalf("sessions=%v", keys)
	}
}

// A member must not learn another project's burn rate, also not through the
// person, session, and month rows, and also not from the cache an admin filled.
func TestSpendAPIVisibilityAndCache(t *testing.T) {
	srv := twoProjectAuthServer(t)
	rate := func(input float64) {
		t.Helper()
		if err := srv.cfg.SetModelRates(map[string]config.ModelRate{
			"claude-opus-5": {InputPerMTok: new(input), OutputPerMTok: new(25.0)},
		}); err != nil {
			t.Fatal(err)
		}
	}
	rate(5)
	turn := func(project string, n int) history.Turn {
		return usageTurn(project, "member-1", "Member", "claude-opus-5", &history.Usage{InputTokens: n})
	}
	addTurn(t, srv, "th-public", "2026-07-20T10:00:00Z", turn("public", 1_000_000))
	addTurn(t, srv, "th-secret", "2026-08-02T08:00:00Z", turn("secret", 7_000_000))
	member, admin := signIn(t, srv, "member-1", config.WebRoleMember), signIn(t, srv, "admin-1", config.WebRoleAdmin)

	// Each step says how many times the history may be read for it.
	walks := srv.history.WalkCalls()
	step := func(name string, c webClient, path string, dollars float64, projects []string, walk uint64) {
		t.Helper()
		got := getSpendAPI(c, path)
		if got.Total.Dollars != dollars || got.ByActor[0].Dollars != dollars {
			t.Fatalf("%s: total=%+v actors=%+v", name, got.Total, got.ByActor)
		}
		keys := spendKeys(got.ByProject)
		slices.Sort(keys)
		if !slices.Equal(keys, projects) || len(got.BySession) != len(projects) || len(got.ByMonth) != len(projects) {
			t.Fatalf("%s: projects=%v sessions=%v months=%v", name, keys, spendKeys(got.BySession), spendKeys(got.ByMonth))
		}
		if now := uint64(srv.history.WalkCalls()); now != uint64(walks)+walk {
			t.Fatalf("%s: read the history %d times, want %d", name, now-uint64(walks), walk)
		}
		walks = srv.history.WalkCalls()
	}
	public, both := []string{"public"}, []string{"public", "secret"}
	step("member", member, "/spend", 5, public, 1)
	step("member again", member, "/spend", 5, public, 0)
	step("admin", admin, "/spend", 40, both, 1)
	step("member after the admin", member, "/spend", 5, public, 0)
	step("scoped", member, "/projects/public/spend", 5, public, 1)
	step("scoped again", member, "/projects/public/spend", 5, public, 0)

	rate(10)
	step("new rate", member, "/spend", 10, public, 1)
	addTurn(t, srv, "th-public", "", turn("public", 1_000_000))
	step("new turn", member, "/spend", 20, public, 1)
	assertSpendCacheCurrentRev(t, srv)

	member.get("/projects/secret/spend").want(404).wantNot("th-secret")
	member.get("/spend?project=secret").want(404).wantNot("th-secret")
}

// The figures replace the whole table, so one bad figure must refuse the save.
func TestConfigAPIModelRates(t *testing.T) {
	srv, cfg, _ := testServer(t)
	c := signInOpen(t, srv)
	save := func(model string, rates any) webReply {
		t.Helper()
		return c.post("/config/model-rates", map[string]any{"rates": map[string]any{model: rates}})
	}
	save("claude-opus-5", map[string]any{"inputPerMTok": 5, "outputPerMTok": 25}).want(200)
	for _, bad := range []any{
		map[string]any{"inputPerMTok": "five dollars"},
		map[string]any{"inputPerMTok": -1},
		map[string]any{"inputPerMTok": 3, "outputPerMTok": true},
		"free",
	} {
		save("claude-opus-5", bad).want(400, "claude-opus-5")
		if r, ok := cfg.ModelRateFor("claude-opus-5"); !ok || *r.InputPerMTok != 5 || *r.OutputPerMTok != 25 {
			t.Fatalf("%v changed the stored rate: %+v %v", bad, r, ok)
		}
	}
	c.post("/config/model-rates", map[string]any{"rates": "none"}).want(400)
	lastAuditRow(t, srv, "config.settings", false)
	if _, ok := cfg.ModelRateFor("claude-opus-5"); !ok {
		t.Fatal("a rates value that is no object cleared the table")
	}
	// So does a price page that cannot be read.
	down := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(down.Close)
	srv.officialRateHTTP = down.Client()
	srv.officialRateURLs = config.OfficialRateURLs{XAI: down.URL, Anthropic: down.URL, Google: down.URL}
	c.post("/config/model-rates/official", nil).want(400)
	if _, ok := cfg.ModelRateFor("claude-opus-5"); !ok {
		t.Fatal("a failed fetch cleared the rates")
	}
	// Zero is a price; an empty row is no price.
	save("grok-4.6", map[string]any{"inputPerMTok": 0}).want(200)
	if r, ok := cfg.ModelRateFor("grok-4.6"); !ok || r.InputPerMTok == nil || *r.InputPerMTok != 0 || r.OutputPerMTok != nil {
		t.Fatalf("zero rate=%+v %v", r, ok)
	}
	save("grok-4.6", map[string]any{}).want(200)
	if n := len(cfg.ModelRatesCopy()); n != 0 {
		t.Fatalf("%d rates left after a clear", n)
	}
}
