package usermcp

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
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
