package web

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/quota"
)

func TestConfigGetQuotas(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	admin := mintUserAPIAdminToken(t, f.srv)
	if err := f.cfg.SetProjectClaudeToken("proj", "sk-ant-oat01-SECRET", false); err != nil {
		t.Fatal(err)
	}
	f.cfg.ClaudeBin = writeWebFakeClaude(t) // opening the settings asks that account
	reset := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)
	bot.RecordQuotaForTest(f.srv.bot, "grok", "", quota.Update{Windows: []quota.Window{{Name: "weekly", UsedPercent: 100, ResetsAt: reset}}})

	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config", admin, "", "")
	if strings.Contains(w.Body.String(), "SECRET") {
		t.Fatal("the token is in the answer")
	}
	var out struct {
		Quotas []struct {
			Account, Agent, BlockedUntil string
			Projects                     []string
			Blocked                      bool
			Windows                      []struct {
				Name        string
				UsedPercent float64
			}
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	q := out.Quotas
	// agy is on PATH and its models can be picked, so Gemini is there without a setting.
	if len(q) != 4 || q[2].Agent != "Gemini" {
		t.Fatalf("quotas=%+v", q)
	}
	if g := q[0]; g.Agent != "Grok" || !g.Blocked || g.BlockedUntil != "2100-01-01T00:00:00Z" || len(g.Windows) != 1 || g.Windows[0].UsedPercent != 100 {
		t.Errorf("grok=%+v", g)
	}
	if p := q[3]; p.Agent != "Claude" || p.Blocked || len(p.Projects) != 1 || p.Projects[0] != "proj" {
		t.Errorf("project account=%+v", p)
	}
	for end := time.Now().Add(10 * time.Second); f.srv.bot.ProjectQuotaRev() == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the project's account was not asked")
		}
	}
}

func TestConfigAgentAuto(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	admin := mintUserAPIAdminToken(t, f.srv)
	if code, _ := configAPI(t, f, admin, "agent", `{"model":"auto"}`); code < 400 {
		t.Fatalf("saved Auto without a standard model: %d", code)
	}
	if code, out := configAPI(t, f, admin, "agent", `{"model":"auto","autoStandard":["claude-opus-5-6-high","grok-4.7-high"],"autoMaxUsedPercent":70}`); code != http.StatusOK {
		t.Fatalf("code=%d out=%v", code, out)
	}
	// Omitted keys stay as they are.
	if code, out := configAPI(t, f, admin, "agent", `{"autoLight":["claude-haiku-5-5-high"]}`); code != http.StatusOK {
		t.Fatalf("code=%d out=%v", code, out)
	}
	w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config", admin, "", "")
	var out struct {
		Model     string
		AutoModel struct {
			Light, Standard []string
			MaxUsedPercent  int
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if a := out.AutoModel; out.Model != "auto" || len(a.Light) != 1 || len(a.Standard) != 2 || a.MaxUsedPercent != 70 {
		t.Fatalf("config=%+v", out)
	}
	if !f.srv.errorInvestigateOnGrok("proj", "") {
		t.Error("Auto can choose Grok, and the page does not say so")
	}
	if err := f.cfg.AddProjectAllowedUser("proj", "member-1"); err != nil {
		t.Fatal(err)
	}
	if err := f.cfg.SetProjectCapabilityByUser("proj", "member-1", "builder"); err != nil {
		t.Fatal(err)
	}
	p := f.srv.modelPickerFor("proj", "member-1")
	if p.Task.Label != "Auto" || p.Task.Limits == "" || p.Review.Label != "claude-opus-5-6-high" {
		t.Errorf("defaults: task=%+v review=%+v", p.Task, p.Review)
	}
}

func TestConfigAgentBackups(t *testing.T) {
	f := newAuthFixture(t, nil)
	enableUserAPI(t, f.cfg)
	admin := mintUserAPIAdminToken(t, f.srv)
	get := func() (out struct {
		ReviewBackupModels, SummarizeBackupModels, AskBackupModels []string
		Quotas                                                     []struct {
			Agent string
			Down  bool
		}
	}) {
		t.Helper()
		w := userAPIReq(t, f.srv, http.MethodGet, "/api/user/v1/config", admin, "", "")
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if code, out := configAPI(t, f, admin, "agent", `{"reviewBackupModels":["grok-4.7-high","gemini-helium-low"],"summarizeBackupModels":["claude-haiku-5-5-high"]}`); code != http.StatusOK {
		t.Fatalf("code=%d out=%v", code, out)
	}
	// An omitted list stays, and an empty one is cleared.
	if code, out := configAPI(t, f, admin, "agent", `{"summarizeBackupModels":[]}`); code != http.StatusOK {
		t.Fatalf("code=%d out=%v", code, out)
	}
	if c := get(); len(c.ReviewBackupModels) != 2 || c.SummarizeBackupModels == nil || len(c.SummarizeBackupModels) != 0 || c.AskBackupModels == nil {
		t.Errorf("config=%+v", c)
	}
	if code, _ := configAPI(t, f, admin, "agent", `{"askBackupModels":["nope"]}`); code < 400 {
		t.Errorf("an unknown model was saved: %d", code)
	}
	bot.MarkDownForTest(f.srv.bot, "claude")
	for _, q := range get().Quotas {
		if q.Down != (q.Agent == "Claude") {
			t.Errorf("%s down=%v", q.Agent, q.Down)
		}
	}
}
