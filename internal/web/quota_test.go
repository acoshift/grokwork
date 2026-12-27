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
	if len(q) != 3 {
		t.Fatalf("quotas=%+v", q)
	}
	if g := q[0]; g.Agent != "Grok" || !g.Blocked || g.BlockedUntil != "2100-01-01T00:00:00Z" || len(g.Windows) != 1 || g.Windows[0].UsedPercent != 100 {
		t.Errorf("grok=%+v", g)
	}
	if p := q[2]; p.Agent != "Claude" || p.Blocked || len(p.Projects) != 1 || p.Projects[0] != "proj" {
		t.Errorf("project account=%+v", p)
	}
}
