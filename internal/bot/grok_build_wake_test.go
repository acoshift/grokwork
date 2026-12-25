package bot

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/runjournal"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const (
	wakeAgent  = "bc-00000000-0000-0000-0000-000000000001"
	secretText = "SECRET-CONTENT"
)

type cursorAPI struct {
	mu       sync.Mutex
	statuses []int // answers before the 202s
	texts    []string
	calls    int
}

func (a *cursorAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	prompt, _ := body["prompt"].(map[string]any)
	text, _ := prompt["text"].(string)
	// The API refuses a steer with any other top-level field.
	if r.Method != http.MethodPost || r.URL.Path != "/v1/agents/"+wakeAgent+"/runs" ||
		r.Header.Get("Authorization") != "Bearer test-key" ||
		len(body) != 2 || body["delivery"] != "steer" || text == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if len(a.statuses) > 0 {
		code := a.statuses[0]
		a.statuses = a.statuses[1:]
		w.WriteHeader(code)
		return
	}
	a.texts = append(a.texts, text)
	w.WriteHeader(http.StatusAccepted)
	_, _ = io.WriteString(w, `{"delivery":"queued"}`)
}

func (a *cursorAPI) got() (texts []string, calls int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.texts...), a.calls
}

// wakeBot is a bot with the hook on for alice. Its claude waits while the
// returned hold file exists, then runs script.
func wakeBot(t *testing.T, script string) (b *Bot, api *cursorAPI, hold string) {
	t.Helper()
	b, _ = testFixBot(t)
	dir := t.TempDir()
	hold = filepath.Join(dir, "hold")
	bin := filepath.Join(dir, "claude")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ncat >/dev/null\nwhile [ -e '"+hold+"' ]; do sleep 0.02; done\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(hold) })
	b.cfg.ClaudeBin = bin
	b.cfg.Model = "claude-opus-5-6"
	b.cfg.WebPublicBaseURL = "https://work.example"
	b.cfg.WebAuth = &config.WebAuthConfig{Enabled: true, MemberDiscordIDs: []string{alice.ID}}
	pc := b.cfg.Projects["app"]
	pc.AllowedUserIDs = []string{alice.ID}
	b.cfg.Projects["app"] = pc
	b.cfg.GrokBuildHook = &config.GrokBuildHookConfig{Enabled: true, APIKey: "test-key", UserIDs: []string{alice.ID}}
	api = &cursorAPI{}
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	b.wakeEndpoint = srv.URL
	b.wakeBackoff = time.Millisecond
	return b, api, hold
}

func startWoken(t *testing.T, b *Bot) string {
	t.Helper()
	res, err := b.StartWebTask(StartWebTaskOpts{Project: "app", Prompt: "Fix login " + secretText, Actor: alice})
	if err != nil {
		t.Fatal(err)
	}
	idle, err := b.SetGrokBuildWake(res.ThreadID, wakeAgent, alice.ID)
	if err != nil || idle {
		t.Fatalf("set on a running session: idle=%v err=%v", idle, err)
	}
	return res.ThreadID
}

func waitWakes(t *testing.T, b *Bot, id string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); b.threadBusy(id); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the session never went idle")
		}
	}
	b.drainWG.Wait()
}

func claudeSays(result string) string {
	raw, _ := json.Marshal(map[string]any{"type": "result", "subtype": "success", "session_id": "s", "result": result, "num_turns": 1})
	return "cat <<'EOF'\n" + string(raw) + "\nEOF\n"
}

func TestGrokBuildWakeOnCompleteAndIdle(t *testing.T) {
	for _, tc := range []struct {
		name, script, result string
		label                string
	}{
		{"complete", claudeSays("Done " + secretText + "\n\nSESSION_DONE:"), "completed", sessionstore.LabelDone},
		{"waiting for the next step", claudeSays("Which one? " + secretText), "completed", ""},
		{"failed", "echo " + secretText + " >&2\nexit 1\n", "failed", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, api, hold := wakeBot(t, tc.script)
			id := startWoken(t, b)
			if texts, _ := api.got(); len(texts) != 0 {
				t.Fatalf("woken while running: %q", texts)
			}
			_ = os.Remove(hold)
			waitWakes(t, b, id)
			texts, _ := api.got()
			if len(texts) != 1 {
				t.Fatalf("wakes=%q want one", texts)
			}
			e, _ := b.sessions.Get(id)
			if tc.label != "" && e.EffectiveLabel() != tc.label {
				t.Fatalf("label=%q want %q", e.EffectiveLabel(), tc.label)
			}
			if tc.label == "" && sessionstore.IsTerminalLabel(e.EffectiveLabel()) {
				t.Fatalf("label=%q want a live one", e.EffectiveLabel())
			}
			for _, want := range []string{
				"Session: " + id + "\n", "Project: app\n", "Result: " + tc.result + "\n",
				"Label: " + e.EffectiveLabel() + "\n", "Link: https://work.example/sessions/" + id,
			} {
				if !strings.Contains(texts[0], want) {
					t.Errorf("missing %q in %q", want, texts[0])
				}
			}
			if strings.Contains(texts[0], secretText) {
				t.Errorf("session content leaked: %q", texts[0])
			}
		})
	}
}

