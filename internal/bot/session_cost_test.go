package bot

import (
	"slices"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/schedule"
)

func TestSessionCost(t *testing.T) {
	b, _ := testAddressBot(t)
	b.cfg.ModelRates = map[string]config.ModelRate{"claude-opus-5": {InputPerMTok: new(5.0), OutputPerMTok: new(25.0)}}
	add := func(id string, turn history.Turn) {
		t.Helper()
		turn.Project = "app"
		if err := b.history.Append(id, turn); err != nil {
			t.Fatal(err)
		}
	}
	million := &history.Usage{InputTokens: 1_000_000}
	if _, _, known := b.SessionCost("none"); known {
		t.Error("a session without a run has a cost")
	}
	old := time.Now().UTC().AddDate(0, -2, 0).Format(time.RFC3339)
	add("s", history.Turn{At: old, Agent: "claude", Model: "claude-opus-5", Status: "done", Usage: million})
	if usd, unpriced, known := b.SessionCost("s"); usd != 5 || len(unpriced) != 0 || !known {
		t.Errorf("one run: %v %v %v", usd, unpriced, known)
	}
	add("s", history.Turn{Agent: "claude", Model: "claude-opus-5", Status: "done", Usage: million})
	add("s", history.Turn{Agent: "grok", Model: "grok-9", Status: "done", Usage: million})
	if usd, unpriced, known := b.SessionCost("s"); usd != 10 || !slices.Equal(unpriced, []string{"grok-9"}) || !known {
		t.Errorf("three runs: %v %v %v", usd, unpriced, known)
	}
	add("free", history.Turn{Agent: "grok", Model: "grok-9", Status: "done", Usage: million})
	if _, unpriced, known := b.SessionCost("free"); known || len(unpriced) != 1 {
		t.Errorf("without a price: known=%v %v", known, unpriced)
	}
	// The month's limit leaves out the run of two months ago.
	usd, unpriced := b.ScheduleSpend(schedule.Schedule{Runs: []schedule.Run{{SessionID: "s"}, {SessionID: "s"}, {SessionID: "gone"}}}, time.Now())
	if usd != 5 || !slices.Equal(unpriced, []string{"grok-9"}) {
		t.Errorf("month: %v %v", usd, unpriced)
	}
}
