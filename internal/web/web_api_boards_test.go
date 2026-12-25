package web

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func seedSessions(t *testing.T, srv *Server, seed map[string]sessionstore.Entry) {
	t.Helper()
	for id, e := range seed {
		if err := srv.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
}

func searchHits(r webAPIReply, kind string) (map[string]any, []map[string]any) {
	for _, g := range r.rows("groups") {
		if g["kind"] == kind {
			return g, jsonRows(g["hits"])
		}
	}
	return nil, nil
}

func TestWebAPISearchKinds(t *testing.T) {
	srv, _, _ := testServer(t)
	pr := sessionstore.TrackedPR{
		URL: "https://github.com/acme/app/pull/42", Number: 42, State: "OPEN", Title: "ledger rounding", Owner: "acme", Repo: "app",
	}
	seedSessions(t, srv, map[string]sessionstore.Entry{
		"thread-pr": {
			Project: "proj", Goal: "rewrite the checkout ledger", PRs: []sessionstore.TrackedPR{pr},
			Issues: []sessionstore.TrackedIssue{{Number: 7, Owner: "acme", Repo: "app", URL: "https://github.com/acme/app/issues/7"}},
		},
		"thread-again": {Project: "proj", Goal: "work on it again", PRs: []sessionstore.TrackedPR{pr}},
		"thread-case": {
			Project: "proj", Mode: "case", Phase: sessionstore.PhaseIntake, CaseKey: "PROJ-14",
			CustomerTitle: "ledger shows a stale balance", CustomerRef: "ZD-4821",
		},
	})
	c := webAPIOpen(srv)
	for _, tc := range []struct{ q, kind, title, href string }{
		{"ledger", searchKindCase, "ledger shows a stale balance", "/sessions/thread-case"},
		{"ledger", searchKindSession, "rewrite the checkout ledger", "/sessions/thread-pr"},
		{"ledger", searchKindPR, "ledger rounding", "/prs/acme/app/42"}, // two sessions, one PR
		{"ZD-4821", searchKindCase, "ledger shows a stale balance", "/sessions/thread-case"},
		{"%237", searchKindIssue, "", "/projects/proj/issues/7"},
		{"acme/app%237", searchKindIssue, "", "/projects/proj/issues/7"},
		{"thread-pr", searchKindSession, "rewrite the checkout ledger", "/sessions/thread-pr"},
	} {
		got := c.get(t, "/search?q="+tc.q).want(t, 200)
		group, hits := searchHits(got, tc.kind)
		if len(hits) != 1 || group["total"] != float64(1) {
			t.Errorf("%s: %s=%v", tc.q, tc.kind, group)
			continue
		}
		if title, _ := hits[0]["title"].(string); !strings.Contains(title, tc.title) {
			t.Errorf("%s: title=%q", tc.q, title)
		}
		if href, _ := hits[0]["href"].(string); !strings.HasPrefix(href, tc.href+"?") {
			t.Errorf("%s: href=%q want %s", tc.q, href, tc.href)
		}
	}
	if none := c.get(t, "/search?q=zzz-nothing").want(t, 200); none.body["total"] != float64(0) || len(none.rows("groups")) != 0 {
		t.Errorf("no match=%s", none.raw)
	}
	// The record that is named 42 comes before a newer one that mentions it.
	seedSessions(t, srv, map[string]sessionstore.Entry{
		"mentions": {Project: "proj", Goal: "look into acme/app#42 before shipping", UpdatedAt: "2030-01-01T00:00:00Z"},
		"named":    {Project: "proj", Goal: "42"},
	})
	if _, hits := searchHits(c.get(t, "/search?q=42"), searchKindSession); len(hits) < 2 || hits[0]["title"] != "42" {
		t.Errorf("ranking=%v", hits)
	}
	// A case key is a reference: any spelling leads to the case.
	for _, q := range []string{"PROJ-14", "proj-14", "%20proj-14%20"} {
		redirect, _ := c.get(t, "/search?q="+q).want(t, 200).body["redirect"].(map[string]any)
		if redirect["sessionId"] != "thread-case" {
			t.Errorf("%q leads to %v", q, redirect)
		}
	}
	if got := c.get(t, "/search?q=PROJ-99").want(t, 200); got.body["redirect"] != nil {
		t.Errorf("an unused key leads to %v", got.body["redirect"])
	}
}

// Rows of a hidden project must not use up the places or the counts of the
// visible ones, and its case keys must look unused.
func TestWebAPISearchFiltersBeforeItRanks(t *testing.T) {
	srv := twoProjectAuthServer(t)
	seed := map[string]sessionstore.Entry{
		"visible-1":   {Project: "public", Goal: "please evict this one row"},
		"case-secret": {Project: "secret", Mode: "case", Phase: sessionstore.PhaseIntake, CaseKey: "SECRET-1", CustomerTitle: "hidden outage"},
	}
	for i := range searchKindCap + 5 {
		seed[fmt.Sprintf("hidden-%02d", i)] = sessionstore.Entry{Project: "secret", Goal: "evict"}
	}
	seedSessions(t, srv, seed)
	member := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	admin := webAPIAs(t, srv, "admin-1", config.WebRoleAdmin)

	got := member.get(t, "/search?q=evict").want(t, 200)
	if group, hits := searchHits(got, searchKindSession); len(hits) != 1 || group["total"] != float64(1) || group["capped"] != false {
		t.Fatalf("group=%v", group)
	}
	all := admin.get(t, "/search?q=evict").want(t, 200)
	if group, hits := searchHits(all, searchKindSession); len(hits) != searchKindCap || group["total"] != float64(searchKindCap+6) || group["capped"] != true {
		t.Fatalf("admin has %d of %v", len(hits), group["total"])
	}

	hidden, unused := member.get(t, "/search?q=SECRET-1"), member.get(t, "/search?q=SECRET-2")
	if hidden.code != 200 || strings.ReplaceAll(hidden.raw, "SECRET-1", "SECRET-2") != unused.raw {
		t.Fatalf("a hidden key answers\n%s\nan unused one\n%s", hidden.raw, unused.raw)
	}
	if admin.get(t, "/search?q=SECRET-1").body["redirect"] == nil {
		t.Fatal("the admin is not led to the case")
	}
	named := member.get(t, "/search?q=evict&project=secret").want(t, 200)
	if strings.Contains(named.raw, "secret") || strings.Contains(named.raw, "hidden-") {
		t.Fatalf("naming the hidden project: %s", named.raw)
	}
}

func TestWebAPISearchCommits(t *testing.T) {
	srv, cfg, _ := testServer(t)
	root, _ := cfg.ProjectPath("proj")
	c := webAPIOpen(srv)
	if got := c.get(t, "/search?q=x").want(t, 200); got.body["commitsSearched"] != false || got.str("commitNote") != searchNoProjectNote {
		t.Fatalf("without a project: %s", got.raw)
	}
	runGitWeb(t, root, "init")
	for _, subject := range []string{"init the thing", "fix(ledger): rounding on refunds", "chore: tidy"} {
		runGitWeb(t, root, "commit", "--allow-empty", "-m", subject)
	}
	var logs []string
	srv.ghRunner = func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name == "git" && args[0] == "log" {
			logs = append(logs, strings.Join(args, " "))
		}
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir = dir
		return cmd.Output()
	}
	got := c.get(t, "/search?q=ledger&project=proj").want(t, 200)
	if _, hits := searchHits(got, searchKindCommit); len(hits) != 1 || hits[0]["title"] != "fix(ledger): rounding on refunds" {
		t.Fatalf("commits=%s", got.raw)
	}
	// A term that is rare must not walk the whole history.
	if len(logs) != 1 || !strings.Contains(logs[0], fmt.Sprintf("-n %d", searchCommitScan)) || strings.Contains(logs[0], "--grep") {
		t.Fatalf("log=%v", logs)
	}
	head := gitRev(t, root, "HEAD")
	if _, hits := searchHits(c.get(t, "/search?q="+head[:8]+"&project=proj"), searchKindCommit); len(hits) != 1 || hits[0]["title"] != "chore: tidy" {
		t.Fatalf("by sha=%v", hits)
	}
}

