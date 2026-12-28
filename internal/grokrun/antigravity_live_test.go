package grokrun

import (
	"bufio"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests run the installed agy against a fake Gemini API. They need no account
// and cost nothing, but depend on the CLI's version, so they are off by default:
//
//	GROKWORK_TEST_AGY=1 go test ./internal/grokrun -run TestAntigravityLive
//
// Run them after an agy update. They cover what its documentation does not promise.

type fakeGemini struct {
	*httptest.Server
	mu    sync.Mutex
	calls []fakeGeminiCall
}

type fakeGeminiCall struct {
	path, body string
	tools      []string
}

var fakeGeminiToolCall = regexp.MustCompile(`(?s)CALL (\w+) (\{.*?\})END`)

// newFakeGemini answers each request with the tool call the newest user text asks
// for, or with "mock done".
func newFakeGemini(t *testing.T, delay time.Duration) *fakeGemini {
	f := &fakeGemini{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		type content struct {
			Role  string
			Parts []struct {
				Text             string
				FunctionResponse any `json:"functionResponse"`
			}
		}
		var req struct {
			Contents []content
			Tools    []struct {
				FunctionDeclarations []struct{ Name string } `json:"functionDeclarations"`
			}
		}
		_ = json.Unmarshal(raw, &req, json.MatchCaseInsensitiveNames(true))
		call := fakeGeminiCall{path: r.URL.Path, body: string(raw)}
		for _, tool := range req.Tools {
			for _, d := range tool.FunctionDeclarations {
				call.tools = append(call.tools, d.Name)
			}
		}
		f.mu.Lock()
		f.calls = append(f.calls, call)
		f.mu.Unlock()

		var text strings.Builder
		answered := false
		for _, c := range req.Contents[max(0, len(req.Contents)-2):] {
			for _, p := range c.Parts {
				if c.Role != "model" {
					text.WriteString(p.Text)
				}
				answered = answered || p.FunctionResponse != nil
			}
		}
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
		part := map[string]any{"text": "mock done"}
		if m := fakeGeminiToolCall.FindStringSubmatch(text.String()); m != nil && !answered {
			var args map[string]any
			_ = json.Unmarshal([]byte(m[2]), &args)
			part = map[string]any{"functionCall": map[string]any{"name": m[1], "args": args}}
		}
		out, _ := json.Marshal(map[string]any{
			"candidates": []any{map[string]any{
				"index": 0, "finishReason": "STOP",
				"content": map[string]any{"role": "model", "parts": []any{part}},
			}},
			"usageMetadata": map[string]any{
				"promptTokenCount": 100, "cachedContentTokenCount": 40,
				"candidatesTokenCount": 5, "thoughtsTokenCount": 3, "totalTokenCount": 108,
			},
		})
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\r\n\r\n", out)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeGemini) last(t *testing.T) fakeGeminiCall {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		t.Fatal("agy did not call the API")
	}
	return f.calls[len(f.calls)-1]
}

// antigravityLive returns options for a run in a new repository.
func antigravityLive(t *testing.T, delay time.Duration) (*fakeGemini, Options) {
	if os.Getenv("GROKWORK_TEST_AGY") == "" {
		t.Skip("set GROKWORK_TEST_AGY=1 to run the installed agy")
	}
	bin, err := exec.LookPath("agy")
	if err != nil {
		t.Skip("agy is not installed")
	}
	f := newFakeGemini(t, delay)
	home, repo := t.TempDir(), t.TempDir()
	mustWrite(t, filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"), `{"modelProvider":"gemini"}`)
	mustWrite(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/main\n")
	mustWrite(t, filepath.Join(repo, "AGENTS.md"), "MARKAGENTS")
	mustWrite(t, filepath.Join(repo, "a.txt"), "hello from the file")
	return f, Options{
		Agent: AgentAntigravity, Bin: bin, Cwd: repo, Model: "gemini-4-hydrogen-medium",
		Timeout: time.Minute, ScratchDir: filepath.Join(t.TempDir(), "session"),
		Env: []string{
			"HOME=" + home, "PATH=" + os.Getenv("PATH"), "TMPDIR=" + os.TempDir(),
			"GEMINI_API_KEY=dummy", "GOOGLE_GEMINI_BASE_URL=" + f.URL,
		},
	}
}

func mustWrite(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// liveMCP writes an MCP config whose only tool answers with token.
func liveMCP(t *testing.T, token string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]any{"mcpServers": map[string]any{MCPServerName: map[string]any{
		"command": exe, "args": []string{"-test.run=^TestAntigravityLiveMCPServer$"},
		"env":   map[string]string{"GROKWORK_TEST_MCP": token},
		"tools": map[string]any{"ping": map[string]any{"eager": true}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "mcp.json")
	mustWrite(t, path, string(data))
	return path
}

// TestAntigravityLiveMCPServer is the MCP server that liveMCP names, not a test.
func TestAntigravityLiveMCPServer(t *testing.T) {
	token := os.Getenv("GROKWORK_TEST_MCP")
	if token == "" {
		t.Skip("only run by agy")
	}
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var req struct {
			ID     any            `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &req) != nil || req.ID == nil {
			continue
		}
		result := map[string]any{}
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": req.Params["protocolVersion"], "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "t", "version": "1"}}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{"name": "ping", "description": "ping", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}}}}
		case "tools/call":
			result = map[string]any{"content": []any{map[string]any{"type": "text", "text": "PONG " + token}}}
		}
		out, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		fmt.Println(string(out))
	}
	os.Exit(0)
}

const livePing = `CALL mcp_grokwork_ping {"toolSummary":"x"}END`

func liveShell(command string) string {
	return `CALL run_command {"CommandLine":"` + command + `","toolSummary":"x","WaitMsBeforeAsync":5000}END`
}

func TestAntigravityLiveShipAndResume(t *testing.T) {
	t.Parallel()
	f, opt := antigravityLive(t, 0)
	opt.Yolo = true
	opt.Prompt, opt.MCPConfigPath = livePing, liveMCP(t, "first")
	res := Run(t.Context(), opt)
	if res.Code != 0 || strings.TrimSpace(res.Text) != "mock done" || res.SessionID == "" {
		t.Fatalf("res=%+v", res)
	}
	if body := f.last(t).body; !strings.Contains(body, "PONG first") || !strings.Contains(body, "MARKAGENTS") {
		t.Fatal("the MCP server or AGENTS.md is missing")
	}
	first := *res.Usage
	if first.InputTokens != 120 || first.CacheReadInputTokens != 80 || first.OutputTokens != 16 {
		t.Errorf("usage=%+v", first)
	}

	// A later run has a new token, and pays only for itself.
	opt.SessionID, opt.MCPConfigPath = res.SessionID, liveMCP(t, "second")
	again := Run(t.Context(), opt)
	if again.Code != 0 || again.SessionID != res.SessionID || *again.Usage != first {
		t.Fatalf("again=%+v usage=%+v", again, again.Usage)
	}
	if body := f.last(t).body; !strings.Contains(body, "PONG first") || !strings.Contains(body, "PONG second") {
		t.Error("the resumed run lost its history or kept the old MCP server")
	}

	opt.Prompt, opt.MCPConfigPath = liveShell("touch made-by-agent"), ""
	if res := Run(t.Context(), opt); res.Code != 0 {
		t.Fatalf("res=%+v", res)
	}
	if _, err := os.Stat(filepath.Join(opt.Cwd, "made-by-agent")); err != nil {
		t.Error("a ship run could not use the shell")
	}

	opt.SessionID = "00000000-0000-4000-8000-000000000000"
	opt.Prompt = "hi"
	var shown strings.Builder
	opt.OnTextDelta = func(s string) { shown.WriteString(s) }
	if res := Run(t.Context(), opt); res.Code != 0 || res.SessionID == opt.SessionID || res.SessionID == "" {
		t.Errorf("a missing conversation was not started again: %+v", res)
	}
	if strings.TrimSpace(shown.String()) != "mock done" {
		t.Errorf("people saw %q", shown.String())
	}
}

func TestAntigravityLiveOneOffCalls(t *testing.T) {
	t.Parallel()
	f, opt := antigravityLive(t, 0)
	cli := CLI{Agent: opt.Agent, Bin: opt.Bin, Model: opt.Model, Env: opt.Env}
	if title, err := SummarizeTitle(t.Context(), cli, "Fix login", opt.Cwd, time.Minute); err != nil || title != "mock done" {
		t.Errorf("title=%q err=%v", title, err)
	}
	for _, tool := range f.last(t).tools {
		if tool != "manage_task" {
			t.Errorf("a title call is offered %s", tool)
		}
	}
	if _, err := ClassifyTask(t.Context(), cli, "fix", "Fix login", nil); err == nil || !strings.Contains(err.Error(), "unexpected answer") {
		t.Errorf("the judge did not answer: %v", err)
	}
}

func TestAntigravityLiveLimitedTools(t *testing.T) {
	t.Parallel()
	f, opt := antigravityLive(t, 0)
	opt.Tools, opt.MCPConfigPath = new("read_file"), liveMCP(t, "tok")
	opt.Prompt = livePing
	if res := Run(t.Context(), opt); res.Code != 0 {
		t.Fatalf("res=%+v", res)
	}
	call := f.last(t)
	if !strings.Contains(call.body, "PONG tok") || !strings.Contains(call.body, "MARKAGENTS") {
		t.Error("the MCP server or AGENTS.md is missing")
	}
	for _, tool := range call.tools {
		switch tool {
		case "read_file", "mcp_grokwork_ping", "list_resources", "read_resource", "manage_task":
		default:
			t.Errorf("an unexpected tool is offered: %s", tool)
		}
	}
	for _, c := range []struct{ tools, prompt string }{
		{"read_file", liveShell("touch bad")},
		{"read_file,run_command", `CALL write_file {"Path":"` + filepath.Join(opt.Cwd, "bad") + `","toolSummary":"x","Content":"x"}END`},
		{"", liveShell("touch bad")},
	} {
		opt.Tools, opt.Prompt = new(c.tools), c.prompt
		Run(t.Context(), opt)
		if _, err := os.Stat(filepath.Join(opt.Cwd, "bad")); err == nil {
			t.Fatalf("tools %q: a run that may not change files made one", c.tools)
		}
	}
	// Temporary folders are readable to agy, so this must be a file elsewhere.
	outside, err := filepath.Abs("run.go")
	if err != nil {
		t.Fatal(err)
	}
	opt.Tools, opt.Prompt = new("read_file"), `CALL read_file {"Path":"`+outside+`"}END`
	if res := Run(t.Context(), opt); res.Code == 0 || !strings.Contains(res.Error, "read_file") {
		t.Errorf("a file outside the run's folders: %+v", res)
	}
	opt.Tools, opt.Prompt = new("read_file,run_command"), liveShell("cat a.txt")
	Run(t.Context(), opt)
	if !strings.Contains(f.last(t).body, "hello from the file") {
		t.Error("the allowed shell did not work")
	}
}

func TestAntigravityLiveCancelStopsTheProcess(t *testing.T) {
	t.Parallel()
	_, opt := antigravityLive(t, 30*time.Second)
	opt.Prompt, opt.Timeout = "hi", 4*time.Second
	pid := 0
	opt.OnStartPID = func(p int) { pid = p }
	start := time.Now()
	res := Run(t.Context(), opt)
	if res.Code != 124 || time.Since(start) > 20*time.Second {
		t.Errorf("res=%+v after %s", res, time.Since(start))
	}
	if res.SessionID == "" {
		t.Error("the conversation id is lost")
	}
	if pid == 0 || ProcessAlive(pid) {
		t.Errorf("pid %d is still there", pid)
	}
}

func TestAntigravityLiveUnknownModel(t *testing.T) {
	t.Parallel()
	_, opt := antigravityLive(t, 0)
	opt.Prompt, opt.Model = "hi", "gemini-0-none"
	if res := Run(t.Context(), opt); res.Code == 0 || !strings.Contains(res.Error, "gemini-0-none") {
		t.Errorf("res=%+v", res)
	}
}
