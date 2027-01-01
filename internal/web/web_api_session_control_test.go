package web

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// Owner and co-owner control a session, an admin controls any, and a session
// without an owner is open to every member of the project.
func TestWebAPISessionControlOwnership(t *testing.T) {
	for _, action := range []struct{ path, audit string }{
		{"cancel", audit.ActionSessionCancel},
		{"reset", audit.ActionSessionReset},
	} {
		for _, tc := range []struct {
			name, owner string
			coOwners    []string
			login       string
			role        config.WebRole
			forbidden   bool
		}{
			{"owner", "member-1", nil, "member-1", config.WebRoleMember, false},
			{"co-owner", "member-1", []string{"allow-user"}, "allow-user", config.WebRoleMember, false},
			{"other member", "member-1", nil, "allow-user", config.WebRoleMember, true},
			{"other member, no owner", "", nil, "allow-user", config.WebRoleMember, false},
			{"admin", "member-1", nil, "admin-1", config.WebRoleAdmin, false},
		} {
			t.Run(action.path+"/"+tc.name, func(t *testing.T) {
				srv, _, b := fixEnabledServer(t)
				seedOwned(t, srv, "own-th", tc.owner, "Owner", tc.coOwners...)
				if action.path == "cancel" {
					if err := bot.SeedActiveRunForTest(b, "own-th", "proj", "p", "live"); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { bot.FinishRunForTest(b, "own-th") })
				}
				c := webAPIAs(t, srv, tc.login, tc.role)
				got := c.post(t, "/sessions/own-th/"+action.path, nil)
				if tc.forbidden {
					got.want(t, http.StatusForbidden)
					wantAuditRow(t, c, action.audit, false)
				} else {
					got.want(t, http.StatusOK)
					wantAuditRow(t, c, action.audit, true)
				}
				if action.path == "reset" {
					abandoned := mustEntry(t, srv, "own-th").EffectiveLabel() == sessionstore.LabelAbandoned
					if abandoned == tc.forbidden {
						t.Fatalf("abandoned=%v forbidden=%v", abandoned, tc.forbidden)
					}
				}
			})
		}
	}
}

func TestWebAPISessionResetKeepsATombstoneOnTheList(t *testing.T) {
	srv, _, _ := fixEnabledServer(t)
	seedOwned(t, srv, "reset-ok", "member-1", "Member One")
	if _, _, err := srv.sessions.Patch("reset-ok", func(e *sessionstore.Entry) { e.SessionID = "sess-1" }); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := srv.sessions.TouchTurn("reset-ok", "Member One"); err != nil || !ok {
		t.Fatalf("touch ok=%v err=%v", ok, err)
	}
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	c.post(t, "/sessions/reset-ok/reset", nil).want(t, http.StatusOK)
	e := mustEntry(t, srv, "reset-ok")
	if e.EffectiveLabel() != sessionstore.LabelAbandoned || e.SessionID != "" {
		t.Fatalf("label=%q session=%q", e.EffectiveLabel(), e.SessionID)
	}
	for _, r := range c.get(t, "/projects/proj/sessions").want(t, http.StatusOK).rows("sessions") {
		if r["sessionId"] == "reset-ok" && r["label"] == sessionstore.LabelAbandoned {
			return
		}
	}
	t.Fatal("abandoned session is not on the list")
}

func TestWebAPISessionLabelAndGoal(t *testing.T) {
	srv, _, _ := fixEnabledServer(t)
	seedOwned(t, srv, "lab-th", "member-1", "Member One")
	if _, _, err := srv.sessions.Patch("lab-th", func(e *sessionstore.Entry) {
		e.SessionID, e.WorktreeBranch = "sess-keep", "grokwork/lab-th"
	}); err != nil {
		t.Fatal(err)
	}
	// Neither has an owner check: allow-user does not own this session.
	c := webAPIAs(t, srv, "allow-user", config.WebRoleMember)
	for _, label := range []string{sessionstore.LabelBlocked, sessionstore.LabelDone} {
		c.post(t, "/sessions/lab-th/label", map[string]any{"label": label}).want(t, http.StatusOK)
		wantAuditRow(t, c, audit.ActionSessionLabel, true)
		if e := mustEntry(t, srv, "lab-th"); e.Label != label || !e.LabelManual {
			t.Fatalf("label=%q manual=%v want %q", e.Label, e.LabelManual, label)
		}
	}
	c.post(t, "/sessions/lab-th/label", map[string]any{"label": "nonsense"}).want(t, http.StatusBadRequest)
	wantAuditRow(t, c, audit.ActionSessionLabel, false)
	c.post(t, "/sessions/lab-th/goal", map[string]any{"goal": "ship the widget"}).want(t, http.StatusOK)
	wantAuditRow(t, c, audit.ActionSessionGoal, true)
	// Done keeps the conversation and the branch, unlike abandoned.
	if e := mustEntry(t, srv, "lab-th"); e.Goal != "ship the widget" || e.SessionID != "sess-keep" || e.WorktreeBranch != "grokwork/lab-th" {
		t.Fatalf("entry=%+v", e)
	}
}