func TestWebAPITodaySessions(t *testing.T) {
	srv, _, _ := authOnServer(t)
	recent := time.Now().UTC().Format(time.RFC3339)
	stale := time.Now().UTC().Add(-48 * time.Hour).Format(time.RFC3339)
	merged := []sessionstore.TrackedPR{{Number: 1, State: "MERGED", Owner: "acme", Repo: "proj"}}
	seedSessions(t, srv, map[string]sessionstore.Entry{
		"mine":        {Project: "proj", OwnerID: "member-1", UpdatedAt: recent, Label: sessionstore.LabelOpen},
		"co-owned":    {Project: "proj", OwnerID: "allow-user", CoOwnerIDs: []string{"member-1"}, UpdatedAt: recent, Label: sessionstore.LabelInProgress},
		"theirs":      {Project: "proj", OwnerID: "allow-user", UpdatedAt: recent, Label: sessionstore.LabelOpen},
		"engineered":  {Project: "proj", Mode: "case", Phase: sessionstore.PhaseFixing, OwnerID: "allow-user", EngineerID: "member-1", UpdatedAt: recent, Label: sessionstore.LabelInProgress},
		"done":        {Project: "proj", OwnerID: "member-1", UpdatedAt: stale, Label: sessionstore.LabelDone},
		"merged":      {Project: "proj", OwnerID: "member-1", UpdatedAt: stale, Label: sessionstore.LabelNeedsReview, PRs: merged},
		"merged-runs": {Project: "proj", OwnerID: "member-1", UpdatedAt: stale, Label: sessionstore.LabelNeedsReview, PRs: merged},
		"ask":         {Project: "proj", OwnerID: "member-1", SessionKind: sessionstore.SessionKindPRAsk, UpdatedAt: recent, Label: sessionstore.LabelOpen},
	})
	cancel, err := srv.bot.InjectActiveRunForTest("merged-runs", "proj")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cancel)
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	for _, path := range []string{"/today", "/projects/proj/today"} {
		got := c.get(t, path).want(t, 200)
		if ids := jsonStrings(got.rows("sessions"), "sessionId"); !slices.Equal(ids, []string{"co-owned", "merged-runs", "mine"}) {
			t.Errorf("%s: %v", path, ids)
		}
		if first := got.rows("sessions")[0]; first["sessionId"] != "merged-runs" || first["running"] != true {
			t.Errorf("%s: a running session is not first: %v", path, first)
		}
	}
}

