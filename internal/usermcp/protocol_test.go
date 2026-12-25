package usermcp

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
)

func TestInitializeServerNameAndProtocol(t *testing.T) {
	h := &Handler{}
	w := postRPC(t, h, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type=%q", ct)
	}
	var resp map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	result, _ := resp["result"].(map[string]any)
	if result["protocolVersion"] != ProtocolVersion {
		t.Fatalf("protocolVersion=%v", result["protocolVersion"])
	}
	info, _ := result["serverInfo"].(map[string]any)
	if info["name"] != ServerName {
		t.Fatalf("serverInfo.name=%v want %s", info["name"], ServerName)
	}
}

func TestInitializeNegotiatesVersion(t *testing.T) {
	for asked, want := range map[string]string{
		"2024-11-05": "2024-11-05",
		"2025-03-26": "2025-03-26",
		"2025-06-18": "2025-06-18",
		"2099-01-01": ProtocolVersion,
		"":           ProtocolVersion,
	} {
		w := postRPC(t, &Handler{}, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+asked+`"}}`)
		var resp struct {
			Result struct {
				ProtocolVersion string `json:"protocolVersion"`
				Instructions    string `json:"instructions"`
			} `json:"result"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Result.ProtocolVersion != want {
			t.Errorf("asked %q: got %q, want %q", asked, resp.Result.ProtocolVersion, want)
		}
		if resp.Result.Instructions == "" {
			t.Error("no instructions")
		}
	}
}

// A guide that names a tool which does not exist sends agents looking for it.
func TestInstructionsNameRealTools(t *testing.T) {
	words := regexp.MustCompile(`[a-z]+(?:_[a-z]+)+`).FindAllString(instructions, -1)
	if len(words) == 0 {
		t.Fatal("no tool names found")
	}
	for _, name := range words {
		if _, ok := toolAnnotations[name]; !ok {
			t.Errorf("instructions name %q, which is not a tool", name)
		}
	}
}

func TestProtocolVersionHeader(t *testing.T) {
	const ping = `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	const batch = `[` + ping + `]`
	for _, tt := range []struct {
		version, body string
		want          int
	}{
		{"", ping, http.StatusOK},
		{"2025-06-18", ping, http.StatusOK},
		{"2099-01-01", ping, http.StatusBadRequest},
		{"2099-01-01", `{"jsonrpc":"2.0","id":1,"method":"initialize"}`, http.StatusOK},
		{"", batch, http.StatusOK},
		{"2025-03-26", batch, http.StatusOK},
		{"2025-06-18", batch, http.StatusBadRequest},
		{"2099-01-01", batch, http.StatusBadRequest},
	} {
		req := httptest.NewRequest(http.MethodPost, "/mcp/user", strings.NewReader(tt.body))
		if tt.version != "" {
			req.Header.Set("MCP-Protocol-Version", tt.version)
		}
		w := httptest.NewRecorder()
		(&Handler{}).ServeHTTP(w, req)
		if w.Code != tt.want {
			t.Errorf("version %q, body %s: status %d, want %d", tt.version, tt.body, w.Code, tt.want)
		}
	}
}

func TestBatch(t *testing.T) {
	calls := 0
	h := &Handler{Call: func(context.Context, string, map[string]any) (any, error) {
		calls++
		return "done", nil
	}}
	w := postRPC(t, h, `[
		{"jsonrpc":"2.0","id":1,"method":"ping"},
		{"jsonrpc":"2.0","method":"notifications/initialized"},
		{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"whoami"}},
		{"jsonrpc":"2.0","id":3,"method":"initialize"},
		7
	]`)
	var got []struct {
		ID    any `json:"id"`
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("%v: %s", err, w.Body)
	}
	if len(got) != 4 || calls != 1 {
		t.Fatalf("%d replies and %d calls, want 4 and 1: %s", len(got), calls, w.Body)
	}
	if got[0].Error != nil || got[1].Error != nil || got[2].Error == nil || got[3].Error == nil {
		t.Errorf("replies: %s", w.Body)
	}
	for body, want := range map[string]int{
		`[{"jsonrpc":"2.0","method":"notifications/initialized"}]`: http.StatusAccepted,
		`[]`:  http.StatusBadRequest,
		`[1,`: http.StatusBadRequest,
		`[` + strings.Repeat(`1,`, maxBatch) + `1]`: http.StatusBadRequest,
	} {
		if w := postRPC(t, h, body); w.Code != want {
			t.Errorf("%.40s: status %d, want %d", body, w.Code, want)
		}
	}
}

func TestDoneReportsCall(t *testing.T) {
	var got []CallStats
	h := &Handler{
		Call: func(_ context.Context, name string, _ map[string]any) (any, error) {
			if name == ToolWhoami {
				return "me", nil
			}
			return nil, errors.New("no")
		},
		Done: func(c CallStats) { got = append(got, c) },
	}
	postRPC(t, h, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"whoami"}}`)
	postRPC(t, h, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"customer secret"}}`)
	if len(got) != 2 || got[0].Tool != ToolWhoami || got[0].Bytes != len(`"me"`) || got[0].Err != nil {
		t.Fatalf("stats: %+v", got)
	}
	if got[1].Tool != "unknown" || got[1].Err == nil {
		t.Errorf("an unknown tool's name is the caller's text: %+v", got[1])
	}
}