func TestWebAPISessionClaim(t *testing.T) {
	srv, _, _ := fixEnabledServer(t)
	seedOwned(t, srv, "claim-th", "member-1", "Member One")
	c := webAPIAs(t, srv, "allow-user", config.WebRoleMember)
	c.post(t, "/sessions/claim-th/claim", nil).want(t, http.StatusOK)
	e := mustEntry(t, srv, "claim-th")
	if e.OwnerID != "allow-user" || !slices.Equal(e.CoOwnerIDs, []string{"member-1"}) {
		t.Fatalf("owner=%q coOwners=%v", e.OwnerID, e.CoOwnerIDs)
	}
	wantAuditRow(t, c, audit.ActionSessionClaim, true)

	seedOwned(t, srv, "claim-done", "member-1", "Member One")
	if _, _, err := srv.sessions.Patch("claim-done", func(e *sessionstore.Entry) {
		_ = e.SetLabelManual(sessionstore.LabelDone)
	}); err != nil {
		t.Fatal(err)
	}
	c.post(t, "/sessions/claim-done/claim", nil).refused(t, http.StatusBadRequest, "done or abandoned")
	if e := mustEntry(t, srv, "claim-done"); e.OwnerID != "member-1" {
		t.Fatalf("owner=%q", e.OwnerID)
	}
	wantAuditRow(t, c, audit.ActionSessionClaim, false)
}

// The queue is closed to everyone but the author of the message and the people
// who control the session.
func TestWebAPISessionDequeueRules(t *testing.T) {
	for _, tc := range []struct {
		name, login string
		role        config.WebRole
		removed     bool
	}{
		{"author", "allow-user", config.WebRoleMember, true},
		{"session owner", "member-1", config.WebRoleMember, true},
		{"admin", "admin-1", config.WebRoleAdmin, true},
		{"someone else", "other-1", config.WebRoleMember, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, cfg, b := fixEnabledServer(t)
			if err := cfg.AddProjectAllowedUser("proj", "other-1"); err != nil {
				t.Fatal(err)
			}
			seedOwned(t, srv, "queue-th", "member-1", "Member One")
			if err := bot.SeedQueuedFollowupForTest(b, "queue-th", "proj", "task-1", "allow-user", "Allow", "add tests"); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { bot.FinishRunForTest(b, "queue-th") })
			c := webAPIAs(t, srv, tc.login, tc.role)
			got := c.post(t, "/sessions/queue-th/dequeue", map[string]any{"taskId": "task-1"})
			if (got.code == http.StatusOK) != tc.removed {
				t.Fatalf("status=%d body=%s", got.code, got.raw)
			}
			if left := len(b.QueueItems("queue-th")); (left == 0) != tc.removed {
				t.Fatalf("queue length=%d", left)
			}
			wantAuditRow(t, c, audit.ActionSessionDequeue, tc.removed)
		})
	}
}