func TestWebAPIShipBoard(t *testing.T) {
	srv, _, _ := testServer(t)
	pr := func(repo string, n int, checks, created string) []sessionstore.TrackedPR {
		at, err := time.Parse(time.DateOnly, created)
		if err != nil {
			t.Fatal(err)
		}
		return []sessionstore.TrackedPR{{
			URL: fmt.Sprintf("https://github.com/acme/%s/pull/%d", repo, n), Number: n, State: "OPEN",
			Title: fmt.Sprintf("%s-%d", repo, n), Owner: "acme", Repo: repo, Checks: checks, CreatedAt: at,
		}}
	}
	seedSessions(t, srv, map[string]sessionstore.Entry{
		"w_old":      {Project: "proj", OwnerName: "alice", PRs: pr("app", 400, "", "2026-07-01")},
		"w_new":      {Project: "proj", OwnerName: "alice", PRs: pr("web", 3, "", "2026-07-20")},
		"w_failing":  {Project: "proj", OwnerName: "alice", PRs: pr("api", 1, "✗ 1", "2026-06-01")},
		"w_imported": {Project: "proj", OwnerName: "zoe", SessionKind: sessionstore.SessionKindImportedPR, PRs: pr("app", 9, "", "2026-05-01")},
	})
	c := webAPIOpen(srv)
	titles := func(path string) []string {
		t.Helper()
		out := []string{}
		for _, r := range c.get(t, path).want(t, 200).rows("rows") {
			out = append(out, r["title"].(string))
			if r["imported"] != (r["title"] == "app-9") {
				t.Errorf("imported=%v on %v", r["imported"], r["title"])
			}
		}
		return out
	}
	// Failing first, then the newest, whatever its number.
	if got, want := titles("/projects/proj/ship"), []string{"api-1", "web-3", "app-400", "app-9"}; !slices.Equal(got, want) {
		t.Fatalf("order=%v want %v", got, want)
	}
	if got := titles("/ship?project=proj&state=failing"); !slices.Equal(got, []string{"api-1"}) {
		t.Fatalf("failing=%v", got)
	}
}