func TestGrokBuildWakeOncePerIdle(t *testing.T) {
	b, api, hold := wakeBot(t, claudeSays("ok"))
	id := startWoken(t, b)
	follow := func(want FixStartStatus) {
		t.Helper()
		res, err := b.StartContinue(ContinueOpts{ThreadID: id, Project: "app", Prompt: "next", Actor: alice})
		if err != nil || res.Status != want {
			t.Fatalf("continue: %+v %v", res, err)
		}
	}
	follow(FixStatusQueued)
	follow(FixStatusQueued)
	_ = os.Remove(hold)
	waitWakes(t, b, id)
	if texts, _ := api.got(); len(texts) != 1 {
		t.Fatalf("three runs, one idle: wakes=%d", len(texts))
	}
	// The hook outlives the run, so the continued session wakes the agent again.
	follow(FixStatusStarted)
	waitWakes(t, b, id)
	if texts, _ := api.got(); len(texts) != 2 {
		t.Fatalf("second idle: wakes=%d", len(texts))
	}
	if idle, err := b.SetGrokBuildWake(id, "", alice.ID); err != nil || !idle {
		t.Fatalf("clear: idle=%v err=%v", idle, err)
	}
	follow(FixStatusStarted)
	waitWakes(t, b, id)
	if texts, _ := api.got(); len(texts) != 2 {
		t.Fatalf("woken after clearing: wakes=%d", len(texts))
	}
}

func TestGrokBuildWakeUserStop(t *testing.T) {
	b, api, _ := wakeBot(t, claudeSays("ok"))
	id := startWoken(t, b)
	if msg, ok := b.CancelRun(id, "alice"); !ok {
		t.Fatal(msg)
	}
	waitWakes(t, b, id)
	texts, _ := api.got()
	if len(texts) != 1 || !strings.Contains(texts[0], "Result: stopped\n") || strings.Contains(texts[0], "session_continue") {
		t.Fatalf("wakes=%q", texts)
	}
}

// A stop can be cut off by a restart; the agent still hears about it.
func TestGrokBuildWakeStopBeforeRestart(t *testing.T) {
	b, api, _ := wakeBot(t, claudeSays("ok"))
	if err := b.sessions.Set("w_1", sessionstore.Entry{Project: "app", WakeAgentID: wakeAgent, WakeActorID: alice.ID}); err != nil {
		t.Fatal(err)
	}
	j := runjournal.Journal{ThreadID: "w_1", Host: b.hostname, Active: &runjournal.TaskRecord{
		ID: "a", Status: runjournal.StatusCancelling, Project: "app", Prompt: "x", Attempt: 1,
	}}
	if err := b.Runs().Save(&j); err != nil {
		t.Fatal(err)
	}
	b.recoverOne(t.Context(), j)
	b.drainWG.Wait()
	if texts, _ := api.got(); len(texts) != 1 || !strings.Contains(texts[0], "Result: stopped\n") {
		t.Fatalf("wakes=%q", texts)
	}
}

func TestGrokBuildWakeNeedsHookAndAccess(t *testing.T) {
	for name, revoke := range map[string]func(*config.Config){
		"default off":     func(c *config.Config) { c.GrokBuildHook = nil },
		"disabled":        func(c *config.Config) { c.GrokBuildHook.Enabled = false },
		"no key":          func(c *config.Config) { c.GrokBuildHook.APIKey = "" },
		"user not listed": func(c *config.Config) { c.GrokBuildHook.UserIDs = []string{"999"} },
		"left the project": func(c *config.Config) {
			pc := c.Projects["app"]
			pc.AllowedUserIDs = []string{"999"}
			c.Projects["app"] = pc
		},
		"role lowered": func(c *config.Config) {
			c.WebAuth.MemberDiscordIDs, c.WebAuth.ViewerDiscordIDs = nil, []string{alice.ID}
			pc := c.Projects["app"]
			pc.AllowedUserIDs = nil
			c.Projects["app"] = pc
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GROK_WORK_CURSOR_API_KEY", "")
			b, api, _ := wakeBot(t, "")
			if err := b.sessions.Set("w_1", sessionstore.Entry{Project: "app", WakeAgentID: wakeAgent, WakeActorID: alice.ID}); err != nil {
				t.Fatal(err)
			}
			revoke(b.cfg)
			b.sessionIdle("w_1", outcomeOK)
			b.drainWG.Wait()
			if _, calls := api.got(); calls != 0 {
				t.Fatalf("calls=%d", calls)
			}
		})
	}
}

func TestGrokBuildWakeRetriesOnlyUndelivered(t *testing.T) {
	for _, tc := range []struct {
		name         string
		statuses     []int
		texts, calls int
	}{
		{"rate limited", []int{429, 429}, 1, 3},
		{"always rate limited", []int{429, 429, 429, 429, 429}, 0, wakeAttempts},
		{"server error may have delivered", []int{500}, 0, 1},
		{"refused", []int{403}, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, api, _ := wakeBot(t, "")
			api.statuses = tc.statuses
			if err := b.sessions.Set("w_1", sessionstore.Entry{Project: "app", WakeAgentID: wakeAgent, WakeActorID: alice.ID}); err != nil {
				t.Fatal(err)
			}
			b.sessionIdle("w_1", outcomeOK)
			b.drainWG.Wait()
			if texts, calls := api.got(); len(texts) != tc.texts || calls != tc.calls {
				t.Fatalf("texts=%d calls=%d", len(texts), calls)
			}
		})
	}
}
