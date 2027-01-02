package web

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/webpush"
)

const (
	pushParallel = 8
	// pushWaiting bounds what is on its way while a push service does not answer. The
	// inbox has every notice, so one that is dropped here is not lost.
	pushWaiting  = 500
	pushMaxPause = time.Minute
)

// webPush sends the notices of the inbox to browsers.
type webPush struct {
	store  *webpush.Store
	err    error // why there is no store
	client *webpush.Client
	slots  chan struct{}
	wait   atomic.Int64
	// pauses are the waits between tries; tests shorten them.
	pauses []time.Duration

	mu   sync.Mutex
	last map[string]pushResult // by device id, since the start
}

type pushResult struct {
	at  time.Time
	err error
}

func newWebPush(dataDir string) *webPush {
	p := &webPush{
		client: webpush.NewClient(nil),
		slots:  make(chan struct{}, pushParallel),
		pauses: []time.Duration{2 * time.Second, 15 * time.Second},
		last:   map[string]pushResult{},
	}
	if p.store, p.err = webpush.Open(dataDir); p.err != nil {
		// Everything else works without it, so this does not stop the server. The file
		// stays as it is, for somebody to repair.
		log.Printf("error: notices in the browser are off: %v", p.err)
	}
	return p
}

func (p *webPush) note(id string, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last[id] = pushResult{time.Now(), err}
}

func (p *webPush) result(id string) pushResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.last[id]
}

