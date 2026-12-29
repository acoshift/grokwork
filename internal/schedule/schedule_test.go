package schedule

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCadenceNext(t *testing.T) {
	for _, tc := range []struct {
		name  string
		c     Cadence
		after string
		want  []string
	}{
		{"daily", Cadence{Every: Daily, Time: "09:00", Zone: "Asia/Bangkok"}, "2026-12-29T03:00:00Z", []string{"2026-12-30T02:00:00Z", "2026-12-31T02:00:00Z"}},
		{"daily, later today", Cadence{Every: Daily, Time: "09:00", Zone: "Asia/Bangkok"}, "2026-12-29T01:59:59Z", []string{"2026-12-29T02:00:00Z"}},
		{"exactly due is not next", Cadence{Every: Daily, Time: "09:00", Zone: "Asia/Bangkok"}, "2026-12-29T02:00:00Z", []string{"2026-12-30T02:00:00Z"}},
		// 23:00 on Sunday in UTC is Monday in Bangkok.
		{"weekly by the zone's day", Cadence{Every: Weekly, Time: "06:30", Days: []int{1, 4}, Zone: "Asia/Bangkok"}, "2027-01-02T00:00:00Z", []string{"2027-01-03T23:30:00Z", "2027-01-06T23:30:00Z", "2027-01-10T23:30:00Z"}},
		{"monthly, short months", Cadence{Every: Monthly, Time: "00:00", Day: 31, Zone: "UTC"}, "2027-01-15T00:00:00Z", []string{"2027-01-31T00:00:00Z", "2027-02-28T00:00:00Z", "2027-03-31T00:00:00Z"}},
		{"hourly", Cadence{Every: Hourly, Time: "00:15", Zone: "UTC"}, "2026-12-29T10:15:00Z", []string{"2026-12-29T11:15:00Z", "2026-12-29T12:15:00Z"}},
		{"hourly, half-hour zone", Cadence{Every: Hourly, Time: "00:00", Zone: "Asia/Kolkata"}, "2026-12-29T10:00:00Z", []string{"2026-12-29T10:30:00Z"}},
		// New York skips 02:30 on 14 March 2027, and has 01:30 twice on 7 November.
		{"clock forward", Cadence{Every: Daily, Time: "02:30", Zone: "America/New_York"}, "2027-03-13T12:00:00Z", []string{"2027-03-14T06:30:00Z", "2027-03-15T06:30:00Z"}},
		{"clock back runs once", Cadence{Every: Daily, Time: "01:30", Zone: "America/New_York"}, "2027-11-06T12:00:00Z", []string{"2027-11-07T05:30:00Z", "2027-11-08T06:30:00Z"}},
	} {
		c, err := tc.c.Clean()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		at, _ := time.Parse(time.RFC3339, tc.after)
		for _, want := range tc.want {
			if at = c.Next(at); at.Format(time.RFC3339) != want {
				t.Errorf("%s: got %s, want %s", tc.name, at.Format(time.RFC3339), want)
				break
			}
		}
	}
}

