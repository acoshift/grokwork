package web

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// Attachments for user MCP starts. File bytes in a tool argument would pass
// through the model's context, so the agent asks for a one-time URL, sends the
// file there with curl, and names the upload id when it starts the session.
// State is in memory: a restart also clears the staging dir the files live in.
const (
	userMCPUploadMaxBytes = 500 << 20 // also stated in the upload_create description
	userMCPUploadTTL      = time.Hour
	userMCPUploadMaxOpen  = 10 // per actor, uploaded or not; one start takes at most 10
	// userMCPUploadIdle replaces the server's whole-request ReadTimeout, which a
	// large file would exceed. It bounds silence, not the total.
	userMCPUploadIdle = 30 * time.Second
)

type userMCPUploadState int

const (
	uploadWaiting userMCPUploadState = iota
	uploadReceiving
	uploadReady
)

type userMCPUpload struct {
	actor   string
	name    string
	state   userMCPUploadState
	path    string
	cleanup func()
	expire  *time.Timer
}

// userMCPUploads is keyed by upload id. The zero value is ready to use.
type userMCPUploads struct {
	mu sync.Mutex
	m  map[string]*userMCPUpload
}

func (u *userMCPUploads) create(actor, name string) (string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	open := 0
	for _, up := range u.m {
		if up.actor == actor {
			open++
		}
	}
	if open >= userMCPUploadMaxOpen {
		return "", fmt.Errorf("you already have %d unused uploads; use them or wait for them to expire", open)
	}
	if u.m == nil {
		u.m = map[string]*userMCPUpload{}
	}
	id := rand.Text()
	u.m[id] = &userMCPUpload{
		actor: actor, name: name,
		expire: time.AfterFunc(userMCPUploadTTL, func() { u.drop(id) }),
	}
	return id, nil
}

func (u *userMCPUploads) drop(id string) {
	u.mu.Lock()
	up := u.m[id]
	delete(u.m, id)
	u.mu.Unlock()
	if up == nil {
		return
	}
	up.expire.Stop()
	if up.cleanup != nil {
		up.cleanup()
	}
}

// begin claims a waiting upload for one PUT, so a URL is written only once.
func (u *userMCPUploads) begin(id string) (name string, ok bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	up := u.m[id]
	if up == nil || up.state != uploadWaiting {
		return "", false
	}
	up.state = uploadReceiving
	return up.name, true
}

// abort lets the same URL be tried again after a failed PUT.
func (u *userMCPUploads) abort(id string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if up := u.m[id]; up != nil {
		up.state = uploadWaiting
	}
}

// complete reports false when the upload expired while it was being received.
func (u *userMCPUploads) complete(id, path string, cleanup func()) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	up := u.m[id]
	if up == nil {
		return false
	}
	up.state, up.path, up.cleanup = uploadReady, path, cleanup
	up.expire.Reset(userMCPUploadTTL)
	return true
}

func (u *userMCPUploads) actor(id string) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	if up := u.m[id]; up != nil {
		return up.actor
	}
	return ""
}

func (u *userMCPUploads) paths(actor string, ids []string) ([]string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		up := u.m[id]
		// Someone else's upload reads exactly like a missing one.
		if up == nil || up.actor != actor {
			return nil, fmt.Errorf("upload %q not found or expired; call upload_create again", id)
		}
		if up.state != uploadReady {
			return nil, fmt.Errorf("upload %q has no file yet; run its curl command first", id)
		}
		out = append(out, up.path)
	}
	return out, nil
}

// requestOrigin is the scheme and host the caller used, for deployments with no
// public base URL configured.
func requestOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// userMCPPublicURL is an absolute URL the caller's shell can reach path at.
func (s *Server) userMCPPublicURL(ctx context.Context, path string) string {
	origin, _ := ctx.Value(userMCPOriginKey).(string)
	return cmp.Or(strings.TrimRight(s.cfg.WebPublicBaseURLValue(), "/"), origin) + path
}

func (s *Server) userMCPUploadCreate(ctx context.Context, p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	name := strings.TrimSpace(argString(args, "name"))
	if name == "" {
		return nil, errors.New("name is required")
	}
	id, err := s.mcpUploads.create(p.ActorID, name)
	if err != nil {
		return nil, err
	}
	url := s.userMCPPublicURL(ctx, "/mcp/user/uploads/"+id)
	return map[string]any{
		"uploadId":  id,
		"url":       url,
		"method":    http.MethodPut,
		"command":   "curl --fail-with-body -T <path-to-file> '" + url + "'",
		"maxBytes":  userMCPUploadMaxBytes,
		"expiresAt": time.Now().Add(userMCPUploadTTL).UTC().Format(time.RFC3339),
	}, nil
}

