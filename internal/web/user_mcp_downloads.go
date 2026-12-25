package web

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// Session files for user MCP clients. Like uploads, the bytes stay out of the
// model's context: the agent asks for a one-time URL and fetches it with curl.
const (
	userMCPDownloadTTL = 10 * time.Minute
	// userMCPDownloadMaxOpen lets one agent ask for every artifact of a session
	// (history keeps at most 50) before it runs the first command. Past it the
	// call is refused: dropping the oldest link would make a command the agent
	// already holds fail later with a plain 404.
	userMCPDownloadMaxOpen = 50
	// userMCPDownloadIdle bounds how long a client may take no bytes, so a dead
	// connection does not hold its link. The server has no WriteTimeout.
	userMCPDownloadIdle = 30 * time.Second
)

// userMCPDownload is a link to a session file or, with project set, to the
// project storage object called name.
type userMCPDownload struct {
	project   string
	p         userMCPPrincipal // Role is resolved again when the link is used
	sessionID string
	source    string
	turn      int
	name      string
	file      os.FileInfo // the file the link was made for
	sending   bool
	expire    *time.Timer
}

// userMCPDownloads is keyed by link id. The zero value is ready to use.
type userMCPDownloads struct {
	mu sync.Mutex
	m  map[string]*userMCPDownload
}

func (d *userMCPDownloads) create(dl userMCPDownload) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	open := 0
	for _, o := range d.m {
		if o.p.ActorID == dl.p.ActorID {
			open++
		}
	}
	if open >= userMCPDownloadMaxOpen {
		return "", fmt.Errorf("you already have %d unused download links; use them or wait for them to expire", open)
	}
	if d.m == nil {
		d.m = map[string]*userMCPDownload{}
	}
	id := rand.Text()
	dl.expire = time.AfterFunc(userMCPDownloadTTL, func() { d.drop(id) })
	d.m[id] = &dl
	return id, nil
}

func (d *userMCPDownloads) drop(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if dl := d.m[id]; dl != nil {
		dl.expire.Stop()
		delete(d.m, id)
	}
}

func (d *userMCPDownloads) get(id string) (userMCPDownload, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if dl := d.m[id]; dl != nil {
		return *dl, true
	}
	return userMCPDownload{}, false
}

// begin claims the link for one transfer. busy means another one holds it.
func (d *userMCPDownloads) begin(id string) (ok, busy bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	dl := d.m[id]
	if dl == nil || dl.sending {
		return false, dl != nil
	}
	dl.sending = true
	return true, false
}

// abort lets the link be used again after a transfer that was cut off.
func (d *userMCPDownloads) abort(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if dl := d.m[id]; dl != nil {
		dl.sending = false
	}
}

func (s *Server) userMCPSessionFileGet(ctx context.Context, p userMCPPrincipal, args map[string]any) (any, error) {
	sessionID := strings.TrimSpace(argString(args, "sessionId"))
	if _, _, err := s.userMCPLoadVisibleSession(p, sessionID); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(argString(args, "name"))
	if name == "" {
		return nil, errors.New("name is required")
	}
	source := cmp.Or(strings.TrimSpace(argString(args, "source")), sessionFileArtifact)
	turn := 0
	switch source {
	case sessionFileArtifact, sessionFileRun:
	case sessionFileTurn:
		if turn, _ = opsArgInt(args, "turn"); turn < 1 {
			return nil, errors.New("turn is required with source turn: use the turn's n from session_get")
		}
	default:
		return nil, errors.New("source must be artifact, turn, or run")
	}
	f, meta, err := s.openSessionFile(p, sessionID, source, turn, name)
	if err != nil {
		return nil, errors.New("file not found: use a name and source that session_get lists")
	}
	fi, err := f.Stat()
	f.Close()
	if err != nil {
		return nil, errors.New("could not read the file")
	}
	expires := time.Now().Add(userMCPDownloadTTL)
	id, err := s.mcpDownloads.create(userMCPDownload{
		p: p, sessionID: sessionID, source: source, turn: turn, name: meta.Name, file: fi,
	})
	if err != nil {
		return nil, err
	}
	// The link is audited, not the transfer: it is made once, by a caller with a
	// token, while a transfer can be cut off and run again.
	detail := map[string]any{"threadId": sessionID, "file": source, "size": fi.Size()}
	if turn > 0 {
		detail["turn"] = turn
	}
	s.auditUserP(p, audit.ActionSessionFileLink, nil, detail)
	url := s.userMCPPublicURL(ctx, "/mcp/user/downloads/"+id)
	return map[string]any{
		"url":         url,
		"method":      http.MethodGet,
		"command":     "curl --fail-with-body -o '" + shellSafeFileName(meta.Name) + "' '" + url + "'",
		"name":        meta.Name,
		"size":        fi.Size(),
		"contentType": sessionFileType(meta),
		"expiresAt":   expires.UTC().Format(time.RFC3339),
	}, nil
}

