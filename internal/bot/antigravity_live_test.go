package bot

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/agentmcp"
	"github.com/acoshift/grokwork/internal/grokrun"
)

// runMCPForTest serves the grokwork MCP server when a CLI starts the test binary the
// way it starts grokwork. TestMain calls it.
func runMCPForTest() bool {
	if len(os.Args) < 2 || os.Args[1] != "agent-mcp-stdio" {
		return false
	}
	sock, token := os.Getenv(grokrun.AgentSockEnv), os.Getenv(grokrun.AgentTokenEnv)
	err := agentmcp.RunStdioDefaultList(context.Background(),
		func(ctx context.Context, token, name string, args map[string]any) (any, error) {
			return agentmcp.ClientCall(ctx, sock, token, name, args)
		},
		func(ctx context.Context, token string) []agentmcp.ToolDef {
			defs, err := agentmcp.ClientListTools(ctx, sock, token)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
			}
			return defs
		}, token)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	return true
}

// TestAntigravityLiveSession runs a session on the installed agy with a fake Gemini
// API, through grokwork's own MCP server. Like the tests of the same name in
// internal/grokrun it is off by default: set GROKWORK_TEST_AGY=1.
func TestAntigravityLiveSession(t *testing.T) {
	if os.Getenv("GROKWORK_TEST_AGY") == "" {
		t.Skip("set GROKWORK_TEST_AGY=1 to run the installed agy")
	}
	var bin string
	for dir := range strings.SplitSeq(os.Getenv("PATH"), string(os.PathListSeparator)) {
		p := filepath.Join(dir, "agy")
		// TestMain puts a stand-in for agy first on PATH.
		if st, err := os.Stat(p); err == nil && !st.IsDir() && !strings.Contains(dir, "gw-poison-bin-") {
			bin = p
			break
		}
	}
	if bin == "" {
		t.Skip("agy is not installed")
	}

	var mu sync.Mutex
	var bodies []string
	call := ""
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		bodies = append(bodies, string(raw))
		n, name := len(bodies), call
		mu.Unlock()
		part := map[string]any{"text": "All done."}
		if n%2 == 1 {
			part = map[string]any{"functionCall": map[string]any{"name": name, "args": map[string]any{"query": "needle", "toolSummary": "x"}}}
		}
		out, _ := json.Marshal(map[string]any{
			"candidates":    []any{map[string]any{"index": 0, "finishReason": "STOP", "content": map[string]any{"role": "model", "parts": []any{part}}}},
			"usageMetadata": map[string]any{"promptTokenCount": 10, "candidatesTokenCount": 2, "totalTokenCount": 12},
		})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\r\n\r\n", out)
	}))
	t.Cleanup(api.Close)

	home := t.TempDir()
	settings := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(`{"modelProvider":"gemini"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("GEMINI_API_KEY", "dummy")
	t.Setenv("GOOGLE_GEMINI_BASE_URL", api.URL)

	b, proj := testFixBot(t)
	b.cfg.AgyBin, b.cfg.Model, b.cfg.TimeoutMs = bin, "gemini-4-hydrogen-medium", 60_000
	if err := os.WriteFile(filepath.Join(proj, "code.go"), []byte("package p // needle here\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", proj).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := b.ensureAgentPlaneForTest(); err != nil {
		t.Fatal(err)
	}

	run := func(id, mode, tool string) (string, string) {
		t.Helper()
		mu.Lock()
		bodies, call = nil, tool
		mu.Unlock()
		if id == "" {
			id = geminiTask(t, b, mode)
		} else if _, err := b.StartTask(StartTaskOpts{ThreadID: id, Proj: projectRef{Name: "app", Cwd: proj}, Prompt: "again", Actor: Actor{ID: "u1"}}); err != nil {
			t.Fatal(err)
		}
		WaitIdleForTest(b, 60*time.Second)
		th, err := b.history.Get(id)
		if err != nil || len(th.Turns) == 0 {
			t.Fatalf("turns=%+v err=%v", th.Turns, err)
		}
		if turn := th.Turns[len(th.Turns)-1]; turn.Status != "done" || strings.TrimSpace(turn.Response) != "All done." {
			t.Fatalf("turn=%+v", turn)
		}
		mu.Lock()
		defer mu.Unlock()
		return id, bodies[len(bodies)-1]
	}

	id, body := run("", ModeExplain, "mcp_grokwork_repo_search")
	if !strings.Contains(body, "package p // needle here") {
		t.Errorf("explain could not search the repository: %s", body)
	}
	if strings.Contains(body, "mcp_grokwork_session_get") || strings.Contains(body, `"run_command"`) || strings.Contains(body, `"write_file"`) {
		t.Error("explain is offered more than reading files")
	}
	// The second run has a new token, and the first one no longer works.
	if _, body := run(id, "", "mcp_grokwork_repo_search"); strings.Count(body, "package p // needle here") != 2 {
		t.Error("the follow-up lost the conversation or its MCP server")
	}
	if _, body := run("", ModeFix, "mcp_grokwork_repo_open"); !strings.Contains(body, "mcp_grokwork_session_done") {
		t.Error("a fix run is not offered the session tools")
	}
	if e, _ := b.sessions.Get(id); e.Agent != "antigravity" || e.SessionID == "" {
		t.Errorf("entry agent=%q session=%q", e.Agent, e.SessionID)
	}
}
