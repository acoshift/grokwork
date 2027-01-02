package web

import (
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// The note that a person adds to a dispatch reaches the agent after the fixed
// contract, and nothing that others read.
func TestWebAPIExtraInstructions(t *testing.T) {
	srv, _, api := startServer(t)
	setIssueViewLabels(t, srv, `[]`)
	reused := sessionstore.Entry{Project: "proj", Goal: "existing goal", OwnerID: "member-1"}
	reused.UpsertIssue(sessionstore.TrackedIssue{Owner: "acme", Repo: "app", Number: 7, Keyword: sessionstore.IssueKeywordFixes})
	seedSessions(t, srv, map[string]sessionstore.Entry{"reuse-fix": reused})
	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	start := func(path, extra string, more map[string]any) string {
		t.Helper()
		body := map[string]any{"owner": "acme", "repo": "app", "extra": extra}
		for k, v := range more {
			body[k] = v
		}
		id := c.post(t, "/projects/proj/issues/"+path, body).want(t, 200).str("sessionId")
		prompt := waitTurnPrompt(t, srv, id)
		if e := mustEntry(t, srv, id); strings.Contains(e.Goal, extraNote) {
			t.Fatalf("goal=%q", e.Goal)
		}
		return prompt
	}
	assertTurnHasExtra(t, start("42/fix", extraNote, nil), []string{"Do not merge", "acme/app#42"})
	if prompt := start("43/fix", " \n\t ", nil); strings.Contains(prompt, "### Additional instructions") {
		t.Fatalf("a blank note made a section:\n%s", prompt)
	}
	assertTurnHasExtra(t, start("7/fix", extraNote, nil), []string{"Do not merge"})
	if e := mustEntry(t, srv, "reuse-fix"); e.Goal != "existing goal" {
		t.Fatalf("goal=%q", e.Goal)
	}
	// Implement follows the plan in the issue and takes no note.
	setIssueViewLabels(t, srv, `[{"name":"plan"}]`)
	if prompt := start("42/implement", extraNote, map[string]any{"forceNew": true}); strings.Contains(prompt, extraNote) || !strings.Contains(prompt, "/goal") {
		t.Fatalf("implement prompt:\n%s", prompt)
	}
	if posted := strings.Join(api.Starts, "\n") + strings.Join(api.Sends, "\n"); posted == "" || strings.Contains(posted, extraNote) {
		t.Fatalf("Discord got %q", posted)
	}
	if strings.Contains(auditBlob(t, srv, ""), extraNote) {
		t.Fatal("the audit log has the note")
	}
}

func TestWebAPIExtraInstructionsOnPRs(t *testing.T) {
	t.Parallel()
	srv, _, c := prServer(t)
	for path, rule := range map[string]string{"/address-ci": "merge", "/address-review": "merge", "/agent-review": "do not run its code"} {
		id, e := wantWebUnit(t, srv, c.post(t, apiPR+path, map[string]any{"project": "proj", "forceNew": true, "extra": extraNote}))
		assertTurnHasExtra(t, waitTurnPrompt(t, srv, id), []string{rule})
		if strings.Contains(e.Goal, extraNote) {
			t.Fatalf("%s: goal=%q", path, e.Goal)
		}
	}
	if strings.Contains(auditBlob(t, srv, ""), extraNote) {
		t.Fatal("the audit log has the note")
	}
}
