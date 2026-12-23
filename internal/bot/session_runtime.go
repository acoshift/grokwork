package bot

import (
	"slices"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// SessionRuntimeInfo is the live run state for one unit (API status).
// LiveText, cwd, and branch stay off this struct on purpose.
type SessionRuntimeInfo struct {
	Running   bool
	QueueLen  int
	Activity  string
	Phases    string
	StartedAt time.Time
	Elapsed   string
}

// SessionRuntime loads one threadState (never LoadOrStore) and does not scan
// StatusSnapshot or leak LiveText.
func (b *Bot) SessionRuntime(threadID string) SessionRuntimeInfo {
	if b == nil || threadID == "" {
		return SessionRuntimeInfo{}
	}
	v, ok := b.states.Load(threadID)
	if !ok {
		return SessionRuntimeInfo{}
	}
	st := v.(*threadState)
	st.mu.Lock()
	defer st.mu.Unlock()
	info := SessionRuntimeInfo{QueueLen: len(st.queue), Running: st.job != nil}
	if st.job != nil {
		info.StartedAt = st.job.start
		if !st.job.start.IsZero() {
			info.Elapsed = formatElapsed(time.Since(st.job.start))
		}
		st.job.mu.Lock()
		info.Activity = st.job.activity
		info.Phases = st.job.phases
		st.job.mu.Unlock()
	}
	return info
}

func tokenCollaborators(ent *sessionstore.Entry) []string {
	if ent == nil {
		return nil
	}
	var ids []string
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || config.ActorKind(id) != config.ActorKindToken {
			return
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	add(ent.OwnerID)
	for _, id := range ent.CoOwnerIDs {
		add(id)
	}
	add(ent.CreatedBy)
	return ids
}
