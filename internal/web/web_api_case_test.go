package web

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// Escalating is a handoff: an engineer takes the case, support puts it in the
// queue for one. The owner of the session stays either way.
func TestWebAPICaseEscalateAssignsByRole(t *testing.T) {
	for template, engineer := range map[string]string{"builder": "member-1", "investigator": ""} {
		t.Run(template, func(t *testing.T) {
			srv, cfg, _ := fixEnabledServer(t)
			if err := cfg.SetProjectCapabilityByUser("proj", "member-1", template); err != nil {
				t.Fatal(err)
			}
			seedCaseSession(t, srv, "t-role", "u-support")
			if _, _, err := srv.sessions.Patch("t-role", func(e *sessionstore.Entry) {
				e.EngineerID, e.EngineerName = "u-old", "old"
			}); err != nil {
				t.Fatal(err)
			}
			c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
			got := c.post(t, "/sessions/t-role/case/escalate", map[string]any{"note": "repro attached"}).want(t, http.StatusOK)
			if got.str("engineerId") != engineer || got.body["assigned"] != (engineer != "") {
				t.Fatalf("body=%s", got.raw)
			}
			e := mustEntry(t, srv, "t-role")
			if e.EngineerID != engineer || e.Phase != sessionstore.PhaseFixing || e.OwnerID != "u-support" {
				t.Fatalf("engineer=%q phase=%q owner=%q", e.EngineerID, e.Phase, e.OwnerID)
			}
			ev := wantAuditRow(t, c, audit.ActionCaseEscalate, true)
			if ev.Detail["previousEngineerId"] != "u-old" {
				t.Fatalf("detail=%v", ev.Detail)
			}
		})
	}
}

// Case actions follow the capabilities of the person, not only the web role.
func TestWebAPICaseActionsNeedTheirCapability(t *testing.T) {
	for _, tc := range []struct {
		path   string
		caps   config.Capabilities
		body   map[string]any
		closed bool
		audit  string
	}{
		{"escalate", config.Capabilities{DraftCustomerReply: true}, nil, false, audit.ActionCaseEscalate},
		{"answer", config.Capabilities{Merge: true}, nil, false, audit.ActionCaseAnswer},
		{"customer-update", config.Capabilities{Merge: true}, map[string]any{"text": "hi"}, false, audit.ActionCaseCustomerUpdate},
		{"close", config.Capabilities{Investigate: true, FileEscalation: true, DraftCustomerReply: true}, map[string]any{"resolution": "fixed"}, false, audit.ActionCaseClose},
		{"reopen", config.Capabilities{DraftCustomerReply: true}, nil, true, audit.ActionCaseReopen},
		{"link", config.Capabilities{DraftCustomerReply: true}, map[string]any{"key": "PROJ-9"}, false, audit.ActionCaseLink},
		{"unlink", config.Capabilities{DraftCustomerReply: true}, map[string]any{"key": "PROJ-9"}, false, audit.ActionCaseUnlink},
	} {
		t.Run(tc.path, func(t *testing.T) {
			srv, cfg, _ := fixEnabledServer(t)
			pc := cfg.Projects["proj"]
			pc.CapabilityTemplates = map[string]config.Capabilities{"limited": tc.caps}
			pc.CapabilityByUser = map[string]string{"member-1": "limited"}
			cfg.Projects["proj"] = pc
			seedLinkableCases(t, srv)
			seedCaseSession(t, srv, "t-deny", "owner-1")
			if _, _, err := srv.sessions.Patch("t-deny", func(e *sessionstore.Entry) {
				if tc.closed {
					e.Phase, e.Resolution = sessionstore.PhaseClosed, "fixed"
				}
				if tc.path == "unlink" {
					e.RelatedCases = []string{"PROJ-9"}
				}
			}); err != nil {
				t.Fatal(err)
			}
			before := mustEntry(t, srv, "t-deny")
			c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
			c.post(t, "/sessions/t-deny/case/"+tc.path, tc.body).want(t, http.StatusForbidden)
			wantAuditRow(t, c, tc.audit, false)
			after := mustEntry(t, srv, "t-deny")
			if after.Phase != before.Phase || after.CustomerUpdate != "" || !slices.Equal(after.RelatedCases, before.RelatedCases) {
				t.Fatalf("a refused action changed the case: %+v", after)
			}
		})
	}
}

func TestWebAPICaseAnswerUpdateClose(t *testing.T) {
	srv, _, _ := fixEnabledServer(t)
	seedCaseSession(t, srv, "t-case", "member-1")
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	c.post(t, "/sessions/t-case/case/customer-update", map[string]any{"text": " "}).want(t, http.StatusBadRequest)
	c.post(t, "/sessions/t-case/case/customer-update", map[string]any{"text": "We are on it"}).want(t, http.StatusOK)
	wantAuditRow(t, c, audit.ActionCaseCustomerUpdate, true)
	if e := mustEntry(t, srv, "t-case"); e.CustomerUpdate != "We are on it" || e.FirstResponseAt == "" {
		t.Fatalf("update=%q firstResponse=%q", e.CustomerUpdate, e.FirstResponseAt)
	}
	c.post(t, "/sessions/t-case/case/answer", nil).want(t, http.StatusOK)
	wantAuditRow(t, c, audit.ActionCaseAnswer, true)
	if e := mustEntry(t, srv, "t-case"); e.Phase != sessionstore.PhaseAnswered || e.AnsweredAt == "" {
		t.Fatalf("phase=%q answeredAt=%q", e.Phase, e.AnsweredAt)
	}
	c.post(t, "/sessions/t-case/case/close", map[string]any{"resolution": "fixed", "note": "shipped"}).want(t, http.StatusOK)
	e := mustEntry(t, srv, "t-case")
	if !e.IsCaseClosed() || e.Resolution != "fixed" || e.ResolutionNote != "shipped" || e.ResolvedBy != "member-1" {
		t.Fatalf("entry=%+v", e)
	}
	// The note is free text about a customer and stays out of the record.
	if ev := wantAuditRow(t, c, audit.ActionCaseClose, true); ev.Detail["note"] != nil || ev.Detail["resolution"] != "fixed" {
		t.Fatalf("detail=%v", ev.Detail)
	}
}

