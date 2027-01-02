package spend

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/quickreview"
)

// The figure that the limit uses is the one on the spend page, whatever happens to
// the logs in between.
func TestMonthsAgreesWithTheReport(t *testing.T) {
	dir := t.TempDir()
	hist, err := history.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	calls, err := quickreview.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 15, 12, 0, 0, 0, time.UTC)
	p := rates{"m": 1}
	add := func(thread, project, at, model string, tokens int) {
		t.Helper()
		turn := history.Turn{At: at, Prompt: "p", Project: project, Agent: "claude", Model: model}
		if tokens > 0 {
			turn.Usage = &history.Usage{InputTokens: tokens}
		}
		if thread == "" {
			err = calls.AddTurns(now, project, turn)
		} else {
			err = hist.Append(thread, turn)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	months := NewMonths(hist, calls)
	check := func(step string, unreported int) {
		t.Helper()
		// A second reader stands for a restart: it reads everything at once.
		for name, m := range map[string]*Months{"kept": months, "new": NewMonths(hist, calls)} {
			got, err := m.Project("app", p, now)
			if err != nil {
				t.Fatal(err)
			}
			rep, err := Build(both{hist, calls}, p, Query{Project: "app"})
			if err != nil {
				t.Fatal(err)
			}
			want := Row{}
			for _, r := range rep.ByMonth {
				if r.Key == "2026-08" {
					want = r
				}
			}
			if got.Dollars != want.Dollars || got.Turns != want.Turns || got.Priced != want.Priced || got.Unpriced != want.Unpriced || got.Unreported != unreported {
				t.Fatalf("%s, %s: %+v, the report has %+v", step, name, got, want)
			}
		}
	}
	check("nothing", 0)
	add("a", "app", "2026-07-31T23:59:59Z", "m", 1_000_000)
	add("a", "app", "2026-08-01T00:00:00Z", "m", 1_000_000)
	add("a", "other", "2026-08-02T00:00:00Z", "m", 1_000_000)
	check("one log", 0)
	add("", "app", "2026-08-03T00:00:00Z", "m", 2_000_000)
	add("", "app", "2026-07-03T00:00:00Z", "m", 2_000_000)
	check("a call", 0)
	add("b", "app", "2026-08-04T00:00:00Z", "no-price", 5)
	add("b", "app", "2026-08-04T00:00:00Z", "m", 0)
	add("", "app", "2026-08-04T00:00:00Z", "m", 0)
	check("not known", 2)
	add("a", "app", "2026-08-05T00:00:00Z", "m", 3_000_000)
	check("more in a log", 2)
	if err := hist.Delete("b"); err != nil {
		t.Fatal(err)
	}
	check("a deleted log", 1)
	if got, _ := months.Project("app", p, now); got.Dollars != 6 || got.Key != "2026-08" || !got.Minimum() {
		t.Fatalf("got=%+v", got)
	}
	p["m"] = 2
	check("another price", 1)
}

// Asking again opens only the logs that changed.
func TestMonthsReadsOnlyWhatChanged(t *testing.T) {
	dir := t.TempDir()
	hist, err := history.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, id := range []string{"a", "b", "old"} {
		if err := hist.Append(id, history.Turn{Prompt: "p", Project: "app"}); err != nil {
			t.Fatal(err)
		}
	}
	before := now.AddDate(0, -2, 0)
	if err := os.Chtimes(filepath.Join(dir, "history", "old.json"), before, before); err != nil {
		t.Fatal(err)
	}
	m := NewMonths(hist, nil)
	reads := func() int64 {
		was := hist.GetCalls()
		if _, err := m.Project("app", nil, now); err != nil {
			t.Fatal(err)
		}
		return hist.GetCalls() - was
	}
	if n := reads(); n != 2 {
		t.Fatalf("the first time read %d logs", n)
	}
	if n := reads(); n != 0 {
		t.Fatalf("read %d logs, and nothing changed", n)
	}
	if err := hist.Append("a", history.Turn{Prompt: "q", Project: "app"}); err != nil {
		t.Fatal(err)
	}
	if n := reads(); n != 1 || hist.WalkCalls() != 0 {
		t.Fatalf("read %d logs for one change", n)
	}
}

// rates prices input tokens in dollars per million.
type rates map[string]float64

func (r rates) PriceTokens(model string, t config.TokenCounts) (float64, bool) {
	v, ok := r[model]
	return v * float64(t.Input) / 1e6, ok
}

type both struct {
	a, b ThreadSource
}

func (x both) Walk(fn func(history.Thread) error) error {
	if err := x.a.Walk(fn); err != nil {
		return err
	}
	return x.b.Walk(fn)
}

func TestMonthsNamesTheModelsInUse(t *testing.T) {
	hist, err := history.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, turn := range []history.Turn{
		{Model: "claude-opus-5", At: now.Add(-time.Second).Format(time.RFC3339)},
		{Model: "claude-opus-5", At: now.Format(time.RFC3339)},
		{Model: "grok-4.5", At: now.AddDate(0, -2, 0).Format(time.RFC3339)},
		{At: now.Format(time.RFC3339)},
	} {
		if err := hist.Append("a", turn); err != nil {
			t.Fatal(err)
		}
	}
	got, err := NewMonths(hist, nil).Models(now)
	if err != nil || len(got) != 1 || !got["claude-opus-5"].Equal(now.Truncate(time.Second)) {
		t.Fatalf("models = %v %v", got, err)
	}
}
