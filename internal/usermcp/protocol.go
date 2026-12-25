package usermcp

import (
	"context"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const maxBody = 1 << 20

// maxBatch bounds the messages in one batch, which run one after another.
const maxBatch = 50

// Protocol versions this server meets. They differ here in two ways: a server
// for 2025-03-26 must accept JSON-RPC batches, and one for 2025-06-18 must refuse
// a request whose MCP-Protocol-Version header names a version it does not speak.
const (
	protocol20241105 = "2024-11-05"
	protocol20250326 = "2025-03-26"
	protocol20250618 = "2025-06-18"

	// ProtocolVersion is the newest one, offered to a client that asks for a
	// version not listed here.
	ProtocolVersion = protocol20250618
)

func protocolSupported(v string) bool {
	switch v {
	case protocol20241105, protocol20250326, protocol20250618:
		return true
	}
	return false
}

// negotiateProtocol is the version to answer initialize with: the client's own
// when this server meets it, else the newest.
func negotiateProtocol(params jsontext.Value) string {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(params) > 0 {
		_ = json.Unmarshal(params, &p)
	}
	if protocolSupported(p.ProtocolVersion) {
		return p.ProtocolVersion
	}
	return ProtocolVersion
}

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
	// Done, when set, is told about each tools/call once its result is encoded.
	Done func(CallStats)
}

// CallStats describes one tools/call without what was in it.
type CallStats struct {
	// Tool is a catalog name, or "unknown": any other name is the caller's text.
	Tool     string
	Duration time.Duration
	Bytes    int // of result or error text sent back
	Err      error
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
	if len(raw) > 0 && raw[0] == '[' {
		h.serveBatch(w, r, raw)
		return
	}
	if len(raw) == 0 {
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
	// initialize settles the version, so its header is not held against it.
	if v := r.Header.Get(protocolHeader); msg.Method != "initialize" && v != "" && !protocolSupported(v) {
		writeRPC(w, http.StatusBadRequest, rpcMsg{JSONRPC: "2.0", ID: msg.ID, Error: unsupportedProtocol()})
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

const protocolHeader = "MCP-Protocol-Version"

func unsupportedProtocol() *rpcError {
	return &rpcError{Code: -32600, Message: "unsupported " + protocolHeader + ": use " +
		strings.Join([]string{protocol20241105, protocol20250326, protocol20250618}, ", ")}
}

// serveBatch answers a JSON-RPC batch, which only 2025-03-26 has. Its clients
// send no version header, and 2025-06-18 clients must.
func (h *Handler) serveBatch(w http.ResponseWriter, r *http.Request, raw []byte) {
	refuse := func(e *rpcError) {
		writeRPC(w, http.StatusBadRequest, rpcMsg{JSONRPC: "2.0", Error: e})
	}
	if v := r.Header.Get(protocolHeader); v != "" && !protocolSupported(v) {
		refuse(unsupportedProtocol())
		return
	} else if v == protocol20250618 {
		refuse(&rpcError{Code: -32600, Message: "batches are not part of " + v})
		return
	}
	var items []jsontext.Value
	if err := json.Unmarshal(raw, &items); err != nil {
		refuse(&rpcError{Code: -32700, Message: "parse error"})
		return
	}
	if len(items) == 0 || len(items) > maxBatch {
		refuse(&rpcError{Code: -32600, Message: fmt.Sprintf("a batch must have 1 to %d messages", maxBatch)})
		return
	}
	var out []rpcMsg
	for _, item := range items {
		var msg rpcMsg
		switch err := json.Unmarshal(item, &msg); {
		case err != nil || msg.Method == "":
			out = append(out, rpcMsg{JSONRPC: "2.0", ID: msg.ID, Error: &rpcError{Code: -32600, Message: "invalid request"}})
		case msg.ID == nil:
		case msg.Method == "initialize":
			out = append(out, rpcMsg{JSONRPC: "2.0", ID: msg.ID, Error: &rpcError{Code: -32600, Message: "initialize must not be in a batch"}})
		default:
			out = append(out, h.dispatch(r.Context(), msg))
		}
	}
	if len(out) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeRPC(w, http.StatusOK, out)
}

func (h *Handler) dispatch(ctx context.Context, msg rpcMsg) rpcMsg {
	resp := rpcMsg{JSONRPC: "2.0", ID: msg.ID}
	switch msg.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": negotiateProtocol(msg.Params),
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": ServerName, "version": "1"},
			"instructions":    instructions,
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
			resp.Result = toolResult("tools not available", true)
			return resp
		}
		start := time.Now()
		text, err := h.call(ctx, p.Name, p.Arguments)
		if err != nil {
			text = err.Error()
		}
		if h.Done != nil {
			tool := "unknown"
			if _, ok := toolAnnotations[p.Name]; ok {
				tool = p.Name
			}
			h.Done(CallStats{Tool: tool, Duration: time.Since(start), Bytes: len(text), Err: err})
		}
		resp.Result = toolResult(text, err != nil)
	case "ping":
		resp.Result = map[string]any{}
	default:
		resp.Error = &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", msg.Method)}
	}
	return resp
}

// call runs one tool and encodes its result.
func (h *Handler) call(ctx context.Context, name string, args map[string]any) (string, error) {
	out, err := h.Call(ctx, name, args)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return "", errEncode
	}
	return string(raw), nil
}

var errEncode = errors.New("internal error")

func toolResult(text string, isError bool) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isError,
	}
}

func writeRPC(w http.ResponseWriter, status int, msg any) {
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
