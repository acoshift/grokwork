package agentmcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/agentapi"
	"github.com/acoshift/grokwork/internal/agentauth"
)

var errNoProjectAgent = errors.New("project agent tools are unavailable")

// maxUnixPath is below Darwin's sockaddr_un sun_path (104) with margin.
const maxUnixPath = 96

// ProjectAgentHost serves tools for credentials with Caps.ProjectAgent. Those
// chats act as the person talking, through the same handlers as the user MCP, so
// the host decides both the catalog and each call.
type ProjectAgentHost interface {
	ProjectAgentTools(cred agentauth.Cred) ([]ToolDef, error)
	ProjectAgentCall(ctx context.Context, cred agentauth.Cred, name string, args map[string]any) (any, error)
}

// Bridge is an HTTP-over-UDS tool bridge for the host process.
type Bridge struct {
	Service *agentapi.Service
	// ProjectAgent is set by the web server. Nil refuses project-agent chats.
	ProjectAgent ProjectAgentHost

	mu  sync.Mutex // guards srv
	srv *http.Server
}

// projectAgentCred verifies token and reports whether it is a project-agent
// chat. Any other token, valid or not, is left to the ordinary path.
func (b *Bridge) projectAgentCred(token string) (agentauth.Cred, bool) {
	if b.Service == nil || b.Service.Auth == nil {
		return agentauth.Cred{}, false
	}
	cred, err := b.Service.Auth.Verify(token)
	return cred, err == nil && cred.Caps.ProjectAgent
}

func (b *Bridge) call(ctx context.Context, req toolReq) (any, error) {
	cred, ok := b.projectAgentCred(req.Token)
	if !ok {
		// What an agent writes here is read by people and by other agents.
		return Call(ctx, b.Service, req.Token, req.Name, b.Service.MaskArgs(req.Token, req.Args))
	}
	if b.ProjectAgent == nil {
		return nil, errNoProjectAgent
	}
	return b.ProjectAgent.ProjectAgentCall(ctx, cred, req.Name, req.Args)
}

func (b *Bridge) tools(token string) ([]ToolDef, error) {
	cred, ok := b.projectAgentCred(token)
	if !ok {
		return CatalogForToken(b.Service, token)
	}
	if b.ProjectAgent == nil {
		return nil, errNoProjectAgent
	}
	return b.ProjectAgent.ProjectAgentTools(cred)
}

// ToolNames lists the tools token may use.
func (b *Bridge) ToolNames(token string) ([]string, error) {
	defs, err := b.tools(token)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(defs))
	for _, d := range defs {
		names = append(names, d.Name)
	}
	return names, nil
}

// ListenAndServeUnix serves POST /v1/tool on a Unix socket path.
func (b *Bridge) ListenAndServeUnix(socketPath string) error {
	srv, ln, err := b.listenUnix(socketPath)
	if err != nil {
		return err
	}
	return srv.Serve(ln)
}

// ListenUnix binds the socket and serves in the background. Returns after bind.
func (b *Bridge) ListenUnix(socketPath string) error {
	srv, ln, err := b.listenUnix(socketPath)
	if err != nil {
		return err
	}
	go func() { _ = srv.Serve(ln) }()
	return nil
}

func (b *Bridge) listenUnix(socketPath string) (*http.Server, net.Listener, error) {
	if b == nil || b.Service == nil {
		return nil, nil, fmt.Errorf("bridge not configured")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/tool", b.handleTool)
	mux.HandleFunc("POST /v1/tools", b.handleTools)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	socketPath = ShortUnixPath(socketPath)
	_ = removeSocket(socketPath)
	ln, err := net.Listen("unix", socketPath)
	if err != nil {
		return nil, nil, err
	}
	b.mu.Lock()
	b.srv = srv
	b.mu.Unlock()
	return srv, ln, nil
}

// ShortUnixPath returns path, or a hashed socket under TempDir when path is
// longer than Darwin's unix-socket limit (test TempDirs routinely overflow).
func ShortUnixPath(path string) string {
	path = filepath.Clean(path)
	if len(path) <= maxUnixPath {
		return path
	}
	sum := sha256.Sum256([]byte(path))
	return filepath.Join(os.TempDir(), "gw-mcp-"+hex.EncodeToString(sum[:8])+".sock")
}

// Shutdown stops the bridge.
func (b *Bridge) Shutdown(ctx context.Context) error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	srv := b.srv
	b.mu.Unlock()
	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

type toolReq struct {
	Token string         `json:"token"`
	Name  string         `json:"name"`
	Args  map[string]any `json:"args"`
}

func (b *Bridge) handleTool(w http.ResponseWriter, r *http.Request) {
	var req toolReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	out, err := b.call(r.Context(), req)
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if blocks := contentBlocksOf(out); blocks != nil {
		// As JSON the result would lose its picture.
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "content": blocks})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": out})
}

// contentResult is a tool's answer in content blocks, as the bridge passed it on.
type contentResult []map[string]any

func (c contentResult) ContentBlocks() []map[string]any { return c }

func (b *Bridge) handleTools(w http.ResponseWriter, r *http.Request) {
	var req toolReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	defs, err := b.tools(req.Token)
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "tools": defs})
}

// ClientListTools returns the cap-filtered catalog for a token.
func ClientListTools(ctx context.Context, socketPath, token string) ([]ToolDef, error) {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
	}
	client := &http.Client{Transport: tr, Timeout: 2 * time.Minute}
	body, _ := json.Marshal(toolReq{Token: token})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/v1/tools", bytesReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var out struct {
		OK    bool      `json:"ok"`
		Error string    `json:"error"`
		Tools []ToolDef `json:"tools"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, err
	}
	if !out.OK {
		return nil, fmt.Errorf("%s", out.Error)
	}
	if out.Tools == nil {
		return []ToolDef{}, nil
	}
	return out.Tools, nil
}

// ClientCall dials the UDS bridge and invokes a tool.
func ClientCall(ctx context.Context, socketPath, token, name string, args map[string]any) (any, error) {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
	}
	client := &http.Client{Transport: tr, Timeout: 2 * time.Minute}
	body, _ := json.Marshal(toolReq{Token: token, Name: name, Args: args})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/v1/tool", bytesReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var out struct {
		OK      bool          `json:"ok"`
		Error   string        `json:"error"`
		Result  any           `json:"result"`
		Content contentResult `json:"content"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, err
	}
	if !out.OK {
		return nil, fmt.Errorf("%s", out.Error)
	}
	if out.Content != nil {
		return out.Content, nil
	}
	return out.Result, nil
}

func removeSocket(path string) error {
	return removeFile(path)
}