// putUserMCPUpload receives the raw file for one upload_create URL. The id lets
// its holder write that one file and nothing else; using the file still takes
// the owner's token.
func (s *Server) putUserMCPUpload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p := userMCPPrincipal{ActorID: s.mcpUploads.actor(id)}
	if !s.userMCPEnabled() || p.ActorID == "" {
		http.Error(w, "upload not found or expired", http.StatusNotFound)
		return
	}
	role, ok := s.cfg.ResolveWebRoleForConfig(p.ActorID)
	p.Role = role
	if !ok || !usermcp.ToolAllowed(usermcp.ToolUploadCreate, s.userMCPGates(p)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.ContentLength > userMCPUploadMaxBytes {
		http.Error(w, "file is too large (max 500 MiB)", http.StatusRequestEntityTooLarge)
		return
	}
	name, ok := s.mcpUploads.begin(id)
	if !ok {
		http.Error(w, "this URL was already used; call upload_create again", http.StatusConflict)
		return
	}
	fail := func(status int, err error) {
		s.mcpUploads.abort(id)
		s.auditUserP(p, audit.ActionAttachmentUpload, err, nil)
		http.Error(w, err.Error(), status)
	}
	body := &idleTimeoutReader{r: r.Body, rc: http.NewResponseController(w)}
	path, size, cleanup, err := s.bot.StageUpload(name, body, userMCPUploadMaxBytes)
	if err != nil {
		if body.err != nil {
			log.Printf("warn: user mcp upload: %v", body.err)
			err = errors.New("the upload was cut off; run the command again")
		}
		fail(http.StatusBadRequest, err)
		return
	}
	if size == 0 {
		cleanup()
		fail(http.StatusBadRequest, errors.New("the file is empty"))
		return
	}
	if !s.mcpUploads.complete(id, path, cleanup) {
		cleanup()
		http.Error(w, "upload not found or expired", http.StatusNotFound)
		return
	}
	s.auditUserP(p, audit.ActionAttachmentUpload, nil, map[string]any{"size": size})
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"uploadId": id, "size": size})
}

// idleTimeoutReader moves the connection's read deadline forward on every read
// and remembers a read failure, to tell it from a disk failure.
type idleTimeoutReader struct {
	r   io.Reader
	rc  *http.ResponseController
	err error
}

func (i *idleTimeoutReader) Read(b []byte) (int, error) {
	if err := i.rc.SetReadDeadline(time.Now().Add(userMCPUploadIdle)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		i.err = err
		return 0, err
	}
	n, err := i.r.Read(b)
	if err != nil && err != io.EOF {
		i.err = err
	}
	return n, err
}

// userMCPFiles are the files one start hands to the bot.
type userMCPFiles struct {
	paths  []string
	finish func(startErr error) // must be called once the start returns
	// cleanup removes paths, for a caller that is done with them itself.
	cleanup func()
}

// claimUserMCPUploads resolves the uploads argument. The uploads are spent only
// when the start succeeds, so a refused start can be retried without sending a
// large file again.
func (s *Server) claimUserMCPUploads(p userMCPPrincipal, args map[string]any) (userMCPFiles, error) {
	none := userMCPFiles{finish: func(error) {}, cleanup: func() {}}
	if len(p.chatFiles) > 0 {
		paths, cleanup, err := s.bot.StageChatFiles(p.chatID, p.chatFiles)
		if err != nil {
			return none, err
		}
		return userMCPFiles{paths: paths, cleanup: cleanup, finish: func(startErr error) {
			if startErr != nil {
				cleanup()
			}
		}}, nil
	}
	raw, ok := args["uploads"]
	if !ok || raw == nil {
		return none, nil
	}
	list, ok := raw.([]any)
	if !ok {
		return none, errors.New("uploads must be an array of upload ids")
	}
	ids := make([]string, 0, len(list))
	seen := map[string]bool{}
	for _, v := range list {
		id, ok := v.(string)
		if id = strings.TrimSpace(id); !ok || id == "" {
			return none, errors.New("uploads must be an array of upload ids")
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return s.claimUploadIDs(p, ids)
}

func (s *Server) claimUploadIDs(p userMCPPrincipal, ids []string) (userMCPFiles, error) {
	none := userMCPFiles{finish: func(error) {}, cleanup: func() {}}
	staged, err := s.mcpUploads.paths(p.ActorID, ids)
	if err != nil {
		return none, err
	}
	paths, cleanup, err := s.bot.LinkStagedUploads(staged)
	if err != nil {
		return none, err
	}
	return userMCPFiles{paths: paths, cleanup: cleanup, finish: func(startErr error) {
		if startErr != nil {
			cleanup()
			return
		}
		for _, id := range ids {
			s.mcpUploads.drop(id)
		}
	}}, nil
}
