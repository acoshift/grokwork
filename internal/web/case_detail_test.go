package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

func TestWebAPICaseDetailTellsTheStory(t *testing.T) {
	srv, cfg, _ := fixEnabledServer(t)
	pc := cfg.Projects["proj"]
	pc.SLA = map[string]config.SLATarget{"high": {FirstResponseMinutes: new(60), ResolutionMinutes: new(600)}}
	cfg.Projects["proj"] = pc
	stamp := func(ago time.Duration) string { return time.Now().Add(-ago).UTC().Format(time.RFC3339) }
	if err := srv.sessions.Set("w_story", sessionstore.Entry{
		Project: "proj", Mode: "case", Phase: sessionstore.PhaseFixing, CaseKey: "PROJ-7", Severity: "high",
		CustomerTitle: "Paid twice", Goal: "Paid twice", OwnerID: "u-support", OwnerName: "beam", ReporterID: "u-support", ReporterName: "beam",
		OpenedAt: stamp(5 * time.Hour), FirstResponseAt: stamp(3 * time.Hour),
		EscalatedAt: stamp(2 * time.Hour), EscalatedBy: "u-nobody-knows",
		PRs: []sessionstore.TrackedPR{{Owner: "acme", Repo: "app", Number: 9, State: "OPEN", CreatedAt: time.Now().Add(-time.Hour)}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, turn := range []history.Turn{
		{At: stamp(290 * time.Minute), User: "beam", Prompt: "Support case (severity high): Paid twice\n\nIntake notes:\nOrder 9313", Response: "Looks like a retry."},
		{At: stamp(280 * time.Minute), User: "beam", Prompt: "Sure?", Response: strings.Repeat("ใช่", caseTextRunes)},
		{At: stamp(90 * time.Minute), User: "mint", Prompt: "Fix it", Status: "error", Error: "max turns"},
		{At: stamp(80 * time.Minute), RunKind: bot.RunKindNotice, Response: "Not the agent"},
	} {
		turn.Project = "proj"
		if err := srv.history.Append("w_story", turn); err != nil {
			t.Fatal(err)
		}
	}

	c := webAPIAs(t, srv, "member-1", config.WebRoleMember)
	got := c.get(t, "/cases/PROJ-7").want(t, http.StatusOK)
	report := got.body["report"].(map[string]any)
	if report["text"] != "Order 9313" || report["intake"] != true || report["truncated"] != false {
		t.Errorf("report=%v", report)
	}
	reply := got.body["lastReply"].(map[string]any)
	if text := reply["text"].(string); reply["turn"] != 2.0 || reply["truncated"] != true || !strings.HasPrefix(text, "ใช่ใช่") || len([]rune(text)) != caseTextRunes {
		t.Errorf("lastReply turn=%v truncated=%v", reply["turn"], reply["truncated"])
	}
	var story []string
	for _, raw := range got.body["events"].([]any) {
		e := raw.(map[string]any)
		line := e["kind"].(string) + " " + e["by"].(string)
		if e["kind"] == "run" {
			line += map[float64]string{1: " x1", 2: " x2"}[e["count"].(float64)] + " " + e["status"].(string)
		}
		story = append(story, line)
	}
	// Newest first. Someone without a known name stays unnamed: no id on the page.
	if want := "pr |run mint x1 error|escalated |replied |run beam x2 done|opened beam"; strings.Join(story, "|") != want {
		t.Errorf("events=%q\nwant   %q", strings.Join(story, "|"), want)
	}
	sla := got.body["sla"].(map[string]any)
	first, resolution := sla["firstResponse"].(map[string]any), sla["resolution"].(map[string]any)
	if first["stopped"] != true || first["breached"] != true || first["dueAt"] != nil || first["targetMinutes"] != 60.0 {
		t.Errorf("firstResponse=%v", first)
	}
	due, err := time.Parse(time.RFC3339, resolution["dueAt"].(string))
	if left := time.Until(due); err != nil || left < 4*time.Hour+55*time.Minute || left > 5*time.Hour {
		t.Errorf("resolution=%v err=%v", resolution, err)
	}
	if got.body["needsEngineer"] != true {
		t.Errorf("needsEngineer=%v", got.body["needsEngineer"])
	}

	c.get(t, "/cases/w_story").want(t, http.StatusOK)
}

func TestWebAPICaseDetailWithoutARun(t *testing.T) {
	srv, _, _ := fixEnabledServer(t)
	seedCaseSession(t, srv, "w_bare", "member-1")
	got := webAPIAs(t, srv, "member-1", config.WebRoleMember).get(t, "/cases/w_bare").want(t, http.StatusOK)
	if got.body["report"].(map[string]any)["text"] != "" || got.body["lastReply"] != nil || len(got.body["events"].([]any)) != 0 || got.body["needsEngineer"] != false {
		t.Fatalf("body=%s", got.raw)
	}
}

// A case from Discord has no intake notes, so its first message stands in for them,
// unless that only repeats the title.
func TestWebAPICaseDetailFirstMessage(t *testing.T) {
	for prompt, want := range map[string]string{"Look at order 9313": "Look at order 9313", "Pay wall loops": ""} {
		srv, _, _ := fixEnabledServer(t)
		seedCaseSession(t, srv, "w_first", "member-1")
		if err := srv.history.Append("w_first", history.Turn{Project: "proj", Prompt: prompt}); err != nil {
			t.Fatal(err)
		}
		got := webAPIAs(t, srv, "member-1", config.WebRoleMember).get(t, "/cases/w_first").want(t, http.StatusOK)
		if report := got.body["report"].(map[string]any); report["text"] != want || report["intake"] != false {
			t.Errorf("%q: report=%v", prompt, report)
		}
	}
}
