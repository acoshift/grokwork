package agentmcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

// JSON-RPC 2.0 message (subset for MCP stdio).
type rpcMsg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// resultText is a tool's result as the agent reads it. "<", ">", and "&" stay as they
// are, because code and logs are full of them.
func resultText(out any) string {
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(out)
	return strings.TrimSuffix(sb.String(), "\n")
}

// CallFunc is tools/call dispatch (token is fixed for the process).
type CallFunc func(ctx context.Context, token, name string, args map[string]any) (any, error)

// ListFunc returns the tools/list catalog. Nil means ToolDefs() (full catalog).
type ListFunc func(ctx context.Context, token string) []ToolDef

// RunStdio drives MCP over newline-delimited JSON-RPC.
func RunStdio(ctx context.Context, call CallFunc, token string, r io.Reader, w io.Writer) error {
	return RunStdioList(ctx, call, nil, token, r, w)
}

// RunStdioList is RunStdio with a cap-filtered tools/list.
func RunStdioList(ctx context.Context, call CallFunc, list ListFunc, token string, r io.Reader, w io.Writer) error {
	if call == nil {
		return fmt.Errorf("nil call")
	}
	enc := json.NewEncoder(w)
	sc := bufio.NewScanner(r)
	buf := make([]byte, 0, 64*1024)
	sc.Buffer(buf, 8*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var msg rpcMsg
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		if msg.Method == "" {
			continue
		}
		// Notifications (no id) that need no reply.
		if msg.ID == nil && (msg.Method == "notifications/initialized" || msg.Method == "initialized") {
			continue
		}
		resp := rpcMsg{JSONRPC: "2.0", ID: msg.ID}
		switch msg.Method {
		case "initialize":
			resp.Result = map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "grokwork", "version": "1"},
			}
		case "tools/list":
			defs := ToolDefs()
			if list != nil {
				defs = list(ctx, token)
				if defs == nil {
					defs = []ToolDef{}
				}
			}
			resp.Result = map[string]any{"tools": defs}
		case "tools/call":
			var p struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			out, err := call(ctx, token, p.Name, p.Arguments)
			if err != nil {
				resp.Result = map[string]any{
					"content": []map[string]any{{"type": "text", "text": err.Error()}},
					"isError": true,
				}
			} else if blocks := contentBlocksOf(out); blocks != nil {
				resp.Result = map[string]any{
					"content": blocks,
					"isError": false,
				}
			} else {
				text := resultText(out)
				resp.Result = map[string]any{
					"content": []map[string]any{{"type": "text", "text": text}},
					"isError": false,
				}
			}
		case "ping":
			resp.Result = map[string]any{}
		default:
			if msg.ID == nil {
				continue
			}
			resp.Error = &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", msg.Method)}
		}
		if msg.ID == nil {
			continue
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return sc.Err()
}

// contentBlocksOf lets a tool return MCP content blocks (text and image)
// instead of one JSON text blob. A nil or empty result falls through to JSON.
func contentBlocksOf(out any) []map[string]any {
	type blocker interface {
		ContentBlocks() []map[string]any
	}
	b, ok := out.(blocker)
	if !ok || b == nil {
		return nil
	}
	blocks := b.ContentBlocks()
	if len(blocks) == 0 {
		return nil
	}
	return blocks
}

// RunStdioDefaultList serves MCP on stdin/stdout with a custom tools/list.
func RunStdioDefaultList(ctx context.Context, call CallFunc, list ListFunc, token string) error {
	return RunStdioList(ctx, call, list, token, os.Stdin, os.Stdout)
}
