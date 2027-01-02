package web

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/apns"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/iosdevice"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const liveActivityTick = 2 * time.Second
const liveActivityStale = 2 * time.Minute

func (s *Server) startIOSPush() {
	if s == nil {
		return
	}
	s.ensureIOSDevices()
	if s.bot != nil && s.bot.Inbox() != nil {
		s.bot.Inbox().SetAfterAppend(s.onInboxAppend)
	}
	if s.cfg == nil || !s.cfg.APNsEnabled() {
		return
	}
	s.iosPushOnce.Do(func() {
		go s.liveActivityLoop()
	})
}

func (s *Server) liveActivityLoop() {
	ctx := context.Background()
	if s.bot != nil {
		ctx = s.bot.Background()
	}
	t := time.NewTicker(liveActivityTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.pushLiveActivities()
		}
	}
}

func (s *Server) apnsClient() *apns.Client {
	if s == nil || s.cfg == nil || !s.cfg.APNsEnabled() {
		return nil
	}
	snap := s.cfg.APNsSnapshot()
	s.apnsMu.Lock()
	defer s.apnsMu.Unlock()
	if s.apnsCli != nil && s.apnsFingerprint == apnsFingerprint(snap) {
		return s.apnsCli
	}
	key, err := apns.LoadKey(snap.KeyFile)
	if err != nil {
		log.Printf("warn: apns key: %v", err)
		s.apnsCli = nil
		return nil
	}
	cli := &apns.Client{
		TeamID: snap.TeamID, KeyID: snap.KeyID, BundleID: snap.BundleID,
		Sandbox: snap.Sandbox, Key: key,
	}
	if s.apnsHTTP != nil {
		cli.HTTP = s.apnsHTTP
	}
	if s.apnsHost != "" {
		cli.Host = s.apnsHost
	}
	s.apnsCli = cli
	s.apnsFingerprint = apnsFingerprint(snap)
	return cli
}

func apnsFingerprint(c config.APNsConfig) string {
	return c.TeamID + "\x00" + c.KeyID + "\x00" + c.BundleID + "\x00" + c.KeyFile + "\x00" + boolKey(c.Sandbox) + "\x00" + boolKey(c.Enabled)
}

func boolKey(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

func (s *Server) onInboxAppend(actorID string, it inbox.Item) {
	// Push after the durable write. Run off the notify path so a slow Apple
	// round-trip cannot delay Discord thread pings or DMs.
	go s.deliverInboxPush(actorID, it)
	s.pushToBrowsers(actorID, it)
}

func (s *Server) deliverInboxPush(actorID string, it inbox.Item) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("warn: apns inbox hook panic actor=%s: %v", actorID, rec)
		}
	}()
	cli := s.apnsClient()
	store := s.ensureIOSDevices()
	if cli == nil || store == nil {
		return
	}
	title, body := lockScreenCopy(s, it)
	badge := s.inboxUnreadVisibleFor(actorID)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	alert := apns.Alert{
		Title: title, Body: body, Badge: badge, Kind: it.Kind,
		URL: it.URL, UnitID: it.UnitID, Project: it.Project,
	}
	fillAlertFallback(&alert, it)
	for _, d := range store.ListActor(actorID) {
		err := cli.PushAlert(ctx, d.APNsToken, alert)
		if err != nil {
			log.Printf("warn: apns alert actor=%s: %v", actorID, err)
			if ae, ok := errors.AsType[apns.Error](err); ok && ae.Gone() {
				_ = store.DeleteAPNsToken(d.APNsToken)
			}
		}
	}
}

