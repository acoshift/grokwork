package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/acoshift/grokwork/internal/atomicfile"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
)

const (
	avatarMaxBytes = 2 << 20
	avatarTimeout  = 10 * time.Second
	avatarRetry    = 6 * time.Hour
	avatarFetches  = 4 // at the same time, for all accounts
)

// avatarTransport is how pictures are fetched. Tests replace it, so that none of
// them reaches the network.
var avatarTransport http.RoundTripper = http.DefaultTransport

// avatarStore keeps grokwork's own copy of each account's profile picture, so that
// browsers never ask the login providers for one.
//
// A file's name holds all there is to know of it: hashes of the account, of the
// address it came from, and of its bytes.
type avatarStore struct {
	dir    string
	client *http.Client
	slots  chan struct{}
	rev    atomic.Uint64 // moves with each new picture

	mu      sync.Mutex
	copies  map[string]avatarCopy // by hash of the account
	running map[string]string     // by account, the address that is wanted
	failed  map[string]time.Time  // by account and address
}

type avatarCopy struct {
	source  string // hash of the address
	version string // hash of the bytes
}

func newAvatarStore(dataDir string) *avatarStore {
	a := &avatarStore{
		dir:     filepath.Join(dataDir, "avatars"),
		client:  newAvatarClient(avatarTransport),
		slots:   make(chan struct{}, avatarFetches),
		copies:  map[string]avatarCopy{},
		running: map[string]string{},
		failed:  map[string]time.Time{},
	}
	files, _ := os.ReadDir(a.dir)
	for _, f := range files {
		if parts := strings.Split(f.Name(), "."); len(parts) == 3 && len(parts[0]) == 64 {
			a.copies[parts[0]] = avatarCopy{source: parts[1], version: parts[2]}
		}
	}
	return a
}

// newAvatarClient follows no redirect: the next address would need the same check
// as the first, and no provider sends one.
func newAvatarClient(rt http.RoundTripper) *http.Client {
	return &http.Client{
		Transport:     rt,
		Timeout:       avatarTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// avatarSource checks the address of a picture, and says which provider it is from.
// Only the hosts that the providers serve pictures from are ever asked. Discord's
// stand-in for people without a picture is not one.
func avatarSource(raw string) (u *url.URL, provider string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return nil, "", false
	}
	switch host := strings.ToLower(u.Hostname()); {
	case host == "cdn.discordapp.com":
		return u, config.ActorKindDiscord, !strings.HasPrefix(u.Path, "/embed/")
	case host == "avatars.githubusercontent.com":
		return u, config.ActorKindGitHub, true
	case strings.HasSuffix(host, ".googleusercontent.com"):
		return u, config.ActorKindGoogle, true
	}
	return nil, "", false
}

// avatarFetchURL asks for 256 pixels, which the largest place needs on a phone, and
// for a still picture from Discord.
func avatarFetchURL(u *url.URL, provider string) string {
	big := *u
	q := big.Query()
	switch provider {
	case config.ActorKindDiscord:
		if name, ok := strings.CutSuffix(big.Path, ".gif"); ok {
			big.Path = name + ".png"
		}
		q.Set("size", "256")
	case config.ActorKindGitHub:
		q.Set("s", "256")
	case config.ActorKindGoogle:
		if path, ok := strings.CutSuffix(big.Path, "=s96-c"); ok {
			big.Path = path + "=s256-c"
		}
	}
	big.RawQuery = q.Encode()
	return big.String()
}

func avatarHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// version is that of the copy, or "" when there is none.
func (a *avatarStore) version(account string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.copies[avatarHash(account)].version
}

// read returns the picture with its type and version.
func (a *avatarStore) read(account string) (body []byte, ctype, version string, err error) {
	key := avatarHash(account)
	a.mu.Lock()
	c, ok := a.copies[key]
	a.mu.Unlock()
	if !ok {
		return nil, "", "", os.ErrNotExist
	}
	body, err = os.ReadFile(a.path(key, c))
	if err != nil {
		return nil, "", "", err
	}
	if ctype = ghpr.SniffImageType(body); ctype == "" {
		return nil, "", "", ghpr.ErrNotImage
	}
	return body, ctype, c.version, nil
}

func (a *avatarStore) path(key string, c avatarCopy) string {
	return filepath.Join(a.dir, key+"."+c.source+"."+c.version)
}

// refresh fetches the picture again, in the background. It is for a sign-in: the
// address can be the same while the picture is a new one.
func (a *avatarStore) refresh(account, raw string) {
	if _, _, ok := avatarSource(raw); ok {
		a.start(account, raw)
	}
}

// want fetches the picture in the background unless there is a copy from this
// address, or the last try failed not long ago.
func (a *avatarStore) want(account, raw string) {
	if _, _, ok := avatarSource(raw); !ok {
		return
	}
	a.mu.Lock()
	failed := time.Since(a.failed[account+" "+raw]) < avatarRetry
	a.mu.Unlock()
	if !failed && !a.isFrom(account, raw) {
		a.start(account, raw)
	}
}

// isFrom says if the copy came from this address. An older one stays when the
// address of a new picture does not answer.
func (a *avatarStore) isFrom(account, raw string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.copies[avatarHash(account)].source == avatarHash(raw)[:16]
}

func (a *avatarStore) start(account, raw string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, busy := a.running[account]
	a.running[account] = raw
	if !busy {
		go a.run(account, raw)
	}
}

func (a *avatarStore) run(account, raw string) {
	for {
		a.slots <- struct{}{}
		err := a.load(account, raw)
		<-a.slots

		a.mu.Lock()
		if err != nil {
			a.failed[account+" "+raw] = time.Now()
		} else {
			delete(a.failed, account+" "+raw)
		}
		next := a.running[account]
		if next == raw {
			delete(a.running, account)
		}
		a.mu.Unlock()
		if err != nil {
			log.Printf("warn: picture of %s: %v", account, err)
		}
		if next == raw {
			return
		}
		raw = next
	}
}

// load replaces the copy, and leaves the old one when anything goes wrong.
func (a *avatarStore) load(account, raw string) error {
	body, err := a.fetch(raw)
	if err != nil {
		return err
	}
	key := avatarHash(account)
	c := avatarCopy{source: avatarHash(raw)[:16], version: avatarHash(string(body))[:16]}
	a.mu.Lock()
	old := a.copies[key]
	a.mu.Unlock()
	if c == old {
		return nil
	}
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		return errors.New("could not make the folder")
	}
	if err := atomicfile.Write(a.path(key, c), body, 0o600); err != nil {
		return errors.New("could not write the copy")
	}
	a.mu.Lock()
	a.copies[key] = c
	a.mu.Unlock()
	if old != (avatarCopy{}) {
		_ = os.Remove(a.path(key, old))
	}
	if c.version != old.version {
		a.rev.Add(1)
	}
	return nil
}

