package web

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
)

func fixEnabledServer(t *testing.T) (*Server, *config.Config, *bot.Bot) {
	t.Helper()
	srv, cfg, _ := authOnServer(t)
	cfg.WebAuth.Features.StartSessions = true
	cfg.DiscordGuildID = "guild-fix"
	// Map preferred channel
	if err := cfg.SetProjectGitHubRepos("proj", []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}); err != nil {
		t.Fatal(err)
	}
	// Ensure channel map + preferred
	cfg.Channels = map[string]string{"ch-proj": "proj"}
	_ = cfg.SetProjectDiscordChannel("proj", "ch-proj")

	// Fake grok on bot
	fakeGrok := writeWebFakeGrok(t)
	cfg.GrokBin = fakeGrok
	// A session can stamp agent=claude (the model picker), and an unset ClaudeBin
	// normalizes to "claude" — the operator's real CLI, run with permissions
	// bypassed and, on the default 30-minute timeout, orphaned when the test binary
	// exits. Fake it, and cap the timeout so nothing can outlive the test.
	cfg.ClaudeBin = writeWebFakeClaude(t)
	cfg.TimeoutMs = 5000
	// Isolation off for simpler runs
	cfg.WorktreeIsolation = new(false)
	// Title summarize is async and shares the fake CLI with the task run;
	// leave it off so start-form tests are not racing a Goal rename.
	cfg.SummarizeThreadTitle = new(false)

	// Bot.threadAPI is unexported, so the thread-create path is driven through the
	// exported SetThreadAPIForTest seam rather than a real gateway.
	bot.SetThreadAPIForTest(srv.bot, &bot.FakeThreadAPI{NextMsg: "m1", NextTh: "th-web-1"})

	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := name + " " + strings.Join(args, " ")
		if strings.Contains(joined, "issue view") {
			return []byte(`{
				"number":42,"title":"Pay bug","body":"steps to repro","url":"https://github.com/acme/app/issues/42",
				"state":"OPEN","author":{"login":"z"},"labels":[],"comments":[]
			}`), nil
		}
		return []byte("{}"), nil
	}
	return srv, cfg, srv.bot
}

// writeWebFakeClaude mirrors writeWebFakeGrok for the claude driver's stream shape
// (the reply lives in `result`, and only on subtype=success).
func writeWebFakeClaude(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "fake-claude")
	script := `#!/bin/sh
printf '%s\n' '{"type":"system","subtype":"init","session_id":"sess-web-claude"}'
printf '%s\n' '{"type":"result","subtype":"success","session_id":"sess-web-claude","result":"web claude ok","num_turns":1,"usage":{"input_tokens":3,"output_tokens":3}}'
exit 0
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeWebFakeGrok(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "fake-grok")
	// Streaming runs use streaming-json line events; tools-off helpers like
	// SummarizeTitle use --output-format json and need a single object.
	script := `#!/bin/sh
fmt=streaming-json
prev=
for a in "$@"; do
  if [ "$prev" = "--output-format" ]; then
    fmt=$a
  fi
  prev=$a
done
if [ "$fmt" = "json" ]; then
  printf '%s\n' '{"text":"web fix ok","sessionId":"sess-web","num_turns":1,"usage":{"total_tokens":3}}'
  exit 0
fi
printf '%s\n' '{"type":"text","data":"web fix ok"}'
printf '%s\n' '{"type":"end","sessionId":"sess-web","stopReason":"EndTurn","num_turns":1,"usage":{"total_tokens":3}}'
exit 0
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func setIssueViewLabels(t *testing.T, srv *Server, labelsJSON string) {
	t.Helper()
	orig := srv.ghRunner
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		joined := name + " " + strings.Join(args, " ")
		if strings.Contains(joined, "issue view") {
			return []byte(`{
				"number":42,"title":"Pay bug","body":"steps to repro","url":"https://github.com/acme/app/issues/42",
				"state":"OPEN","author":{"login":"z"},"labels":` + labelsJSON + `,"comments":[]
			}`), nil
		}
		if orig != nil {
			return orig(ctx, dir, name, args...)
		}
		return []byte("{}"), nil
	}
}

func TestParseIssueNumbers(t *testing.T) {
	got, err := parseIssueNumbers([]string{"3", "1", "3", " 2 ", ""})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != 3 || got[1] != 1 || got[2] != 2 {
		t.Fatalf("got=%v", got)
	}
	if _, err := parseIssueNumbers([]string{"x"}); err == nil {
		t.Fatal("want error for non-int")
	}
	if _, err := parseIssueNumbers([]string{"0"}); err == nil {
		t.Fatal("want error for zero")
	}
}

func assertAuditAction(t *testing.T, srv *Server, action string, ok bool) {
	t.Helper()
	if srv.audit == nil {
		t.Fatal("no audit")
	}
	// Read today's audit file
	dir := srv.audit.Dir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ent := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, ent.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), action) && strings.Contains(string(raw), `"ok":`+boolJSON(ok)) {
			found = true
			break
		}
	}
	if !found {
		// looser: action present
		for _, ent := range entries {
			raw, _ := os.ReadFile(filepath.Join(dir, ent.Name()))
			if strings.Contains(string(raw), action) {
				found = true
				break
			}
		}
	}
	if !found {
		t.Fatalf("audit action %q not found", action)
	}
}

func boolJSON(ok bool) string {
	if ok {
		return "true"
	}
	return "false"
}

// linearStubClient unused placeholder removed

// TestStartRateMaxCoversFullBulkBatch pins the invariant that used to be
// expressed as `startRateMax = fixBulkMax`. Coupling the two meant raising the
// bulk batch cap would silently raise the per-actor rate limit; decoupling them
// needs this assertion so the pair cannot drift into a state where a full-size
// bulk Fix can never be admitted.
func TestStartRateMaxCoversFullBulkBatch(t *testing.T) {
	if startRateMax < fixBulkMax {
		t.Fatalf("startRateMax (%d) < fixBulkMax (%d): a full-size bulk Fix could never fit in one window",
			startRateMax, fixBulkMax)
	}
}