func TestWebAPICaseBoardFilters(t *testing.T) {
	srv, cfg, _ := authOnServer(t)
	if err := cfg.SetProjectSLA("proj", map[string]config.SLATarget{
		"critical": {FirstResponseMinutes: new(60), ResolutionMinutes: new(240)},
	}); err != nil {
		t.Fatal(err)
	}
	ago := func(d time.Duration) string { return time.Now().UTC().Add(-d).Format(time.RFC3339) }
	seedSessions(t, srv, map[string]sessionstore.Entry{
		"intake":      {Project: "proj", Mode: "case", Phase: sessionstore.PhaseIntake, OwnerID: "member-1"},
		"investigate": {Project: "proj", Mode: "case", Phase: sessionstore.PhaseInvestigate, Severity: "high"},
		"answered":    {Project: "proj", Mode: "case", Phase: sessionstore.PhaseAnswered},
		"fixing":      {Project: "proj", Mode: "case", Phase: sessionstore.PhaseFixing, Severity: "medium", OpenedAt: ago(5 * time.Hour)},
		"fresh":       {Project: "proj", Mode: "case", Phase: sessionstore.PhaseFixing, Severity: "critical", OpenedAt: ago(time.Minute), EngineerID: "other"},
		"late":        {Project: "proj", Mode: "case", Phase: sessionstore.PhaseFixing, Severity: "critical", OpenedAt: ago(5 * time.Hour)},
		"shipping":    {Project: "proj", Mode: "case", Phase: sessionstore.PhaseShipping, EngineerID: "member-1", EngineerName: "M"},
		"closed":      {Project: "proj", Mode: "case", Phase: sessionstore.PhaseClosed},
		"not-a-case":  {Project: "proj", Goal: "plain task"},
	})
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	const board = "/projects/proj/cases"
	for _, tc := range []struct {
		query                      string
		ids                        []string
		mine, unassigned, breached float64
	}{
		{"", []string{"answered", "fixing", "fresh", "intake", "investigate", "late", "shipping"}, 2, 2, 1},
		{"?scope=all", []string{"answered", "closed", "fixing", "fresh", "intake", "investigate", "late", "shipping"}, 2, 2, 1},
		{"?phase=intake", []string{"intake"}, 1, 0, 0},
		{"?severity=critical", []string{"fresh", "late"}, 0, 1, 1},
		// Owned as the engineer or as the reporter.
		{"?owner=mine", []string{"intake", "shipping"}, 2, 2, 0},
		// Nobody has picked these up; earlier phases do not need anyone yet.
		{"?owner=unassigned", []string{"fixing", "late"}, 2, 2, 1},
		// The medium case is as old, but medium has no target.
		{"?sla=breached", []string{"late"}, 0, 1, 1},
	} {
		got := c.get(t, board+tc.query).want(t, 200)
		if ids := jsonStrings(got.rows("cases"), "sessionId"); !slices.Equal(ids, tc.ids) {
			t.Errorf("%q: %v want %v", tc.query, ids, tc.ids)
		}
		if got.body["mine"] != tc.mine || got.body["unassigned"] != tc.unassigned || got.body["breached"] != tc.breached {
			t.Errorf("%q: mine=%v unassigned=%v breached=%v want %v %v %v", tc.query, got.body["mine"], got.body["unassigned"], got.body["breached"], tc.mine, tc.unassigned, tc.breached)
		}
		// The stages count the project, whatever is filtered.
		for phase, want := range map[string]float64{"intake": 1, "investigate": 1, "answered": 1, "fixing": 3, "shipping": 1, "closed": 1} {
			if got.body[phase] != want {
				t.Errorf("%q: %s=%v want %v", tc.query, phase, got.body[phase], want)
			}
		}
	}
	late := func() map[string]any {
		t.Helper()
		return c.get(t, board+"?severity=critical&owner=unassigned").want(t, 200).rows("cases")[0]
	}
	if r := late(); r["slaBreached"] != true || r["slaBadge"] == "" || r["needsEngineer"] != true {
		t.Fatalf("late case=%v", r)
	}
	if err := cfg.SetProjectSLA("proj", nil); err != nil {
		t.Fatal(err)
	}
	if r := late(); r["slaBreached"] != false || r["slaBadge"] != "" {
		t.Fatalf("a project without targets marks %v", r)
	}
	c.get(t, "/projects/nope/cases").want(t, 404)
}