func (a *avatarStore) fetch(raw string) ([]byte, error) {
	u, provider, ok := avatarSource(raw)
	if !ok {
		return nil, errors.New("not a provider's address")
	}
	ctx, cancel := context.WithTimeout(context.Background(), avatarTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, avatarFetchURL(u, provider), nil)
	if err != nil {
		return nil, err
	}
	res, err := a.client.Do(req)
	if err != nil {
		// The text of a url.Error has the address.
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err
		}
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, avatarMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > avatarMaxBytes {
		return nil, errors.New("too large")
	}
	if ghpr.SniffImageType(body) == "" {
		return nil, ghpr.ErrNotImage
	}
	return body, nil
}

// seesPerson says if the viewer may see an account's picture: their own, and those of
// people who share a project with them. Admins see all.
func (s *Server) seesPerson(p userMCPPrincipal, account string) bool {
	if config.RoleAtLeast(p.Role, config.WebRoleAdmin) || account == p.ActorID {
		return true
	}
	role, ok := s.cfg.ResolveWebRoleForConfig(account)
	return ok && slices.ContainsFunc(s.cfg.ProjectsVisibleTo(p.ActorID, p.Role), func(project string) bool {
		return s.cfg.CanAccessProject(project, account, role)
	})
}

// userAPIPictures lists the accounts that have a picture. One that was stored before
// grokwork kept copies is fetched now, and is in the list the next time.
func (s *Server) userAPIPictures(w http.ResponseWriter, _ *http.Request, p userMCPPrincipal) {
	rows := []map[string]any{}
	for _, u := range s.webUsers.withPicture() {
		id := u.DiscordUserID
		if s.identity.Canonical(id) != id || !s.seesPerson(p, id) {
			continue
		}
		s.avatars.want(id, u.AvatarURL)
		version := s.avatars.version(id)
		if version == "" {
			continue
		}
		row := map[string]any{"id": id, "version": version}
		if login, _, ok := s.identity.GitHubFor(id); ok {
			row["githubLogin"] = login
		}
		rows = append(rows, row)
	}
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"people": rows})
}

// userAPIPicture serves one picture. Everything that the viewer gets no picture for
// has the same answer.
func (s *Server) userAPIPicture(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	id := strings.TrimSpace(r.PathValue("id"))
	if config.IsDiscordActor(id) {
		id = config.ActorSubject(id)
	}
	id = s.identity.Canonical(id)
	u, known := s.webUsers.Get(id)
	if _, _, ok := avatarSource(u.AvatarURL); !known || !ok || !s.seesPerson(p, id) {
		s.writeUserAPIResult(w, errUserMCPNotFound, nil)
		return
	}
	body, ctype, version, err := s.avatars.read(id)
	if err != nil {
		s.writeUserAPIResult(w, errUserMCPNotFound, nil)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-cache")
	if r.URL.Query().Get("v") == version {
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	_, _ = w.Write(body)
}
