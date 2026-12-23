package web

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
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
	for _, d := range store.ListActor(actorID) {
		err := cli.PushAlert(ctx, d.APNsToken, apns.Alert{
			Title: title, Body: body, Badge: badge, Kind: it.Kind,
			URL: it.URL, UnitID: it.UnitID, Project: it.Project,
		})
		if err != nil {
			log.Printf("warn: apns alert actor=%s: %v", actorID, err)
			if ae, ok := errors.AsType[apns.Error](err); ok && ae.Gone() {
				_ = store.DeleteAPNsToken(d.APNsToken)
			}
		}
	}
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
	title := strings.TrimSpace(ent.Goal)
	if key := strings.TrimSpace(ent.CaseKey); key != "" {
		if ct := strings.TrimSpace(ent.CustomerTitle); ct != "" {
			title = key + " · " + truncateRunes(ct, 40)
		} else {
			title = key + " · " + truncateRunes(title, 40)
		}
	} else {
		title = truncateRunes(title, 48)
	}
	idle := !rt.Running && rt.QueueLen == 0
	state := map[string]any{
		"sessionId": sessionID,
		"project":   ent.Project,
		"title":     title,
		"caseKey":   ent.CaseKey,
		"phases":    rt.Phases,
		"activity":  rt.Activity,
		"elapsed":   rt.Elapsed,
		"queueLen":  rt.QueueLen,
		"running":   rt.Running,
		"label":     ent.EffectiveLabel(),
		"idle":      idle,
	}
	if !rt.StartedAt.IsZero() {
		state["startedAt"] = rt.StartedAt.UTC().Format(time.RFC3339)
	}
	return state, idle
}
