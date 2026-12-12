package agentmcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/agentapi"
	"github.com/acoshift/grokwork/internal/agentauth"
)

func TestRunStdioMissingEnvCallIsError(t *testing.T) {
	t.Parallel()
	call := func(context.Context, string, string, map[string]any) (any, error) {
		return nil, errNotAttached
	}
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"clickup_get_task","arguments":{"ref":"DEV-1"}}}
`)
	var out bytes.Buffer
	if err := RunStdio(t.Context(), call, "", in, &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines=%d %q", len(lines), out.String())
	}
	var init rpcMsg
	if err := json.Unmarshal([]byte(lines[0]), &init); err != nil || init.Error != nil {
		t.Fatalf("init: %s", lines[0])
	}
	var list rpcMsg
	if err := json.Unmarshal([]byte(lines[1]), &list); err != nil || list.Error != nil {
		t.Fatalf("list: %s", lines[1])
	}
	var callResp struct {
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &callResp); err != nil || !callResp.Result.IsError {
		t.Fatalf("call: %s", lines[2])
	}
}

func TestRunStdioListUsesFilteredCatalog(t *testing.T) {
	t.Parallel()
	call := func(context.Context, string, string, map[string]any) (any, error) {
		return nil, errNotAttached
	}
	list := func(context.Context, string) []ToolDef {
		return ToolDefsFor(agentauth.DefaultInvestigateCaps())
	}
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}` + "\n")
	var out bytes.Buffer
	if err := RunStdioList(t.Context(), call, list, "tok", in, &out); err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Result struct {
			Tools []ToolDef `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Result.Tools {
		if d.Name == ToolSessionDone {
			t.Fatal("filtered list advertised session_done")
		}
	}
	if len(resp.Result.Tools) == 0 {
		t.Fatal("expected read tools")
	}
}

func TestRunStdioImageContentBlock(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	pngBytes := buf.Bytes()
	call := func(context.Context, string, string, map[string]any) (any, error) {
		return agentapi.FigmaImage{Caption: "Figma render of node 1:2 in file AbC", PNG: pngBytes}, nil
	}
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"figma_image","arguments":{"ref":"AbC"}}}` + "\n")
	var out bytes.Buffer
	if err := RunStdio(t.Context(), call, "tok", in, &out); err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Data     string `json:"data"`
				MimeType string `json:"mimeType"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Result.IsError || len(resp.Result.Content) != 2 {
		t.Fatalf("%s", out.String())
	}
	if resp.Result.Content[0].Type != "text" || !strings.Contains(resp.Result.Content[0].Text, "1:2") {
		t.Fatalf("text=%+v", resp.Result.Content[0])
	}
	if resp.Result.Content[1].Type != "image" || resp.Result.Content[1].MimeType != "image/png" {
		t.Fatalf("image=%+v", resp.Result.Content[1])
	}
	got, err := base64.StdEncoding.DecodeString(resp.Result.Content[1].Data)
	if err != nil || !bytes.Equal(got, pngBytes) {
		t.Fatalf("png decode err=%v", err)
	}
	// A plain JSON result stays a single text block.
	call = func(context.Context, string, string, map[string]any) (any, error) {
		return map[string]string{"fileKey": "AbC"}, nil
	}
	in = strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"figma_get"}}` + "\n")
	out.Reset()
	if err := RunStdio(t.Context(), call, "tok", in, &out); err != nil {
		t.Fatal(err)
	}
	resp = struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Data     string `json:"data"`
				MimeType string `json:"mimeType"`
			} `json:"content"`
		} `json:"result"`
	}{}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Result.IsError || len(resp.Result.Content) != 1 || resp.Result.Content[0].Type != "text" || !strings.Contains(resp.Result.Content[0].Text, "AbC") {
		t.Fatalf("json result: %s", out.String())
	}
}

type attachedErr string

func (e attachedErr) Error() string { return string(e) }

const errNotAttached attachedErr = "not a grokwork-attached run"
