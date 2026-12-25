package bot

import (
	"testing"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// An answered question cannot be answered again, so one whose run was refused
// must be open afterwards.
func TestDecisionClickReopensWhenTheStartIsRefused(t *testing.T) {
	b, _ := auditCapsBot(t)
	s := auditTestSession(t)
	if err := b.sessions.Set("th-1", sessionstore.Entry{
		Project: "app", OwnerID: "u1",
		OpenQuestions: []sessionstore.OpenQuestion{{ID: "q1", Text: "Ship?", Status: "open", Options: []string{"Yes", "No"}}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := FillQueueForTest(b, "th-1", "app"); err != nil {
		t.Fatal(err)
	}
	defer FinishRunForTest(b, "th-1")
	b.onInteraction(s, auditInteraction(decisionPrefix+"th-1:q1:0", "th-1", "u1"))
	if ev := onlyEvent(t, b); ev.Action != audit.ActionSessionStart || ev.OK {
		t.Fatalf("audit=%+v", ev)
	}
	if e, _ := b.sessions.Get("th-1"); e.OpenQuestions[0].Status != "open" || e.OpenQuestions[0].Answer != "" {
		t.Fatalf("question=%+v", e.OpenQuestions[0])
	}
}

func TestAnswerQuestionReopenLeavesANewerQuestion(t *testing.T) {
	b, _ := auditCapsBot(t)
	set := func(q sessionstore.OpenQuestion) {
		t.Helper()
		if err := b.sessions.Set("th-1", sessionstore.Entry{Project: "app", OpenQuestions: []sessionstore.OpenQuestion{q}}); err != nil {
			t.Fatal(err)
		}
	}
	set(sessionstore.OpenQuestion{ID: "q1", Status: "open", AskedAt: "a"})
	reopen, err := b.AnswerQuestion("th-1", "q1", "Yes")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.AnswerQuestion("th-1", "q1", "No"); err == nil {
		t.Error("answered twice")
	}
	if _, err := b.AnswerQuestion("th-1", "q2", "No"); err == nil {
		t.Error("answered a question that does not exist")
	}
	newer := sessionstore.OpenQuestion{ID: "q1", Status: "answered", Answer: "Yes", AskedAt: "b"}
	set(newer)
	reopen()
	if e, _ := b.sessions.Get("th-1"); e.OpenQuestions[0].Status != "answered" {
		t.Errorf("reopen touched a newer question: %+v", e.OpenQuestions[0])
	}
}
