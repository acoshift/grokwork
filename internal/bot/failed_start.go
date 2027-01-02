package bot

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/timeline"
)

// recordFailedStart records a run that ended before its CLI was started. Without
// a turn, whoever follows the session by its turns takes the run before this one
// for the result. The turn names no agent or model, since none ran.
func (b *Bot) recordFailedStart(ctx context.Context, item taskItem, actor Actor, pol RunPolicy, reason string, elapsed time.Duration) {
	status := "error"
	if ctx.Err() != nil {
		status = "cancelled" // stopped, which is also what made the step fail
	}
	if pol.PrefixKind != "chat" {
		b.appendTimeline(item.threadID, timeline.KindNotice, timeline.Notice{
			Level: "warn",
			Text:  "Could not start the run: " + reason,
		})
		b.appendTimeline(item.threadID, timeline.KindRunDone, timeline.RunDone{
			Status:  status,
			Error:   reason,
			Elapsed: formatElapsed(elapsed),
		})
	}
	if b.history == nil {
		return
	}
	// One line without local paths: agents outside this host read it too.
	msg := audit.ScrubPaths(strings.Join(strings.Fields("Could not start the run: "+reason), " "))
	msgID := item.triggerMsgID
	if item.m != nil {
		msgID = item.m.ID
	}
	var files []savedAttachment
	if pol.PrefixKind == "chat" { // whoever asks again can still point at them
		files = withChatFileIDs(attachmentsFromPaths(item.attachmentPaths))
	}
	if err := b.history.AppendFiles(item.threadID, history.Turn{
		User:      actor.String(),
		UserID:    actor.ID,
		Via:       actor.Via,
		Prompt:    b.userFacingPrompt(item.threadID, item.parsed.Prompt),
		Status:    status,
		Error:     truncateRunes(msg, 240),
		Elapsed:   formatElapsed(elapsed),
		Project:   item.proj.Name,
		MessageID: msgID,
		RunKind:   pol.RunKind,
		Mode:      pol.Mode,
		Phase:     pol.Phase,
	}, historyFiles(files)); err != nil {
		log.Printf("error: history append thread=%s: %v", item.threadID, err)
	}
	b.limitChatFiles(item.threadID, files)
}