// pushOrigin is the address that notices lead to, and the contact that push services
// get. Browsers give push only to secure pages: https, or this machine itself.
func (s *Server) pushOrigin() string {
	u, err := url.Parse(strings.TrimSpace(s.cfg.WebPublicBaseURLValue()))
	if err != nil || u.Host == "" {
		return ""
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// pushOff says why nobody can use notices in the browser, or nothing.
func (s *Server) pushOff() string {
	switch {
	case !s.cfg.WebAuthEnabled():
		return "Notifications need web sign-in, which is off on this server."
	case !s.cfg.WebPushEnabled():
		return "Notifications are turned off on this server."
	case s.webPush.store == nil:
		return "Notifications are not available: their file on the server could not be read. The server’s log has the reason."
	case s.pushOrigin() == "":
		return "Notifications need a secure address. Set webPublicBaseURL on the server to one that starts with https."
	}
	return ""
}

// pushToBrowsers sends one notice to the person's devices. It never holds up the
// inbox: everything happens in the background.
func (s *Server) pushToBrowsers(actorID string, it inbox.Item) {
	if s.webPush == nil || s.pushOff() != "" {
		return
	}
	devices := s.webPush.store.List(actorID)
	if len(devices) == 0 {
		return
	}
	go func() {
		defer pushRecover()
		if !s.pushAllowed(actorID, it) {
			return
		}
		payload := s.pushPayload(it, s.inboxUnreadVisibleFor(actorID))
		for _, d := range devices {
			go s.deliverPush(actorID, d.ID, it, payload)
		}
	}()
}

// pushAllowed reads the person's role and project access as they are now.
func (s *Server) pushAllowed(actorID string, it inbox.Item) bool {
	role, ok := s.cfg.ResolveWebRoleForConfig(actorID)
	if !ok {
		return false
	}
	return it.Project == "" || s.userMCPBrowseEnsureProject(userMCPPrincipal{ActorID: actorID, Role: role}, it.Project) == nil
}

func pushRecover() {
	if rec := recover(); rec != nil {
		log.Printf("warn: web push panic: %v", rec)
	}
}

func (s *Server) deliverPush(actorID, id string, it inbox.Item, payload []byte) {
	defer pushRecover()
	p := s.webPush
	if p.wait.Add(1) > pushWaiting {
		p.wait.Add(-1)
		log.Printf("warn: web push device=%s: dropped, too many are waiting", id)
		return
	}
	defer p.wait.Add(-1)
	ctx := s.bot.Background()
	for try := 0; ; try++ {
		// Again on each try: the person can sign out or lose access in between.
		if s.pushOff() != "" || !s.pushAllowed(actorID, it) {
			return
		}
		d, ok := p.store.Current(actorID, id)
		if !ok {
			return
		}
		err := s.sendPush(ctx, d, payload)
		if err == nil || ctx.Err() != nil {
			return
		}
		answer, ok := errors.AsType[webpush.Error](err)
		if !ok || !answer.Temporary() || try >= len(p.pauses) {
			log.Printf("warn: web push device=%s service=%s: %v", id, d.Service, err)
			return
		}
		select {
		case <-time.After(min(max(p.pauses[try], answer.RetryAfter), pushMaxPause)):
		case <-ctx.Done():
			return
		}
	}
}

// sendPush makes one try, and removes a device whose subscription has ended.
func (s *Server) sendPush(ctx context.Context, d webpush.Device, payload []byte) error {
	p := s.webPush
	key, err := p.store.Key()
	if err != nil {
		return err
	}
	select {
	case p.slots <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	err = p.client.Send(ctx, key, s.pushOrigin(), d, payload)
	<-p.slots
	if answer, ok := errors.AsType[webpush.Error](err); ok && answer.Gone() {
		if err := p.store.RemoveEndpoint(d.Endpoint); err != nil {
			log.Printf("warn: web push device=%s: remove: %v", d.ID, err)
		}
		return err
	}
	p.note(d.ID, err)
	return err
}

// pushMessage is the format of Declarative Web Push. Safari shows it without our
// service worker; in other browsers static/sw.js reads the same message.
type pushMessage struct {
	WebPush      int              `json:"web_push"`
	Notification pushNotification `json:"notification"`
	AppBadge     *int             `json:"app_badge,omitempty"`
}

type pushNotification struct {
	Title    string `json:"title"`
	Body     string `json:"body,omitempty"`
	Navigate string `json:"navigate"`
	// Tag keeps a message that a retry sent twice from showing twice.
	Tag string `json:"tag"`
	// AppBadge is where the first version, in iOS 18.4, looks for it.
	AppBadge string `json:"app_badge,omitempty"`
}

func (s *Server) pushPayload(it inbox.Item, unread int) []byte {
	title, body := it.Subject, it.Body
	if it.Kind == inbox.KindMessage {
		body = "" // never the text of a message
	}
	return encodePush(pushNotification{
		Title:    s.pushText(it.Project, title, 120),
		Body:     s.pushText(it.Project, body, 160),
		Navigate: s.pushLink(it),
		Tag:      "notice-" + strconv.FormatInt(it.Seq, 10),
		AppBadge: strconv.Itoa(unread),
	}, &unread)
}

func encodePush(n pushNotification, unread *int) []byte {
	if n.Title == "" {
		n.Title = "Grok Work"
	}
	raw, err := json.Marshal(pushMessage{WebPush: 8030, Notification: n, AppBadge: unread})
	if err != nil {
		log.Printf("warn: web push: %v", err)
	}
	return raw
}

// pushText makes one short line without paths of this machine or secrets. It is cut
// last, or a part of either could stay.
func (s *Server) pushText(project, text string, limit int) string {
	text = s.bot.MaskSecrets(project, strings.ToValidUTF8(text, ""))
	return truncateRunes(strings.Join(strings.Fields(audit.ScrubPaths(text)), " "), limit)
}

// pushLink is the page that a notice is about, with the notice's number, so that the
// app marks it read. A link to another site leads to the inbox instead.
func (s *Server) pushLink(it inbox.Item) string {
	origin := s.pushOrigin()
	base, _ := url.Parse(origin + "/")
	to := &url.URL{Path: "/inbox"}
	if u, err := base.Parse(strings.TrimSpace(it.URL)); it.URL != "" && err == nil && u.Scheme == base.Scheme && u.Host == base.Host {
		to = u
	} else if it.URL == "" && it.UnitID != "" {
		to = &url.URL{Path: "/sessions/" + it.UnitID}
	}
	q := to.Query()
	q.Set("notice", strconv.FormatInt(it.Seq, 10))
	to.RawQuery = q.Encode()
	// An address this long is not one of our pages.
	if out := base.ResolveReference(to).String(); len(out) <= 1500 {
		return out
	}
	return fmt.Sprintf("%s/inbox?notice=%d", origin, it.Seq)
}

// pushCaller returns the session that may manage devices, or writes the refusal. One
// that came from a login token may not: the notices would go on after the token is
// revoked.
func (s *Server) pushCaller(w http.ResponseWriter, r *http.Request) *Session {
	why := s.pushOff()
	sess := sessionFromContext(r.Context())
	if why == "" && (sess == nil || sess.TokenLogin) {
		why = pushTokenLogin
	}
	if why != "" {
		writeUserAPIError(w, http.StatusForbidden, "forbidden", why)
		return nil
	}
	return sess
}

const pushTokenLogin = "You signed in with a login token. Sign in yourself to get notifications here."

func (s *Server) webAPIPush(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	off := s.pushOff()
	if sess := sessionFromContext(r.Context()); off == "" && (sess == nil || sess.TokenLogin) {
		off = pushTokenLogin
	}
	devices := []map[string]any{}
	out := map[string]any{"available": false, "devices": devices}
	if off != "" {
		out["reason"] = off
		writeUserAPIJSON(w, http.StatusOK, out)
		return
	}
	key, err := s.webPush.store.Key()
	if err != nil {
		log.Printf("error: web push key: %v", err)
		writeUserAPIError(w, http.StatusInternalServerError, "internal", "could not prepare notifications")
		return
	}
	pub, err := webpush.PublicKey(key)
	if err != nil {
		writeUserAPIError(w, http.StatusInternalServerError, "internal", "could not prepare notifications")
		return
	}
	for _, d := range s.webPush.store.List(p.ActorID) {
		row := map[string]any{"id": d.ID, "name": d.Name, "service": d.Service, "created": d.Created, "seen": d.Seen}
		if last := s.webPush.result(d.ID); !last.at.IsZero() {
			row["sent"] = last.at.UTC()
			if last.err != nil {
				row["problem"] = last.err.Error()
			}
		}
		devices = append(devices, row)
	}
	out["available"], out["publicKey"], out["origin"], out["devices"] = true, pub, s.pushOrigin(), devices
	writeUserAPIJSON(w, http.StatusOK, out)
}

func (s *Server) webAPIPushOn(w http.ResponseWriter, r *http.Request, _ userMCPPrincipal) {
	sess := s.pushCaller(w, r)
	if sess == nil {
		return
	}
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	name := truncateRunes(strings.Join(strings.Fields(strings.ToValidUTF8(argString(args, "name"), "")), " "), 40)
	if name == "" {
		name = "Browser"
	}
	d, added, err := s.webPush.store.Add(webpush.Device{
		ActorID: sess.DiscordUserID, Name: name, Session: webpush.SessionRef(sess.ID),
		Endpoint: argString(args, "endpoint"), P256dh: argString(args, "p256dh"), Auth: argString(args, "auth"),
	}, argString(args, "replaces"))
	if added || err != nil {
		detail := map[string]any{"source": webAPISource}
		if err == nil {
			detail["deviceId"], detail["service"] = d.ID, d.Service
		}
		s.auditSession(sess, "push.device.add", err, detail)
	}
	if errors.Is(err, webpush.ErrUnknown) {
		writeUserAPIError(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	if errors.Is(err, webpush.ErrSave) {
		log.Printf("error: web push: %v", err)
		writeUserAPIError(w, http.StatusInternalServerError, "internal", "could not save")
		return
	}
	if err != nil {
		writeUserAPIError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"id": d.ID})
}

// webAPIPushSeen is called when the app opens on a device that has a subscription. It
// returns the device's id, or an empty one when notices are off there.
func (s *Server) webAPIPushSeen(w http.ResponseWriter, r *http.Request, _ userMCPPrincipal) {
	sess := s.pushCaller(w, r)
	if sess == nil {
		return
	}
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	id, err := s.webPush.store.Seen(sess.DiscordUserID, argString(args, "endpoint"), webpush.SessionRef(sess.ID))
	if err != nil {
		log.Printf("warn: web push: %v", err)
		writeUserAPIError(w, http.StatusInternalServerError, "internal", "could not save")
		return
	}
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"id": id})
}

func (s *Server) webAPIPushRemove(w http.ResponseWriter, r *http.Request, _ userMCPPrincipal) {
	sess := s.pushCaller(w, r)
	if sess == nil {
		return
	}
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	id := argString(args, "id")
	err := s.webPush.store.Remove(sess.DiscordUserID, id)
	if errors.Is(err, webpush.ErrUnknown) {
		writeUserAPIError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	s.auditSession(sess, "push.device.remove", err, map[string]any{"deviceId": id, "source": webAPISource})
	if err != nil {
		writeUserAPIError(w, http.StatusInternalServerError, "internal", "could not save")
		return
	}
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// webAPIPushTest sends one message now, without retries, and says what the push
// service answered. That it took the message does not prove that the device shows it.
func (s *Server) webAPIPushTest(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	sess := s.pushCaller(w, r)
	if sess == nil {
		return
	}
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	d, ok := s.webPush.store.Current(sess.DiscordUserID, argString(args, "id"))
	if !ok {
		writeUserAPIError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	err := s.sendPush(r.Context(), d, encodePush(pushNotification{
		Title: "Test notification", Body: "Notifications work on " + d.Name + ".",
		Navigate: s.pushOrigin() + "/account", Tag: "test",
	}, new(s.inboxUnreadVisibleFor(p.ActorID))))
	out := map[string]any{"ok": err == nil, "service": d.Service}
	if err != nil {
		out["problem"] = err.Error()
		if answer, ok := errors.AsType[webpush.Error](err); ok && answer.Gone() {
			out["gone"] = true
		}
	}
	writeUserAPIJSON(w, http.StatusOK, out)
}

// pushSignedOut ends the notices on the device that signed out.
func (s *Server) pushSignedOut(sessionID string) {
	if s.webPush == nil || s.webPush.store == nil {
		return
	}
	if err := s.webPush.store.RemoveSession(webpush.SessionRef(sessionID)); err != nil {
		log.Printf("warn: web push: sign out: %v", err)
	}
}