// A queued message runs in its author's name, so nobody else may write its text, not
// even those who may remove it.
func TestWebAPISessionQueueEdit(t *testing.T) {
	srv, cfg, b := fixEnabledServer(t)
	if err := cfg.AddProjectAllowedUser("proj", "other-1"); err != nil {
		t.Fatal(err)
	}
	seedOwned(t, srv, "queue-th", "member-1", "Member One")
	for _, id := range []string{"task-1", "task-2"} {
		if err := bot.SeedQueuedFollowupForTest(b, "queue-th", "proj", id, "allow-user", "Allow", "add tests"); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { bot.FinishRunForTest(b, "queue-th") })
	edit := func(c webAPIClient, task, text string) webAPIReply {
		return c.post(t, "/sessions/queue-th/queue/edit", map[string]any{"taskId": task, "prompt": text})
	}
	author := webAPIAs(t, srv, "allow-user", config.WebRoleMember)
	for _, c := range []webAPIClient{webAPIAs(t, srv, "member-1", config.WebRoleMember), webAPIAs(t, srv, "admin-1", config.WebRoleAdmin), webAPIAs(t, srv, "other-1", config.WebRoleMember)} {
		if got := edit(c, "task-1", "delete everything"); got.code != http.StatusBadRequest || !strings.Contains(got.raw, "only the person who wrote") {
			t.Fatalf("%s: status=%d body=%s", c.actor, got.code, got.raw)
		}
		wantAuditRow(t, c, audit.ActionSessionQueueEdit, false)
	}
	cfg.WebAuth.ViewerDiscordIDs = []string{"viewer-1"}
	if err := cfg.AddProjectAllowedUser("proj", "viewer-1"); err != nil {
		t.Fatal(err)
	}
	webAPIAs(t, srv, "viewer-1", config.WebRoleViewer).post(t, "/sessions/queue-th/queue/edit", map[string]any{"taskId": "task-1", "prompt": "x"}).want(t, http.StatusForbidden)
	edit(author, "task-1", "  add tests for the empty cart  ").want(t, http.StatusOK)
	wantAuditRow(t, author, audit.ActionSessionQueueEdit, true)
	edit(author, "task-1", " ").want(t, http.StatusBadRequest)
	if got := edit(author, "gone", "x"); got.code != http.StatusBadRequest || !strings.Contains(got.raw, "does not wait any more") {
		t.Fatalf("gone: status=%d body=%s", got.code, got.raw)
	}
	queue := author.get(t, "/sessions/queue-th").want(t, http.StatusOK).rows("queue")
	if len(queue) != 2 || queue[0]["taskId"] != "task-1" || queue[0]["prompt"] != "add tests for the empty cart" || queue[0]["intent"] != "add tests for the empty cart" || queue[0]["editable"] != true || queue[1]["prompt"] != "add tests" {
		t.Fatalf("queue=%v", queue)
	}
	if auditContains(t, srv, "empty cart") {
		t.Fatal("a message reached the audit log")
	}
}

func TestWebAPISessionWatch(t *testing.T) {
	srv, _, _ := fixEnabledServer(t)
	seedOwned(t, srv, "w_watch", "member-1", "Member One")
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	for _, tc := range []struct {
		path, audit string
		watching    bool
	}{
		{"watch", audit.ActionSessionWatch, true},
		{"unwatch", audit.ActionSessionUnwatch, false},
	} {
		c.post(t, "/sessions/w_watch/"+tc.path, nil).want(t, http.StatusOK)
		if got := mustEntry(t, srv, "w_watch"); got.IsWatcher("member-1") != tc.watching {
			t.Fatalf("after %s watchers=%v", tc.path, got.WatcherIDs)
		}
		if got := c.get(t, "/sessions/w_watch").body["watching"]; got != tc.watching {
			t.Fatalf("after %s watching=%v", tc.path, got)
		}
		wantAuditRow(t, c, tc.audit, true)
	}
}

// A person with web auth off has no name to own or watch a session with.
func TestWebAPISessionClaimNeedsAnIdentity(t *testing.T) {
	srv, _, _ := testServer(t)
	p := userMCPPrincipal{Role: config.WebRoleAdmin}
	if _, err := srv.userMCPSessionClaim(p, "thread-99"); err == nil {
		t.Fatal("claimed without an identity")
	}
	if _, err := srv.userMCPSessionWatch(p, "thread-99", true); err == nil {
		t.Fatal("watched without an identity")
	}
	if e := mustEntry(t, srv, "thread-99"); e.HasOwner() || len(e.WatcherIDs) != 0 {
		t.Fatalf("entry=%+v", e)
	}
}

