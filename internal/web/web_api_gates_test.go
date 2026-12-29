package web

import (
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

type webAPIWrite struct {
	path string
	// feature is what turns the route on, or empty when only the role counts.
	feature string
	body    map[string]any
}

// webAPIWrites are the writes on one project, one session of it, and one pull
// request of it, each with a body that is valid.
func webAPIWrites(project, session, pr string) []webAPIWrite {
	p, s := "/projects/"+project, "/sessions/"+session
	in := func(kv ...string) map[string]any {
		out := map[string]any{"project": project}
		for i := 0; i < len(kv); i += 2 {
			out[kv[i]] = kv[i+1]
		}
		return out
	}
	const sha = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	return []webAPIWrite{
		{p + "/sessions", "startSessions", in("prompt", "do it")},
		{p + "/cases", "startSessions", in("title", "Checkout 500s")},
		{p + "/commits/" + sha + "/review", "startSessions", in()},
		{p + "/issues", "githubWrites", in("kind", "bug", "title", "t", "body", "b")},
		{p + "/issues/7/comments", "githubWrites", in("body", "b")},
		{p + "/issues/7/close", "githubWrites", in("body", "b")},
		{p + "/actions/dispatch", "githubWrites", in("workflow", ".github/workflows/deploy.yml", "ref", "main")},
		{p + "/commits/fetch", "", in()},
		{p + "/commits/cherrypick", "", in("target", "staging", "sha", sha)},
		{p + "/commits/force-push", "", in("target", "staging", "sha", sha)},
		{p + "/commits/" + sha + "/revert", "", in("target", "staging")},
		{p + "/code/fetch", "", in()},
		{p + "/schedules", "startSessions", in("name", "n")},
		{p + "/schedules/sch_1", "startSessions", in("name", "n")},
		{p + "/schedules/sch_1/pause", "startSessions", in()},
		{p + "/schedules/sch_1/resume", "startSessions", in()},
		{p + "/schedules/sch_1/run", "startSessions", in()},
		{p + "/schedules/sch_1/delete", "startSessions", in()},
		{p + "/memory-suggestions", "startSessions", in()},
		{p + "/checks/c_0123456789abcdef/stop", "startSessions", in()},
		{p + "/checks-file", "startSessions", in("repo", "x")},
		{p + "/memory-suggestions/sg_1/keep", "startSessions", in("name", "n", "description", "d", "body", "b")},
		{p + "/memory-suggestions/sg_1/reject", "startSessions", in()},

		{s + "/continue", "startSessions", in("prompt", "go on")},
		{s + "/cancel", "startSessions", in()},
		{s + "/reset", "startSessions", in()},
		{s + "/dequeue", "startSessions", in("taskId", "task-1")},
		{s + "/label", "startSessions", in("label", "done")},
		{s + "/verify", "startSessions", in()},
		{s + "/ship", "startSessions", in("anyway", "true")},
		{s + "/goal", "startSessions", in("goal", "new goal")},
		{s + "/claim", "startSessions", in()},
		{s + "/watch", "", in()},
		{s + "/unwatch", "", in()},
		{s + "/case/escalate", "startSessions", in()},
		{s + "/case/answer", "startSessions", in()},
		{s + "/case/close", "startSessions", in("resolution", "fixed")},
		{s + "/case/reopen", "startSessions", in()},
		{s + "/case/customer-update", "startSessions", in("text", "hello")},
		{s + "/case/link", "startSessions", in("key", "PROJ-1")},
		{s + "/case/unlink", "startSessions", in("key", "PROJ-1")},

		{pr + "/address-ci", "startSessions", in()},
		{pr + "/address-review", "startSessions", in()},
		{pr + "/agent-review", "startSessions", in()},
		{pr + "/quick-review", "startSessions", in()},
		{pr + "/checks", "startSessions", in()},
		{pr + "/fix-findings", "startSessions", in()},
		{pr + "/ask", "startSessions", in("prompt", "why?")},
		{pr + "/resolve-conflicts", "startSessions", in()},
		{pr + "/comments", "githubWrites", in("body", "b")},
		{pr + "/close", "githubWrites", in()},
		{pr + "/github-reviews", "githubWrites", in("verdict", "approve")},
		{pr + "/update-branch", "githubWrites", in("method", "merge")},
		{pr + "/reviews", "prReviews", in("verdict", "approve")},
		{pr + "/review-requests", "prReviews", in("reviewerId", "admin-1")},
		{pr + "/review-requests/cancel", "prReviews", in("requestId", "r1")},
		{pr + "/merge", "merge", in()},
	}
}

func allWebFeatures(on bool) config.WebAuthFeatures {
	return config.WebAuthFeatures{StartSessions: on, GitHubWrites: on, PRReviews: on, Merge: on}
}

// Every write has the same three gates: the feature is on, the caller has the
// member role, and the caller can see the project.
func TestWebAPIWriteGates(t *testing.T) {
	setup := func(t *testing.T, on bool) *Server {
		srv := twoProjectAuthServer(t)
		srv.cfg.WebAuth.Features = allWebFeatures(on)
		srv.cfg.WebAuth.ViewerDiscordIDs = []string{"viewer-1"}
		if err := srv.cfg.AddProjectAllowedUser("public", "viewer-1"); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"th-public", "th-secret"} {
			if _, _, err := srv.sessions.Patch(id, func(e *sessionstore.Entry) {
				e.Mode, e.Phase = "case", sessionstore.PhaseIntake
			}); err != nil {
				t.Fatal(err)
			}
		}
		mu, calls := stubGH(srv)
		t.Cleanup(func() {
			mu.Lock()
			defer mu.Unlock()
			if len(*calls) != 0 {
				t.Errorf("refused writes ran %v", *calls)
			}
		})
		return srv
	}
	for _, tc := range []struct {
		name, actor string
		role        config.WebRole
		features    bool
		project     string
		want        int
		reason      string
	}{
		{"feature off", "member-1", config.WebRoleMember, false, "public", http.StatusNotFound, "feature_off"},
		{"viewer", "viewer-1", config.WebRoleViewer, true, "public", http.StatusForbidden, "forbidden"},
		{"hidden project", "member-1", config.WebRoleMember, true, "secret", http.StatusNotFound, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := setup(t, tc.features)
			before := srv.sessions.List()
			c := webAPIAs(t, srv, tc.actor, tc.role)
			pr := map[string]string{"public": "/prs/acme/public/1", "secret": "/prs/acme/secret/2"}[tc.project]
			for _, wr := range webAPIWrites(tc.project, "th-"+tc.project, pr) {
				if !tc.features && wr.feature == "" {
					continue
				}
				if got := c.post(t, wr.path, wr.body); got.code != tc.want {
					t.Errorf("%s status=%d want %d body=%s", wr.path, got.code, tc.want, got.raw)
				}
				if tc.reason == "" {
					continue
				}
				if ev := wantAuditRow(t, c, audit.ActionAccessDeny, false); ev.Detail["reason"] != tc.reason {
					t.Errorf("%s audit=%v", wr.path, ev.Detail)
				}
			}
			after := srv.sessions.List()
			if len(before) != len(after) {
				t.Fatalf("sessions %d -> %d", len(before), len(after))
			}
			for _, l := range after {
				if l.Label != "" || l.OwnerID != "" || l.Phase != sessionstore.PhaseIntake || len(l.WatcherIDs) != 0 || l.CustomerUpdate != "" {
					t.Errorf("a refused write changed %s: %+v", l.ThreadID, l.Entry)
				}
			}
		})
	}
}

// The gates of one feature do not open the routes of another.
func TestWebAPIWriteGatesArePerFeature(t *testing.T) {
	srv := twoProjectAuthServer(t)
	stubGH(srv)
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	features := map[string]config.WebAuthFeatures{
		"startSessions": {StartSessions: true},
		"githubWrites":  {GitHubWrites: true},
		"prReviews":     {PRReviews: true},
		"merge":         {Merge: true},
	}
	for _, on := range slices.Sorted(maps.Keys(features)) {
		srv.cfg.WebAuth.Features = features[on]
		for _, wr := range webAPIWrites("secret", "th-secret", "/prs/acme/secret/2") {
			if wr.feature == on || wr.feature == "" {
				continue
			}
			c.post(t, wr.path, wr.body).want(t, http.StatusNotFound)
			if ev := wantAuditRow(t, c, audit.ActionAccessDeny, false); ev.Detail["reason"] != "feature_off" {
				t.Errorf("%s with only %s: audit=%v", wr.path, on, ev.Detail)
			}
		}
	}
}