func TestWebAPICaseReopen(t *testing.T) {
	srv, _, _ := fixEnabledServer(t)
	seedCaseSession(t, srv, "t-open", "member-1")
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	c.post(t, "/sessions/t-open/case/reopen", map[string]any{"phase": "investigate"}).want(t, http.StatusBadRequest)
	if e := mustEntry(t, srv, "t-open"); e.Phase != sessionstore.PhaseIntake {
		t.Fatalf("phase=%q", e.Phase)
	}
	for phase, want := range map[string]string{"": sessionstore.PhaseInvestigate, "fixing": sessionstore.PhaseFixing} {
		if err := srv.sessions.Set("t-reopen", sessionstore.Entry{
			Project: "proj", Mode: "case", Phase: sessionstore.PhaseClosed, CustomerTitle: "Still broken",
			OwnerID: "member-1", Resolution: "fixed", ResolutionNote: "thought it shipped", ResolvedBy: "member-1",
			ResolvedAt: "2026-01-01T00:00:00Z", Dossier: &sessionstore.Dossier{Summary: "payment race"},
			Label: sessionstore.LabelDone,
		}); err != nil {
			t.Fatal(err)
		}
		got := c.post(t, "/sessions/t-reopen/case/reopen", map[string]any{"phase": phase}).want(t, http.StatusOK)
		e := mustEntry(t, srv, "t-reopen")
		if got.str("phase") != want || e.Phase != want || e.IsCaseClosed() || e.Resolution != "" || e.ResolvedBy != "" ||
			e.Dossier == nil || e.Dossier.Summary != "payment race" {
			t.Fatalf("phase %q: body=%s entry=%+v", phase, got.raw, e)
		}
		wantAuditRow(t, c, audit.ActionCaseReopen, true)
	}
}

func TestWebAPICaseLinks(t *testing.T) {
	srv, _, _ := fixEnabledServer(t)
	seedLinkableCases(t, srv)
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	link := func(key string) webAPIReply {
		return c.post(t, "/sessions/thread-new/case/link", map[string]any{"key": key})
	}
	link("proj-9").want(t, http.StatusOK)
	wantAuditRow(t, c, audit.ActionCaseLink, true)
	if got := c.get(t, "/cases/PROJ-14").rows("related"); len(got) != 1 || got[0]["caseKey"] != "PROJ-9" ||
		got[0]["title"] != "Retry storm in billing" || got[0]["inbound"] != false {
		t.Fatalf("outbound=%v", got)
	}
	if got := c.get(t, "/cases/PROJ-9").rows("related"); len(got) != 1 || got[0]["caseKey"] != "PROJ-14" || got[0]["inbound"] != true {
		t.Fatalf("inbound=%v", got)
	}
	// Not a case, and the case itself.
	for _, key := range []string{"PROJ-404", "PROJ-14"} {
		if got := link(key); got.code == http.StatusOK {
			t.Fatalf("%s was linked: %s", key, got.raw)
		}
		wantAuditRow(t, c, audit.ActionCaseLink, false)
	}
	c.post(t, "/sessions/thread-new/case/unlink", map[string]any{"key": "PROJ-9"}).want(t, http.StatusOK)
	if got := c.get(t, "/cases/PROJ-9").rows("related"); len(got) != 0 {
		t.Fatalf("still linked: %v", got)
	}
}

// A link shows the other case's title without asking who reads it, so it may
// never name a case of another project, in either direction.
func TestWebAPICaseLinksStayInTheProject(t *testing.T) {
	srv, _, _ := fixEnabledServer(t)
	seedLinkableCases(t, srv)
	if err := srv.sessions.Set("thread-secret", sessionstore.Entry{
		SessionID: "s-secret", Project: "secret", Mode: "case", Phase: "fixing",
		CaseKey: "SECRET-1", CustomerTitle: "Acquisition pricing incident", RelatedCases: []string{"PROJ-14"},
	}); err != nil {
		t.Fatal(err)
	}
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	got := c.post(t, "/sessions/thread-new/case/link", map[string]any{"key": "SECRET-1"})
	if got.code == http.StatusOK || strings.Contains(got.raw, "Acquisition") {
		t.Fatalf("status=%d body=%s", got.code, got.raw)
	}
	if e := mustEntry(t, srv, "thread-new"); len(e.RelatedCaseKeys()) != 0 {
		t.Fatalf("related=%v", e.RelatedCaseKeys())
	}
	for _, path := range []string{"/cases/PROJ-14", "/sessions/thread-new"} {
		raw := c.get(t, path).want(t, http.StatusOK).raw
		for _, leak := range []string{"SECRET-1", "Acquisition", "thread-secret"} {
			if strings.Contains(raw, leak) {
				t.Errorf("%s leaks %q", path, leak)
			}
		}
	}
}

func TestWebAPICaseKeyInAnyCase(t *testing.T) {
	srv, _, _ := fixEnabledServer(t)
	seedLinkableCases(t, srv)
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	if got := c.get(t, "/cases/proj-14").want(t, http.StatusOK); got.str("sessionId") != "thread-new" {
		t.Fatalf("body=%s", got.raw)
	}
	for _, key := range []string{"PROJ-999", "nonsense"} {
		c.get(t, "/cases/"+key).want(t, http.StatusNotFound)
	}
}
