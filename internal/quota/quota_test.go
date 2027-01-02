package quota

import (
	"testing"
	"time"
)

var now = time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)

func TestUnknownAccountIsNotBlocked(t *testing.T) {
	var s Store
	r := s.Get("grok", now)
	if _, blocked := r.Blocked("grok-4.7"); blocked || r.Known() {
		t.Fatalf("reading=%+v", r)
	}
}

func TestRecordKeepsWindowsItDoesNotName(t *testing.T) {
	var s Store
	s.Record("claude", "m", Update{Windows: []Window{{"five_hour", 4, now.Add(time.Hour)}, {"seven_day", 60, now.Add(48 * time.Hour)}}}, now)
	s.Record("claude", "m", Update{Windows: []Window{{"five_hour", 9, now.Add(time.Hour)}}}, now)
	r := s.Get("claude", now)
	if len(r.Windows) != 2 || r.Windows[0].UsedPercent != 9 || r.Fullest().Name != "seven_day" {
		t.Fatalf("windows=%+v", r.Windows)
	}
	// After the short window's reset its use is unknown.
	if r = s.Get("claude", now.Add(2*time.Hour)); len(r.Windows) != 1 || r.Windows[0].Name != "seven_day" {
		t.Fatalf("after reset: %+v", r.Windows)
	}
}

func TestFullWindowBlocksUntilTheLastReset(t *testing.T) {
	var s Store
	last := now.Add(48 * time.Hour)
	s.Record("claude", "m", Update{Windows: []Window{{"seven_day", 100, last}, {"five_hour", 100, now.Add(time.Hour)}}}, now)
	until, blocked := s.Get("claude", now).Blocked("m")
	if !blocked || !until.Equal(last) {
		t.Fatalf("until=%v blocked=%v", until, blocked)
	}
}

func TestRefusals(t *testing.T) {
	var s Store
	end := now.Add(time.Hour)
	blocked := func(model string, at time.Time) bool {
		_, b := s.Get("claude", at).Blocked(model)
		return b
	}
	s.Record("claude", "opus", Update{Refused: true, ModelOnly: true, RefusedUntil: end}, now)
	if !blocked("opus", now) || blocked("haiku", now) || blocked("opus", end) {
		t.Fatal("a refusal for one model must block that model until its reset, and no other")
	}
	// Another model going through says nothing about opus.
	s.Record("claude", "haiku", Update{}, now)
	if !blocked("opus", now) {
		t.Fatal("haiku lifted the block on opus")
	}
	s.Record("claude", "opus", Update{}, now)
	if blocked("opus", now) {
		t.Fatal("opus went through but is still blocked")
	}
	s.Record("claude", "opus", Update{Refused: true}, now)
	if !blocked("haiku", now) || blocked("haiku", now.Add(defaultBlock)) {
		t.Fatal("a refusal with no reset time must block the account for defaultBlock")
	}
}

func TestReadingIsDetached(t *testing.T) {
	var s Store
	s.Record("grok", "m", Update{Windows: []Window{{"weekly", 10, time.Time{}}}}, now)
	s.Get("grok", now).Windows[0].UsedPercent = 99
	if got := s.Get("grok", now).Windows[0].UsedPercent; got != 10 {
		t.Fatalf("used=%v", got)
	}
}

func TestAskingKeepsARefusal(t *testing.T) {
	var s Store
	now := time.Now()
	until := now.Add(time.Hour)
	s.Record("claude", "opus", Update{Refused: true, RefusedUntil: until}, now)
	s.Record("claude", "", Update{Asked: true, Windows: []Window{{Name: "five_hour", UsedPercent: 40}}}, now)
	r := s.Get("claude", now)
	if got, blocked := r.Blocked("opus"); !blocked || !got.Equal(until) || !r.Known() {
		t.Fatalf("until=%v blocked=%v reading=%+v", got, blocked, r)
	}
	s.Record("claude", "opus", Update{}, now)
	if _, blocked := s.Get("claude", now).Blocked("opus"); blocked {
		t.Fatal("a request that went through did not end the refusal")
	}
}