func TestPingAndInitializedNotification(t *testing.T) {
	h := &Handler{}
	w := postRPC(t, h, `{"jsonrpc":"2.0","id":2,"method":"ping"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("ping status=%d", w.Code)
	}
	n := postRPC(t, h, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if n.Code != http.StatusAccepted {
		t.Fatalf("notification status=%d body=%s", n.Code, n.Body.String())
	}
}

func TestToolsListAndCall(t *testing.T) {
	h := &Handler{
		List: func(ctx context.Context) []ToolDef {
			return ToolsFor(Gates{Role: config.WebRoleMember, StartSessions: true})
		},
		Call: func(ctx context.Context, name string, args map[string]any) (any, error) {
			if name != ToolWhoami {
				t.Fatalf("call %s", name)
			}
			return map[string]any{"actorId": "member-1"}, nil
		},
	}
	list := postRPC(t, h, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)
	if !strings.Contains(list.Body.String(), `"whoami"`) || !strings.Contains(list.Body.String(), `"session_start"`) {
		t.Fatalf("list=%s", list.Body.String())
	}
	call := postRPC(t, h, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"whoami","arguments":{}}}`)
	if !strings.Contains(call.Body.String(), `member-1`) {
		t.Fatalf("call=%s", call.Body.String())
	}
}

func TestToolAllowedConfigWritesAdminOnly(t *testing.T) {
	adminTools := []string{
		ToolConfigGet, ToolConfigProjectDisabled, ToolConfigProjectMembersAdd, ToolConfigProjectMembersRemove,
		ToolConfigProjectTeamSet, ToolConfigProjectTeamRemove, ToolConfigProjectTeamMemberAdd, ToolConfigProjectTeamMemberRemove,
		ToolConfigProjectMode, ToolConfigProjectShip, ToolConfigProjectSafeTeam, ToolConfigChannelAdd, ToolConfigChannelRemove,
		ToolConfigRun, ToolConfigUserMCP,
	}
	member := Gates{Role: config.WebRoleMember, StartSessions: true}
	admin := Gates{Role: config.WebRoleAdmin, StartSessions: true}
	for _, name := range adminTools {
		if ToolAllowed(name, member) {
			t.Fatalf("member must not see %s", name)
		}
		if !ToolAllowed(name, admin) {
			t.Fatalf("admin must see %s", name)
		}
	}
}

func TestViewerCatalogOmitsStart(t *testing.T) {
	defs := ToolsFor(Gates{Role: config.WebRoleViewer, StartSessions: true})
	for _, d := range defs {
		if d.Name == ToolSessionStart || d.Name == ToolSessionContinue || d.Name == ToolSessionCancel {
			t.Fatalf("viewer catalog leaked %s", d.Name)
		}
	}
	if !ToolAllowed(ToolWhoami, Gates{Role: config.WebRoleViewer}) {
		t.Fatal("viewer must see whoami")
	}
}

func TestGETMethodNotAllowed(t *testing.T) {
	h := &Handler{}
	req := httptest.NewRequest(http.MethodGet, "/mcp/user", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status=%d", w.Code)
	}
}

func postRPC(t *testing.T, h http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp/user", bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}
