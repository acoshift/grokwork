package quota

import (
	"testing"
	"time"
)

func TestDown(t *testing.T) {
	var s Store
	now := time.Now()
	down := func(model string, at time.Time) bool { return s.Get("claude", at).Down(model) }
	s.MarkDown("claude", "opus", now)
	if !down("opus", now) || down("haiku", now) || down("", now) {
		t.Error("one model that did not answer is not the account")
	}
	// A poll that worked says nothing about the models.
	s.Record("claude", "", Update{Windows: []Window{{Name: "weekly", UsedPercent: 5}}}, now)
	if !down("opus", now) {
		t.Error("a usage reading cleared it")
	}
	s.MarkDown("claude", "", now)
	if !down("haiku", now) || !down("", now) {
		t.Error("the account is down for every model")
	}
	s.MarkUp("claude", "haiku", now)
	if down("haiku", now) || !down("opus", now) {
		t.Error("an answer from one model clears the account, not the other model")
	}
	if down("opus", now.Add(downFor)) {
		t.Error("never tried again")
	}
	if _, blocked := s.Get("claude", now).Blocked("opus"); blocked {
		t.Error("down is not a plan limit")
	}
}
