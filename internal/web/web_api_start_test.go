package web

import (
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// startServer is fixEnabledServer with a thread API that counts new threads.
func startServer(t *testing.T) (*Server, *config.Config, *bot.FakeThreadAPI) {
	t.Helper()
	srv, cfg, b := fixEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	threads := &bot.FakeThreadAPI{NextMsg: "m1", NextTh: "th-web-1"}
	bot.SetThreadAPIForTest(b, threads)
	return srv, cfg, threads
}

func webAPIFiles(files map[string][]byte) []map[string]any {
	var out []map[string]any
	for name, data := range files {
		out = append(out, map[string]any{
			"name": name, "encoding": "base64", "content": base64.StdEncoding.EncodeToString(data),
		})
	}
	return out
}

func TestWebAPIStartStampsTheSession(t *testing.T) {
	srv, _, _ := startServer(t)
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	got := c.post(t, "/projects/proj/sessions", map[string]any{
		"title": "Look at the widget", "prompt": "why is the widget slow", "mode": "investigate",
	}).want(t, http.StatusOK)
	if got.str("sessionId") != "th-web-1" || got.body["created"] != true {
		t.Fatalf("body=%s", got.raw)
	}
	e := mustEntry(t, srv, "th-web-1")
	if e.Origin != "web" || e.CreatedBy != "member-1" || e.OwnerID != "member-1" {
		t.Fatalf("entry=%+v", e)
	}
	ev := wantAuditRow(t, c, audit.ActionSessionStart, true)
	if ev.Detail["mode"] != "investigate" || ev.Detail["threadId"] != "th-web-1" || ev.Detail["project"] != "proj" {
		t.Fatalf("detail=%v", ev.Detail)
	}
}

func TestWebAPIStartWithoutDiscord(t *testing.T) {
	srv, _, _ := startServer(t)
	bot.SetThreadAPIForTest(srv.bot, nil)
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	got := c.post(t, "/projects/proj/sessions", map[string]any{"prompt": "look into the flake"}).want(t, http.StatusOK)
	if !strings.HasPrefix(got.str("sessionId"), "w_") {
		t.Fatalf("body=%s", got.raw)
	}
	got = c.post(t, "/projects/proj/cases", map[string]any{"title": "Rate limit header missing"}).want(t, http.StatusOK)
	e := mustEntry(t, srv, got.str("sessionId"))
	if !strings.HasPrefix(got.str("sessionId"), "w_") || e.Mode != "case" || e.Phase != sessionstore.PhaseIntake ||
		!strings.HasPrefix(e.WorktreeBranch, "grok/web/") {
		t.Fatalf("entry=%+v", e)
	}
}

// A refused start makes no session and no Discord thread.
func TestWebAPIStartRefusals(t *testing.T) {
	investigator := func(t *testing.T, cfg *config.Config) {
		if err := cfg.SetProjectCapabilityByUser("proj", "member-1", "investigator"); err != nil {
			t.Fatal(err)
		}
	}
	builder := func(t *testing.T, cfg *config.Config) {
		if err := cfg.SetProjectCapabilityByUser("proj", "member-1", "builder"); err != nil {
			t.Fatal(err)
		}
	}
	draftOnly := func(_ *testing.T, cfg *config.Config) {
		pc := cfg.Projects["proj"]
		pc.CapabilityTemplates = map[string]config.Capabilities{"support-view": {DraftCustomerReply: true}}
		pc.CapabilityByUser = map[string]string{"member-1": "support-view"}
		cfg.Projects["proj"] = pc
	}
	const sessions, cases = "/projects/proj/sessions", "/projects/proj/cases"
	for _, tc := range []struct {
		name    string
		setup   func(*testing.T, *config.Config)
		path    string
		body    map[string]any
		code    int
		message string
	}{
		{"empty prompt", nil, sessions, map[string]any{"prompt": "   "}, 400, "prompt is required"},
		{"empty case title", nil, cases, map[string]any{"title": "  ", "severity": "high"}, 400, "title is required"},
		{"investigator fix", investigator, sessions, map[string]any{"prompt": "ship it", "mode": "fix"}, 400, "githubWrites"},
		{"investigator default mode", investigator, sessions, map[string]any{"prompt": "ship it"}, 400, "githubWrites"},
		{"investigator plan", investigator, sessions, map[string]any{"prompt": "plan it", "mode": "plan"}, 400, "githubWrites"},
		{"investigator operate", investigator, sessions, map[string]any{"prompt": "run it", "mode": "operate"}, 400, "githubWrites"},
		{"investigator model", investigator, sessions, map[string]any{"prompt": "look", "mode": "investigate", "model": "claude-opus-5-high"}, 400, "ship-class"},
		{"unknown model", builder, sessions, map[string]any{"prompt": "ship it", "model": "gpt-9"}, 400, "gpt-9"},
		{"case without a case capability", draftOnly, cases, map[string]any{"title": "Checkout 500s"}, 403, "forbidden"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, cfg, threads := startServer(t)
			if tc.setup != nil {
				tc.setup(t, cfg)
			}
			before := srv.sessions.Count()
			c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
			c.post(t, tc.path, tc.body).refused(t, tc.code, tc.message)
			if srv.sessions.Count() != before || threads.StartCount() != 0 {
				t.Fatalf("sessions %d -> %d, threads=%d", before, srv.sessions.Count(), threads.StartCount())
			}
			if !strings.HasPrefix(tc.name, "empty") {
				wantAuditRow(t, c, audit.ActionSessionStart, false)
			}
		})
	}
	t.Run("investigator investigates", func(t *testing.T) {
		srv, cfg, _ := startServer(t)
		investigator(t, cfg)
		c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
		c.post(t, sessions, map[string]any{"prompt": "look", "mode": "investigate"}).want(t, http.StatusOK)
	})
}

