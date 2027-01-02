package bot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/grokrun"
)

func TestRunRecordsQuotaOfItsAccount(t *testing.T) {
	b, _ := testBotWithData(t)
	bin := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(bin, []byte(`#!/bin/sh
cat >/dev/null
printf '%s\n' '{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","unifiedWindows":{"seven_day":{"utilization":0.42,"resetsAt":4102444800}}}}'
`+claudeOK), 0o755); err != nil {
		t.Fatal(err)
	}
	b.cfg.ClaudeBin, b.cfg.Model = bin, "claude-opus-5-6-high"
	run := func() {
		t.Helper()
		if _, err := b.StartWebTask(StartWebTaskOpts{Project: "app", Prompt: "Fix login", Title: "Login", Actor: Actor{ID: "u1"}}); err != nil {
			t.Fatal(err)
		}
		WaitIdleForTest(b, 10*time.Second)
	}
	run()
	if w := b.AccountQuota("claude", time.Now()).Fullest(); w.Name != "seven_day" || w.UsedPercent != 42 {
		t.Fatalf("host account: %+v", w)
	}

	pc := b.cfg.Projects["app"]
	pc.ClaudeToken = "sk-ant-oat01-SECRET"
	b.cfg.Projects["app"] = pc
	account := b.cfg.QuotaAccount("app", grokrun.AgentClaude)
	if account == "claude" || strings.Contains(account, "SECRET") {
		t.Fatalf("account=%q", account)
	}
	if b.AccountQuota(account, time.Now()).Known() {
		t.Fatal("the project's account has the host's reading")
	}
	run()
	if !b.AccountQuota(account, time.Now()).Known() {
		t.Fatal("the run did not record the project's account")
	}
}

func TestPollGrokQuota(t *testing.T) {
	b, _ := testBotWithData(t)
	b.cfg.GrokBin = filepath.Join(t.TempDir(), "grok")
	write := func(script string) {
		t.Helper()
		if err := os.WriteFile(b.cfg.GrokBin, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(`echo '{"status":"ok","period":"weekly","usedPercent":81.8,"resetsAt":"2100-01-01T00:00:00Z"}'`)
	b.pollGrokQuota(t.Context())
	// A failed poll says nothing new, so the last reading stays.
	write("exit 1")
	b.pollGrokQuota(t.Context())
	if w := b.AccountQuota("grok", time.Now()).Fullest(); w.UsedPercent != 81.8 {
		t.Fatalf("window=%+v", w)
	}
}

func TestPollClaudeQuota(t *testing.T) {
	b, _ := testBotWithData(t)
	b.cfg.ClaudeBin = filepath.Join(t.TempDir(), "claude")
	script := `#!/bin/sh
cat >/dev/null
echo '{"type":"control_response","response":{"response":{"rate_limits":{"seven_day":{"utilization":49,"resets_at":"2100-01-01T00:00:00+00:00"}}}}}'
`
	if err := os.WriteFile(b.cfg.ClaudeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	b.pollClaudeQuota(t.Context())
	if w := b.AccountQuota("claude", time.Now()).Fullest(); w.Name != "seven_day" || w.UsedPercent != 49 {
		t.Fatalf("window=%+v", w)
	}
}

func TestRefreshProjectQuotas(t *testing.T) {
	b, _ := testBotWithData(t)
	dir := t.TempDir()
	b.cfg.ClaudeBin = filepath.Join(dir, "claude")
	calls := filepath.Join(dir, "calls")
	if err := os.WriteFile(b.cfg.ClaudeBin, []byte(`#!/bin/sh
cat >/dev/null
echo "$CLAUDE_CODE_OAUTH_TOKEN $*" >>'`+calls+`'
printf '%s\n' '{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","unifiedWindows":{"seven_day":{"utilization":0.07,"resetsAt":4102444800}}}}'
`+claudeOK), 0o755); err != nil {
		t.Fatal(err)
	}
	b.RefreshProjectQuotas() // no project has an account of its own
	pc := b.cfg.Projects["app"]
	pc.ClaudeToken = "sk-ant-oat01-SECRET"
	b.cfg.Projects["app"] = pc
	account := b.cfg.QuotaAccount("app", grokrun.AgentClaude)

	b.RefreshProjectQuotas()
	b.RefreshProjectQuotas() // one is on its way
	for end := time.Now().Add(10 * time.Second); b.ProjectQuotaRev() == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no answer")
		}
	}
	if w := b.AccountQuota(account, time.Now()).Fullest(); w.Name != "seven_day" || w.UsedPercent < 6.9 || w.UsedPercent > 7.1 {
		t.Fatalf("window=%+v", w)
	}
	if b.AccountQuota("claude", time.Now()).Known() {
		t.Fatal("recorded for the host's account")
	}
	b.RefreshProjectQuotas() // known now
	time.Sleep(50 * time.Millisecond)
	got, err := os.ReadFile(calls)
	if err != nil || strings.Count(string(got), "\n") != 1 || !strings.HasPrefix(string(got), pc.ClaudeToken+" ") || !strings.Contains(string(got), "haiku") {
		t.Fatalf("calls=%q err=%v", got, err)
	}

	now := time.Now()
	if b.projectQuotaDue(account, now.Add(projectQuotaMaxAge-time.Minute)) {
		t.Fatal("asked again although the reading is new")
	}
	if !b.projectQuotaDue(account, now.Add(projectQuotaMaxAge+time.Minute)) || b.projectQuotaDue(account, now.Add(projectQuotaMaxAge+2*time.Minute)) {
		t.Fatal("an old reading is asked for once")
	}
}