func fillAlertFallback(alert *apns.Alert, it inbox.Item) {
	if alert == nil {
		return
	}
	raw := strings.TrimSpace(it.URL)
	path := raw
	if i := strings.Index(raw, "://"); i >= 0 {
		if slash := strings.Index(raw[i+3:], "/"); slash >= 0 {
			path = raw[i+3+slash:]
		} else {
			path = ""
		}
	}
	if q := strings.IndexByte(path, '?'); q >= 0 {
		path = path[:q]
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch it.Kind {
	case inbox.KindReviewRequested, inbox.KindPRReady, inbox.KindMergeFailed, inbox.KindDeepReview:
		if len(parts) >= 4 && parts[0] == "prs" {
			alert.Owner = parts[1]
			alert.Repo = parts[2]
			if n, err := strconv.Atoi(parts[3]); err == nil {
				alert.Number = n
			}
		}
		if alert.Owner == "" || alert.Repo == "" || alert.Number <= 0 {
			parseReviewSubject(alert, it.Subject)
		}
	case "deploy.done":
		if len(parts) >= 4 && parts[0] == "projects" && parts[2] == "deploys" {
			alert.RunID = parts[3]
		}
		if alert.RunID == "" {
			alert.RunID = deployRunIDIn(it.UnitID, it.Subject, it.Body, it.URL)
		}
	}
}

func parseReviewSubject(alert *apns.Alert, subject string) {
	// The pull request is the last word.
	_, ref, ok := strings.CutLast(strings.TrimSpace(subject), " ")
	if !ok {
		return
	}
	ownerRepo, num, ok := strings.Cut(ref, "#")
	if !ok {
		return
	}
	owner, repo, ok := strings.Cut(ownerRepo, "/")
	if !ok || owner == "" || repo == "" {
		return
	}
	n, err := strconv.Atoi(num)
	if err != nil || n <= 0 {
		return
	}
	alert.Owner, alert.Repo, alert.Number = owner, repo, n
}

func deployRunIDIn(parts ...string) string {
	for _, part := range parts {
		for _, field := range strings.FieldsFunc(part, func(r rune) bool {
			return r == '/' || r == ' ' || r == '<' || r == '>' || r == '?' || r == '\n'
		}) {
			if strings.HasPrefix(field, "d_") && len(field) == 34 {
				return field
			}
		}
	}
	return ""
}

func lockScreenCopy(s *Server, it inbox.Item) (title, body string) {
	title = strings.TrimSpace(it.Subject)
	body = strings.TrimSpace(it.Body)
	if s != nil && s.sessions != nil && strings.TrimSpace(it.UnitID) != "" {
		if e, ok := s.sessions.Get(it.UnitID); ok && strings.TrimSpace(e.CaseKey) != "" {
			title = e.CaseKey
			label := strings.TrimSpace(e.CustomerTitle)
			if label == "" {
				label = strings.TrimSpace(e.Goal)
			}
			if label == "" {
				label = body
			}
			body = truncateRunes(label, 80)
			return title, body
		}
	}
	if title == "" {
		title = "Grok Work"
	}
	body = truncateRunes(body, 80)
	return title, body
}

func (s *Server) pushLiveActivities() {
	cli := s.apnsClient()
	store := s.ensureIOSDevices()
	if cli == nil || store == nil {
		return
	}
	now := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	for _, d := range store.Focused() {
		state, idle := s.liveActivityState(d)
		event := "update"
		if idle {
			event = "end"
		}
		key := d.ActorID + "\x00" + d.DeviceID
		fp := liveActivityFingerprint(state)
		if !idle && s.livePushUnchanged(key, fp) {
			continue
		}
		err := cli.PushLiveActivity(ctx, d.LiveActivityToken, apns.LiveActivity{
			Event:        event,
			ContentState: state,
			Timestamp:    now.Unix(),
			StaleDate:    now.Add(liveActivityStale).Unix(),
		})
		if err != nil {
			log.Printf("warn: apns live activity actor=%s: %v", d.ActorID, err)
			if ae, ok := errors.AsType[apns.Error](err); ok && ae.Gone() {
				_ = store.DeleteAPNsToken(d.LiveActivityToken)
			}
			continue
		}
		s.rememberLivePush(key, fp)
		if idle {
			_ = store.ClearFocus(d.ActorID, d.DeviceID)
			s.forgetLivePush(key)
		}
	}
}

func liveActivityFingerprint(state map[string]any) string {
	stable := maps.Clone(state)
	delete(stable, "elapsed")
	raw, err := json.Marshal(stable)
	if err != nil {
		return ""
	}
	return string(raw)
}

func (s *Server) livePushUnchanged(key, fp string) bool {
	if s == nil || fp == "" {
		return false
	}
	s.livePushMu.Lock()
	defer s.livePushMu.Unlock()
	return s.livePushLast[key] == fp
}

func (s *Server) rememberLivePush(key, fp string) {
	if s == nil || fp == "" {
		return
	}
	s.livePushMu.Lock()
	defer s.livePushMu.Unlock()
	if s.livePushLast == nil {
		s.livePushLast = map[string]string{}
	}
	s.livePushLast[key] = fp
}

func (s *Server) forgetLivePush(key string) {
	if s == nil {
		return
	}
	s.livePushMu.Lock()
	defer s.livePushMu.Unlock()
	delete(s.livePushLast, key)
}

func (s *Server) inboxUnreadVisibleFor(actorID string) int {
	if s == nil || s.bot == nil || s.bot.Inbox() == nil || strings.TrimSpace(actorID) == "" {
		return 0
	}
	store := s.bot.Inbox()
	items, err := store.List(actorID)
	if err != nil {
		return 0
	}
	cur := store.ReadCursor(actorID)
	n := 0
	role := config.WebRoleViewer
	if s.cfg != nil {
		if r, ok := s.cfg.ResolveWebRoleForConfig(actorID); ok {
			role = r
		}
	}
	p := userMCPPrincipal{ActorID: actorID, Role: role}
	for _, it := range items {
		if !cur.Unread(it.Seq) {
			continue
		}
		if strings.TrimSpace(it.Project) != "" {
			if err := s.userMCPBrowseEnsureProject(p, it.Project); err != nil {
				continue
			}
		}
		n++
	}
	return n
}

func (s *Server) liveActivityState(d iosdevice.Device) (map[string]any, bool) {
	sessionID := strings.TrimSpace(d.FocusSessionID)
	ent := sessionstore.Entry{}
	if s.sessions != nil {
		if e, ok := s.sessions.Get(sessionID); ok {
			ent = e
		}
	}
	rt := bot.SessionRuntimeInfo{}
	if s.bot != nil {
		rt = s.bot.SessionRuntime(sessionID)
	}
	goal := strings.TrimSpace(ent.Goal)
	phase := strings.TrimSpace(ent.CasePhase())
	if phase == "" {
		phase = strings.TrimSpace(rt.Phases)
	}
	idle := !rt.Running && rt.QueueLen == 0
	stateName := "idle"
	if rt.Running {
		stateName = "running"
	} else if rt.QueueLen > 0 {
		stateName = "queued"
	}
	state := map[string]any{
		"sessionId": sessionID,
		"project":   ent.Project,
		"goal":      goal,
		"caseKey":   ent.CaseKey,
		"phase":     phase,
		"activity":  rt.Activity,
		"elapsed":   rt.Elapsed,
		"queueLen":  rt.QueueLen,
		"label":     ent.EffectiveLabel(),
		"state":     stateName,
		"stale":     false,
	}
	if !rt.StartedAt.IsZero() {
		state["startedAt"] = rt.StartedAt.UTC().Format(time.RFC3339)
	}
	return state, idle
}