func TestWebAPISessionsListKeepsSettledWork(t *testing.T) {
	srv, _, _ := testServer(t)
	seedSessions(t, srv, map[string]sessionstore.Entry{
		"no-turns": {Project: "proj", Goal: "session without turns"},
		"shipped": {Project: "proj", Goal: "merged ship", Label: sessionstore.LabelDone, PRs: []sessionstore.TrackedPR{{
			URL: "https://github.com/acme/app/pull/42", Number: 42, State: "MERGED", Title: "ship feature", Owner: "acme", Repo: "app",
		}}},
	})
	open := sessionstore.Entry{Project: "proj", PRs: []sessionstore.TrackedPR{
		{Number: 7, State: "OPEN", Owner: "acme", Repo: "app", URL: "https://github.com/acme/app/pull/7", Checks: "✓ 1 · ✗ 2"},
		{Number: 8, State: "OPEN", IsDraft: true, Owner: "acme", Repo: "lib", URL: "https://github.com/acme/lib/pull/8"},
		{Number: 9, State: "MERGED", Owner: "acme", Repo: "app", URL: "https://github.com/acme/app/pull/9", Checks: "✗ 1"},
	}}
	seedSessions(t, srv, map[string]sessionstore.Entry{
		"open":   open,
		"legacy": {Project: "proj", PRNumber: 4, PRState: "CLOSED", PRURL: "https://github.com/acme/app/pull/4"},
	})
	if err := srv.history.Append("no-session", history.Turn{Prompt: "old turn", Response: "r", Status: "done", Project: "proj"}); err != nil {
		t.Fatal(err)
	}
	c := webAPIOpen(srv)
	list := c.get(t, "/sessions").want(t, 200)
	ids := jsonStrings(list.rows("sessions"), "sessionId")
	for _, id := range []string{"no-turns", "shipped", "no-session", "thread-99"} {
		if !slices.Contains(ids, id) {
			t.Errorf("%s is not in %v", id, ids)
		}
	}
	states := func(r map[string]any) string {
		var out []string
		for _, pr := range jsonRows(r["prs"]) {
			out = append(out, fmt.Sprintf("%v %v %v", pr["number"], pr["state"], pr["failing"]))
		}
		return strings.Join(out, ", ")
	}
	for _, r := range list.rows("sessions") {
		switch r["sessionId"] {
		case "open":
			// Red checks matter only while the PR is open.
			if got := states(r); got != "7 OPEN true, 8 DRAFT false, 9 MERGED false" {
				t.Errorf("PRs=%s", got)
			}
		case "legacy":
			if got := states(r); got != "4 CLOSED false" {
				t.Errorf("legacy PR=%s", got)
			}
		case "shipped":
			if prs := jsonRows(r["prs"]); r["label"] != "done" || len(prs) != 1 || prs[0]["state"] != "MERGED" {
				t.Errorf("shipped=%v", r)
			}
		case "thread-99":
			// The first ask stays the title when later turns have other prompts.
			if r["goal"] != "please fix the flaky test" {
				t.Errorf("goal=%v", r["goal"])
			}
		}
	}
	one := c.get(t, "/sessions/shipped").want(t, 200)
	if prs := one.rows("prs"); len(prs) != 1 || prs[0]["state"] != "MERGED" || prs[0]["title"] != "ship feature" || one.str("label") != "done" {
		t.Fatalf("session=%s", one.raw)
	}
}

func TestWebAPISessionsListFilters(t *testing.T) {
	recent := time.Now().UTC().Format(time.RFC3339)
	rows := map[string]sessionstore.Entry{
		"done":   {Project: "proj", Goal: "merged ship work", Label: sessionstore.LabelDone, UpdatedAt: recent},
		"old":    {Project: "proj", Goal: "long settled", Label: sessionstore.LabelDone, UpdatedAt: "2020-01-01T00:00:00Z"},
		"closed": {Project: "proj", Mode: "case", Phase: sessionstore.PhaseClosed, Resolution: "answered", CustomerTitle: "login broken for beta users", UpdatedAt: recent},
		"co":     {Project: "proj", Goal: "shared", OwnerID: "admin-1", CoOwnerIDs: []string{"member-1"}, UpdatedAt: recent},
	}
	openSrv, _, _ := testServer(t)
	authSrv, _, _ := authOnServer(t)
	seedSessions(t, openSrv, rows)
	seedSessions(t, authSrv, rows)
	open, member := webAPIOpen(openSrv), webAPIAs(t, authSrv, "member-1", config.WebRoleMember)
	for _, tc := range []struct {
		c     webAPIClient
		query string
		want  []string
	}{
		{open, "state=active", []string{"closed", "co", "done", "thread-99"}},
		{open, "state=all", []string{"closed", "co", "done", "old", "thread-99"}},
		{open, "state=done", []string{"done", "old"}},
		{open, "state=closed", []string{"closed"}},
		{open, "state=all&q=flaky", []string{"thread-99"}},
		// The search reads the last ask too, not only the title.
		{open, "state=all&q=refactor", []string{"thread-99"}},
		{open, "state=all&q=beta", []string{"closed"}},
		{open, "state=all&q=zzz-no-match", nil},
		{open, "project=proj&state=done", []string{"done", "old"}},
		{member, "state=all&owner=mine", []string{"co"}},
		// With sign-in off nobody is "me": not every session without an owner.
		{open, "state=all&owner=mine", nil},
	} {
		ids := jsonStrings(tc.c.get(t, "/sessions?"+tc.query).want(t, 200).rows("sessions"), "sessionId")
		slices.Sort(ids)
		if !slices.Equal(ids, tc.want) {
			t.Errorf("%s: %v want %v", tc.query, ids, tc.want)
		}
	}
}