// shellSafeFileName is the local name in the curl command. An agent chose the
// original, so only letters, digits, and "._-" stay. No name can end the quotes,
// read as an option, leave the current directory, or be a dotfile there.
func shellSafeFileName(name string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case r == unicode.ReplacementChar:
			return '_'
		case unicode.IsLetter(r), unicode.IsMark(r), unicode.IsDigit(r), strings.ContainsRune("._-", r):
			return r
		}
		return '_'
	}, name)
	return cmp.Or(strings.TrimLeft(name, ".-"), "download")
}

// getUserMCPDownload sends the file of one session_file_get URL. The id stands in
// for the token of the person who asked, so everything that person needs is
// checked again. Whatever is missing, the answer is the same 404.
func (s *Server) getUserMCPDownload(w http.ResponseWriter, r *http.Request) {
	setDownloadOnlyHeaders(w.Header())
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	notFound := func() { http.Error(w, "download not found or expired", http.StatusNotFound) }

	id := r.PathValue("id")
	dl, ok := s.mcpDownloads.get(id)
	if !ok || !s.userMCPEnabled() || !s.loginTokens.Active(dl.p.TokenID) {
		notFound()
		return
	}
	p := dl.p
	tool := usermcp.ToolSessionFileGet
	if dl.project != "" {
		tool = usermcp.ToolFilesDownload
	}
	if p.Role, ok = s.cfg.ResolveWebRoleForConfig(p.ActorID); !ok || !usermcp.ToolAllowed(tool, s.userMCPGates(p)) {
		notFound()
		return
	}
	if dl.project != "" {
		s.sendStorageDownload(w, r, id, dl, p)
		return
	}
	f, meta, err := s.openSessionFile(p, dl.sessionID, dl.source, dl.turn, dl.name)
	if err != nil {
		notFound()
		return
	}
	defer f.Close()
	// A later run can bring another file with the same name.
	fi, err := f.Stat()
	if err != nil || !os.SameFile(fi, dl.file) || fi.Size() != dl.file.Size() || !fi.ModTime().Equal(dl.file.ModTime()) {
		notFound()
		return
	}

	if r.Method == http.MethodHead {
		setDownloadFileHeaders(w.Header(), meta.Name, sessionFileType(meta), fi.Size())
		return
	}
	if !s.claimDownload(w, id) {
		return
	}
	setDownloadFileHeaders(w.Header(), meta.Name, sessionFileType(meta), fi.Size())
	s.sendDownload(w, id, f, fi.Size())
}

func setDownloadFileHeaders(h http.Header, name, contentType string, size int64) {
	h.Set("Content-Type", contentType)
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Content-Length", fmt.Sprint(size))
}

// claimDownload takes the link for one transfer, or answers why it cannot.
func (s *Server) claimDownload(w http.ResponseWriter, id string) bool {
	ok, busy := s.mcpDownloads.begin(id)
	switch {
	case ok:
	case busy:
		http.Error(w, "this URL is being downloaded; if that was cut off, try again in a moment", http.StatusConflict)
	default:
		http.Error(w, "download not found or expired", http.StatusNotFound)
	}
	return ok
}

// sendDownload sends the file of a claimed link and spends the link once all of
// it is out.
func (s *Server) sendDownload(w http.ResponseWriter, id string, f io.Reader, size int64) {
	// Always the whole file: with ranges, "downloaded once" would have no meaning.
	rc := http.NewResponseController(w)
	n, err := io.Copy(&idleTimeoutWriter{w: w, rc: rc}, io.LimitReader(f, size))
	if err == nil && n < size {
		err = io.ErrUnexpectedEOF
	}
	if err == nil {
		// The tail can still be in the server's buffer.
		if err = rc.Flush(); errors.Is(err, http.ErrNotSupported) {
			err = nil
		}
	}
	if err != nil {
		s.mcpDownloads.abort(id)
		log.Printf("warn: user mcp download was cut off after %d of %d bytes", n, size)
		return
	}
	s.mcpDownloads.drop(id)
	// The deadline belongs to the connection, which may serve another request.
	_ = rc.SetWriteDeadline(time.Time{})
}

// idleTimeoutWriter moves the connection's write deadline forward on every write.
type idleTimeoutWriter struct {
	w  io.Writer
	rc *http.ResponseController
}

func (i *idleTimeoutWriter) Write(b []byte) (int, error) {
	if err := i.rc.SetWriteDeadline(time.Now().Add(userMCPDownloadIdle)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return 0, err
	}
	return i.w.Write(b)
}