func TestCadenceClean(t *testing.T) {
	for _, bad := range []Cadence{
		{}, {Every: Daily, Time: "9", Zone: "UTC"}, {Every: Daily, Time: "25:00", Zone: "UTC"},
		{Every: Daily, Time: "09:00"}, {Every: Daily, Time: "09:00", Zone: "Local"}, {Every: Daily, Time: "09:00", Zone: "../etc/passwd"},
		{Every: Weekly, Time: "09:00", Zone: "UTC"}, {Every: Weekly, Time: "09:00", Zone: "UTC", Days: []int{7}}, {Every: Weekly, Time: "09:00", Zone: "UTC", Days: []int{-1, 2}},
		{Every: Monthly, Time: "09:00", Zone: "UTC"}, {Every: Monthly, Time: "09:00", Zone: "UTC", Day: 32}, {Every: "minute", Time: "09:00", Zone: "UTC"},
	} {
		if _, err := bad.Clean(); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
	for want, c := range map[string]Cadence{
		"every hour at :05":                        {Every: Hourly, Time: "13:05", Zone: "UTC"},
		"every day at 09:00":                       {Every: Daily, Time: "9:00", Zone: "UTC", Days: []int{3}, Day: 9},
		"every weekday at 09:00":                   {Every: Weekly, Time: "09:00", Zone: "UTC", Days: []int{5, 4, 3, 2, 1, 1}},
		"every Sunday, Monday and Friday at 09:00": {Every: Weekly, Time: "09:00", Zone: "UTC", Days: []int{5, 0, 1}},
		"on day 31 of every month at 09:00":        {Every: Monthly, Time: "09:00", Zone: "UTC", Day: 31},
	} {
		got, err := c.Clean()
		if err != nil || got.String() != want {
			t.Errorf("got %q, %v, want %q", got.String(), err, want)
		}
	}
}

func draft() Draft {
	return Draft{Name: "Weekly  deps", Prompt: "Update them", When: Cadence{Every: Daily, Time: "09:00", Zone: "UTC"}}
}

func TestStore(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 29, 8, 0, 0, 0, time.UTC)
	for _, edit := range []func(*Draft){
		func(d *Draft) { d.Name = " " }, func(d *Draft) { d.Prompt = "" }, func(d *Draft) { d.LimitUSD = -1 },
		func(d *Draft) { d.LimitUSD = math.NaN() }, func(d *Draft) { d.When.Zone = "" }, func(d *Draft) { d.Name = strings.Repeat("x", 100) },
	} {
		d := draft()
		edit(&d)
		if _, err := s.Save("app", "", d, "u1", "One", now); err == nil {
			t.Errorf("%+v was saved", d)
		}
	}
	x, err := s.Save("app", "", draft(), "u1", "One", now)
	if err != nil || x.Name != "Weekly deps" || !x.NextAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("%+v %v", x, err)
	}
	if _, err := s.Get("other", x.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another project reads it: %v", err)
	}
	if _, err := s.Save("other", x.ID, draft(), "u9", "", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another project changes it: %v", err)
	}
	if len(s.Due(now)) != 0 || len(s.Due(now.Add(time.Hour))) != 1 {
		t.Fatal("due at the wrong time")
	}
	// Written down, and then the process ends.
	if _, err := s.Update("app", x.ID, func(x *Schedule) error { x.AddRun(Run{At: now}); return nil }); err != nil {
		t.Fatal(err)
	}
	if s, err = New(dir); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get("app", x.ID)
	if err != nil || len(got.Runs) != 1 || got.Runs[0].Error != errCutOff {
		t.Fatalf("%+v %v", got, err)
	}
	got.Runs[0].Error = "changed by a caller"
	if again, _ := s.Get("app", x.ID); again.Runs[0].Error != errCutOff {
		t.Fatal("the store shares its runs")
	}
	// Saving again gives it to whoever saved.
	if got, err = s.Save("app", x.ID, draft(), "u2", "Two", now.Add(48*time.Hour)); err != nil || got.OwnerID != "u2" || len(got.Runs) != 1 || !got.NextAt.Equal(now.Add(49*time.Hour)) {
		t.Fatalf("%+v %v", got, err)
	}
	for _, stopped := range []string{"", "its owner left"} {
		if _, err := s.Update("app", x.ID, func(x *Schedule) error { x.Paused, x.Stopped = true, stopped; return nil }); err != nil {
			t.Fatal(err)
		}
		// Saving revives what grokwork stopped, and not what a person paused.
		if got, err := s.Save("app", x.ID, draft(), "u2", "Two", now); err != nil || got.Paused != (stopped == "") || got.Stopped != "" {
			t.Fatalf("stopped=%q: %+v %v", stopped, got, err)
		}
	}
	if err := s.RewriteActor(func(id string) bool { return id == "u2" }, "u3"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get("app", x.ID); got.OwnerID != "u3" {
		t.Fatalf("owner=%q", got.OwnerID)
	}
	if err := s.Delete("app", x.ID); err != nil || len(s.List("app")) != 0 {
		t.Fatalf("not deleted: %v", err)
	}

	path := filepath.Join(dir, "schedules.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir); err == nil {
		t.Fatal("a broken file was taken for an empty one")
	}
	if raw, _ := os.ReadFile(path); string(raw) != "{broken" {
		t.Fatal("the broken file was replaced")
	}
}

func TestAddRunFoldsSkips(t *testing.T) {
	var s Schedule
	s.AddRun(Run{SessionID: "a"})
	for range 5 {
		s.AddRun(Run{Skipped: "limit"})
	}
	s.AddRun(Run{Skipped: "busy"})
	if len(s.Runs) != 3 || s.LastSession() != "a" {
		t.Fatalf("%+v", s.Runs)
	}
}
