package grokrun

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestOutageOf(t *testing.T) {
	for _, c := range []struct {
		name string
		res  Result
		want Outage
	}{
		{"claude limit", Result{Code: 1, Error: "You've hit your 5-hour limit · resets 9pm (Asia/Bangkok)"}, OutageLimit},
		{"grok deadline", Result{Code: 1, Error: "Internal error: {\n  \"message\": \"The model did not answer within 300s, the headless retry deadline.\",\n  \"error_kind\": \"retry_deadline\"\n}"}, OutageModel},
		{"grok 503", Result{Code: 1, Error: `Internal error: {"message": "API error (status 503 Service Unavailable)", "http_status": 503}`}, OutageModel},
		{"grok declined the task", Result{Code: 1, Error: `Internal error: {"message": "API error (status 403 Forbidden): permission-denied: I'm sorry, I can't help with that request.", "http_status": 403}`}, OutageNone},
		{"grok service", Result{Code: 1, Stderr: "Grok's background service was not ready within 60s and printed nothing."}, OutageAccount},
		{"grok signed out", Result{Code: 1, Stderr: "Error: Not signed in. Run `grok login` to authenticate"}, OutageAccount},
		{"agy offline", Result{Code: 1, Error: `invalid model selection (--model "gemini-helium-low" --effort ""): model gemini-helium-low is not recognized as a known model or custom model in settings`}, OutageModel},
		{"grok without the model", Result{Code: 1, Error: `Couldn't create session: Invalid params: "Cannot use this model: grok-4.7-build-fast. Available models: default, grok-4.7-low"`}, OutageModel},
		{"the reply is about an outage", Result{Code: 1, Text: "The log says API Error: 529 Overloaded.", Stderr: "exit status 1"}, OutageNone},
		{"success", Result{Stderr: "API Error: 529"}, OutageNone},
		{"timeout", Result{Code: 124, Error: "Timed out after 1m0s. API Error: 529"}, OutageNone},
		{"turns", Result{Code: 1, MaxTurnsReached: true, Stderr: "overloaded"}, OutageNone},
	} {
		if got := outageOf(c.res); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func fakeCLI(t *testing.T, name, body string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ncat >/dev/null\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// The events are what claude 2.1.358 printed against a server that answered so.
func TestClaudeOutage(t *testing.T) {
	const status = `{"type":"system","subtype":"status","status":"requesting","session_id":"s"}`
	fail := func(code, msg string) string {
		return status + "\n" + `{"type":"assistant","session_id":"s","message":{"content":[{"type":"text","text":"` + msg + `"}]}}` + "\n" +
			`{"type":"result","subtype":"success","is_error":true,"terminal_reason":"api_error","api_error_status":` + code + `,"session_id":"s","num_turns":1,"usage":{"output_tokens":0},"result":"` + msg + `"}`
	}
	tool := `{"type":"assistant","session_id":"s","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"gh pr comment"}}]}}`
	for _, c := range []struct {
		name, out string
		want      Outage
		worked    bool
	}{
		{"overloaded", fail("529", "API Error: 529 Overloaded."), OutageModel, false},
		{"signed out", fail("401", "Invalid API key · Fix external API key"), OutageAccount, false},
		{"refused", fail("null", "API Error: Connection refused (ECONNREFUSED)"), OutageAccount, false},
		{"rate limit", fail("429", "API Error: 429"), OutageLimit, false},
		{"bad request", fail("400", "API Error: 400 prompt is too long"), OutageNone, false},
		{"after a tool", tool + "\n" + fail("529", "API Error: 529 Overloaded."), OutageModel, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := Run(t.Context(), Options{
				Agent: AgentClaude, Bin: fakeCLI(t, "claude", "cat <<'EOF'\n"+c.out+"\nEOF\nexit 1\n"), Cwd: t.TempDir(), Prompt: "hi",
				OnTextDelta: func(string) {}, OnActivity: func(string) {},
			})
			if res.Outage != c.want || res.Worked != c.worked {
				t.Errorf("outage=%q worked=%v", res.Outage, res.Worked)
			}
		})
	}
}

func TestMissingCLIIsAnOutage(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "none")
	for _, stream := range []bool{false, true} {
		opt := Options{Agent: AgentGrok, Bin: missing, Cwd: t.TempDir(), Prompt: "hi"}
		if stream {
			opt.OnTextDelta = func(string) {}
		}
		if res := Run(t.Context(), opt); res.Outage != OutageAccount || res.Worked {
			t.Errorf("stream=%v outage=%q worked=%v", stream, res.Outage, res.Worked)
		}
	}
	_, err := SummarizeTitle(t.Context(), CLI{Agent: AgentGrok, Bin: missing}, "Fix login", t.TempDir(), 0)
	if !errors.Is(err, ErrUnavailable) || OutageOf(fmt.Errorf("title: %w", err)) != OutageAccount {
		t.Errorf("title: %v", err)
	}
	if OutageOf(nil) != OutageNone || OutageOf(errors.New("x")) != OutageNone {
		t.Error("another error counts as an outage")
	}
}