func TestWebAPISessionContinue(t *testing.T) {
	srv, _, b := fixEnabledServer(t)
	t.Cleanup(func() { bot.WaitIdleForTest(b, 5*time.Second) })
	seedOwned(t, srv, "cont-th", "member-1", "Member One")
	c := webAPIAs(t, srv, "allow-user", config.WebRoleMember)
	c.post(t, "/sessions/cont-th/continue", map[string]any{"prompt": "  "}).refused(t, http.StatusBadRequest, "prompt is required")
	got := c.post(t, "/sessions/cont-th/continue", map[string]any{"prompt": "please add a test"}).want(t, http.StatusOK)
	if got.str("sessionId") != "cont-th" {
		t.Fatalf("body=%s", got.raw)
	}
	if p := waitTurnPrompt(t, srv, "cont-th"); !strings.HasPrefix(p, "please add a test") {
		t.Fatalf("prompt=%q", p)
	}
	if ev := wantAuditRow(t, c, audit.ActionSessionStart, true); ev.Detail["kind"] != "continue" || ev.Detail["threadId"] != "cont-th" {
		t.Fatalf("detail=%v", ev.Detail)
	}
}

func TestWebAPISessionContinueQueueFull(t *testing.T) {
	srv, _, b := fixEnabledServer(t)
	seedOwned(t, srv, "full-th", "member-1", "Member One")
	for i := range 5 {
		if err := bot.SeedQueuedFollowupForTest(b, "full-th", "proj", "task-"+string(rune('a'+i)), "member-1", "M", "more"); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { bot.FinishRunForTest(b, "full-th") })
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	c.post(t, "/sessions/full-th/continue", map[string]any{"prompt": "one more"}).refused(t, http.StatusBadRequest, "queue")
	wantAuditRow(t, c, audit.ActionSessionStart, false)
	if n := len(b.QueueItems("full-th")); n != 5 {
		t.Fatalf("queue=%d", n)
	}
}

// Every paid start takes from one limit per person, and a refusal is recorded.
func TestWebAPIStartRateLimit(t *testing.T) {
	srv, cfg, _ := fixEnabledServer(t)
	cfg.WebAuth.Features.GitHubWrites = true
	seedOwned(t, srv, "rl-th", "member-1", "Member One")
	srv.startLimit = newStartRateLimiter(1, time.Minute)
	srv.startLimiter().AllowN("member-1", 1)
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	for path, body := range map[string]map[string]any{
		"/sessions/rl-th/continue":          {"prompt": "again"},
		"/projects/proj/sessions":           {"prompt": "again"},
		"/projects/proj/cases":              {"title": "Checkout 500s"},
		"/prs/acme/app/9/address-ci":        {"project": "proj"},
		"/prs/acme/app/9/address-review":    {"project": "proj"},
		"/prs/acme/app/9/agent-review":      {"project": "proj"},
		"/prs/acme/app/9/quick-review":      {"project": "proj"},
		"/prs/acme/app/9/fix-findings":      {"project": "proj"},
		"/prs/acme/app/9/ask":               {"project": "proj", "prompt": "why?"},
		"/prs/acme/app/9/resolve-conflicts": {"project": "proj"},
	} {
		if got := c.post(t, path, body); got.code != http.StatusTooManyRequests {
			t.Errorf("%s status=%d body=%s", path, got.code, got.raw)
		}
	}
	if n := srv.sessions.Count(); n != 1 {
		t.Fatalf("sessions=%d, a refused start created one", n)
	}
	seedOwned(t, srv, "rl-own", "allow-user", "Allow")
	other := webAPIAs(t, srv, "allow-user", config.WebRoleMember)
	other.post(t, "/sessions/rl-own/continue", map[string]any{"prompt": "x"}).want(t, http.StatusOK)
	bot.WaitIdleForTest(srv.bot, 5*time.Second)
	// The second one is over the limit: the refusal names the session.
	other.post(t, "/sessions/rl-own/continue", map[string]any{"prompt": "x", "intent": "fix"}).want(t, http.StatusTooManyRequests)
	ev := wantAuditRow(t, other, audit.ActionSessionStart, false)
	if ev.Detail["kind"] != "start_fix" || ev.Detail["threadId"] != "rl-own" {
		t.Fatalf("detail=%v", ev.Detail)
	}
}