// The agent follows the model: a session id is not portable between the CLIs.
func TestWebAPIStartModelIsStamped(t *testing.T) {
	srv, cfg, _ := startServer(t)
	if err := cfg.SetProjectCapabilityByUser("proj", "member-1", "builder"); err != nil {
		t.Fatal(err)
	}
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	c.post(t, "/projects/proj/sessions", map[string]any{"prompt": "ship it", "model": "claude-opus-5-high"}).want(t, http.StatusOK)
	if e := mustEntry(t, srv, "th-web-1"); e.Agent != "claude" || e.Model != "claude-opus-5-high" {
		t.Fatalf("agent=%q model=%q", e.Agent, e.Model)
	}
}

func TestWebAPIModelsAreForBuildersAndEnabledOnly(t *testing.T) {
	srv, cfg, _ := startServer(t)
	if err := cfg.AddProjectAllowedUser("proj", "member-2"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectCapabilityByUser("proj", "member-1", "builder"); err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetProjectCapabilityByUser("proj", "member-2", "investigator"); err != nil {
		t.Fatal(err)
	}
	setAgentSettingsKeepBins(t, cfg, config.AgentSettings{Model: "grok-4.6-high", ReviewModel: "claude-opus-5-high"})
	offered := func(actor string) ([]string, webAPIReply) {
		got := webAPIAs(t, srv, actor, config.WebRoleMember).get(t, "/projects/proj/models").want(t, http.StatusOK)
		var names []string
		for _, g := range got.rows("groups") {
			names = append(names, jsonStrings(jsonRows(g["models"]), "value")...)
		}
		return names, got
	}
	const off, on = "claude-opus-5-high", "claude-haiku-4-5-high"
	names, got := offered("member-1")
	if !slices.Contains(names, off) || !slices.Contains(names, on) {
		t.Fatalf("models=%v", names)
	}
	defaults, _ := got.body["defaults"].(map[string]any)
	review, _ := defaults["review"].(map[string]any)
	if label, _ := review["label"].(string); !strings.Contains(label, "claude-opus-5-high") {
		t.Fatalf("defaults=%v", defaults)
	}
	limits := grokrun.AgentGrok.Limitations()
	if limits == "" || !strings.Contains(got.raw, limits) {
		t.Fatalf("grok limits are missing: %s", got.raw)
	}
	if names, _ := offered("member-2"); len(names) != 0 {
		t.Fatalf("an investigator is offered %v", names)
	}
	if err := cfg.SetDisabledModels([]string{off}); err != nil {
		t.Fatal(err)
	}
	if names, _ := offered("member-1"); slices.Contains(names, off) || !slices.Contains(names, on) {
		t.Fatalf("models=%v", names)
	}
	// The limits are about MCP, which this project always gives to grok.
	if err := cfg.SetProjectAgentMCPAlways("proj", true); err != nil {
		t.Fatal(err)
	}
	if _, got := offered("member-1"); strings.Contains(got.raw, limits) {
		t.Fatal("grok limits are shown on a project without them")
	}
}

func TestWebAPICaseIntake(t *testing.T) {
	srv, cfg, threads := startServer(t)
	// Support work: an investigator may file a case without ship capabilities.
	if err := cfg.SetProjectSafeTeam("proj", true, "investigator", ""); err != nil {
		t.Fatal(err)
	}
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	got := c.post(t, "/projects/proj/cases", map[string]any{
		"title": "Checkout 500s for EU Visa cards", "severity": "critical", "customerRef": "ZD-4821",
	}).want(t, http.StatusOK)
	if got.str("caseKey") != "PROJ-1" || got.str("phase") != sessionstore.PhaseIntake {
		t.Fatalf("body=%s", got.raw)
	}
	bot.WaitIdleForTest(srv.bot, 5*time.Second)
	e := mustEntry(t, srv, "th-web-1")
	if e.Mode != "case" || e.Phase != sessionstore.PhaseIntake || e.Severity != "critical" ||
		e.CustomerTitle != "Checkout 500s for EU Visa cards" || e.CustomerRef != "ZD-4821" ||
		e.ReporterID != "member-1" || e.OwnerID != "member-1" || e.IntakeSource != "web" || e.Origin != "web" ||
		e.Goal != "Checkout 500s for EU Visa cards" || e.Label != "open" || e.CaseKey != "PROJ-1" {
		t.Fatalf("entry=%+v", e)
	}
	// Filing runs no agent.
	if e.SessionID != "" {
		t.Fatalf("intake ran an agent: %q", e.SessionID)
	}
	if len(threads.Sends) != 1 || !strings.Contains(threads.Sends[0], "**Case**") ||
		!strings.Contains(threads.Sends[0], "Checkout 500s for EU Visa cards") {
		t.Fatalf("starter=%v", threads.Sends)
	}
	if ev := wantAuditRow(t, c, audit.ActionSessionStart, true); ev.Detail["investigate"] != false {
		t.Fatalf("detail=%v", ev.Detail)
	}
}

func TestWebAPICaseWithSomethingToReadIsInvestigated(t *testing.T) {
	for name, body := range map[string]map[string]any{
		"notes": {"title": "Webhook retries duplicated", "notes": "Retries fire twice for one order"},
		"files": {"title": "Error screen", "attachments": webAPIFiles(map[string][]byte{"a.png": testPNG})},
	} {
		t.Run(name, func(t *testing.T) {
			srv, cfg, _ := startServer(t)
			if err := cfg.SetProjectCaseKey("proj", "shop"); err != nil {
				t.Fatal(err)
			}
			c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
			c.post(t, "/projects/proj/cases", body).want(t, http.StatusOK)
			if e := mustEntry(t, srv, "th-web-1"); e.Mode != "case" || e.Phase != sessionstore.PhaseInvestigate || e.CaseKey != "SHOP-1" {
				t.Fatalf("mode=%q phase=%q key=%q", e.Mode, e.Phase, e.CaseKey)
			}
			if ev := wantAuditRow(t, c, audit.ActionSessionStart, true); ev.Detail["investigate"] != true {
				t.Fatalf("detail=%v", ev.Detail)
			}
		})
	}
}

// Any file type is taken, and the staged copy is gone once the run has it.
func TestWebAPIAttachmentsLeaveNothingStaged(t *testing.T) {
	srv, _, _ := startServer(t)
	seedOwned(t, srv, "att-th", "member-1", "M")
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	files := webAPIFiles(map[string][]byte{"shot.png": testPNG, "spec.pdf": testPDF, "notes.txt": []byte("plain")})
	for path, body := range map[string]map[string]any{
		"/projects/proj/sessions":   {"prompt": "see files", "attachments": files},
		"/projects/proj/cases":      {"title": "see files", "attachments": files},
		"/sessions/att-th/continue": {"prompt": "see files", "attachments": files},
	} {
		c.post(t, path, body).want(t, http.StatusOK)
		bot.WaitIdleForTest(srv.bot, 5*time.Second)
		if left, _ := os.ReadDir(filepath.Join(srv.cfg.DataDir, "attachments", "web")); len(left) != 0 {
			t.Fatalf("%s left %d staged files", path, len(left))
		}
	}
}

func TestWebAPIContinueAsFixChangesTheMode(t *testing.T) {
	for _, tc := range []struct {
		template, mode string
		code           int
	}{
		{"builder", bot.ModeFix, http.StatusOK},
		{"investigator", bot.ModeInvestigate, http.StatusBadRequest},
	} {
		t.Run(tc.template, func(t *testing.T) {
			srv, cfg, _ := startServer(t)
			if err := cfg.SetProjectCapabilityByUser("proj", "member-1", tc.template); err != nil {
				t.Fatal(err)
			}
			seedInvestigateSession(t, srv, "inv-th", "member-1")
			c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
			c.post(t, "/sessions/inv-th/continue", map[string]any{"prompt": "fix it", "intent": "fix"}).want(t, tc.code)
			if e := mustEntry(t, srv, "inv-th"); e.Mode != tc.mode {
				t.Fatalf("mode=%q want %q", e.Mode, tc.mode)
			}
			if ev := wantAuditRow(t, c, audit.ActionSessionStart, tc.code == http.StatusOK); ev.Detail["kind"] != "start_fix" {
				t.Fatalf("detail=%v", ev.Detail)
			}
		})
	}
}
