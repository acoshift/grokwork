package usermcp

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const maxBody = 1 << 20

// JSON-RPC 2.0 message (subset for MCP Streamable HTTP).
type rpcMsg struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      any            `json:"id,omitzero"`
	Method  string         `json:"method,omitempty"`
	Params  jsontext.Value `json:"params,omitzero"`
	Result  any            `json:"result,omitzero"`
	Error   *rpcError      `json:"error,omitzero"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// ListFunc returns the tools/list catalog for this request.
type ListFunc func(ctx context.Context) []ToolDef

// CallFunc is tools/call dispatch.
type CallFunc func(ctx context.Context, name string, args map[string]any) (any, error)

// Handler serves MCP JSON-RPC over HTTP POST. GET is 405: this subset is
// request/response only (no server-initiated SSE).
type Handler struct {
	List ListFunc
	Call CallFunc
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		writeRPC(w, http.StatusBadRequest, rpcMsg{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: -32700, Message: "parse error"},
		})
		return
	}
	raw = trimSpaceBytes(raw)
	if len(raw) == 0 || raw[0] == '[' {
		writeRPC(w, http.StatusBadRequest, rpcMsg{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: -32700, Message: "parse error"},
		})
		return
	}
	var msg rpcMsg
	if err := json.Unmarshal(raw, &msg); err != nil {
		writeRPC(w, http.StatusBadRequest, rpcMsg{
			JSONRPC: "2.0",
			Error:   &rpcError{Code: -32700, Message: "parse error"},
		})
		return
	}
	if msg.Method == "" {
		writeRPC(w, http.StatusBadRequest, rpcMsg{
			JSONRPC: "2.0",
			ID:      msg.ID,
			Error:   &rpcError{Code: -32600, Message: "invalid request"},
		})
		return
	}
	// Notifications (no id) need no JSON-RPC reply. Streamable HTTP uses 202.
	if msg.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	resp := h.dispatch(r.Context(), msg)
	writeRPC(w, http.StatusOK, resp)
}

func (h *Handler) dispatch(ctx context.Context, msg rpcMsg) rpcMsg {
	resp := rpcMsg{JSONRPC: "2.0", ID: msg.ID}
	switch msg.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": ServerName, "version": "1"},
		}
	case "tools/list":
		defs := []ToolDef{}
		if h != nil && h.List != nil {
			if got := h.List(ctx); got != nil {
				defs = got
			}
		}
		resp.Result = map[string]any{"tools": defs}
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if len(msg.Params) > 0 {
			_ = json.Unmarshal(msg.Params, &p)
		}
		if h == nil || h.Call == nil {
			resp.Result = toolError("tools not available")
			return resp
		}
		out, err := h.Call(ctx, p.Name, p.Arguments)
		if err != nil {
			resp.Result = toolError(err.Error())
			return resp
		}
		raw, mErr := json.Marshal(out)
		if mErr != nil {
			resp.Result = toolError("internal error")
			return resp
		}
		resp.Result = map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(raw)}},
			"isError": false,
		}
	case "ping":
		resp.Result = map[string]any{}
	default:
		resp.Error = &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", msg.Method)}
	}
	return resp
}

func toolError(text string) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": true,
	}
}

func writeRPC(w http.ResponseWriter, status int, msg rpcMsg) {
	raw, err := json.Marshal(msg)
	if err != nil {
		http.Error(w, `{"jsonrpc":"2.0","error":{"code":-32603,"message":"internal error"}}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
	_, _ = w.Write([]byte("\n"))
}

func trimSpaceBytes(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}
