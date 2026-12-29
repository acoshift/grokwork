package bot

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const maxVerifyLogBytes = 8 * 1024

var errVerifyFailed = errors.New("verify failed")

// handleVerify: @Grok /verify [name]
// Runs the session's checks without Grok; posts pass/fail card.
func (b *Bot) handleVerify(s *discordgo.Session, m *discordgo.MessageCreate, parsed Parsed) {
	if !isThread(s, m.ChannelID) {
		replyText(s, m, "Use `@Grok /verify` inside a Grok thread.")
		return
	}
	e, ok := b.sessions.Get(m.ChannelID)
	if !ok {
		replyText(s, m, "No session for this thread yet.")
		return
	}
	if e.Project == "" {
		if p, err := b.resolveProject(parentChannelID(s, m.ChannelID)); err == nil {
			e.Project = p.Name
		}
	}
	project := e.Project
	if e.Cwd == "" && len(liveRepos(e)) == 0 {
		e.Cwd, _ = b.cfg.ProjectPath(project)
	}
	want := strings.TrimSpace(stripCmdPrefix(parsed.Prompt, "/verify", "verify"))
	v, err := b.prepareVerify(m.ChannelID, e, want, b.authorActorID(m), false)
	if err != nil {
		replyText(s, m, "Cannot verify: "+audit.ScrubPaths(err.Error()))
		return
	}

	replyText(s, m, fmt.Sprintf("Running **%d** check(s)…", len(v.names)))
	var cards []string
	results := v.run()
	names := v.names
	allOK := true
	for _, res := range results {
		cards = append(cards, formatVerifyCard(res))
		if !res.OK {
			allOK = false
		}
		log.Printf("verify.run thread=%s name=%s ok=%v exit=%d", m.ChannelID, res.Name, res.OK, res.ExitCode)
	}
	// /verify runs the repository's shell commands on the host, so it is audited even
	// though it changes no state of ours. The *names* only: the command
	// strings and their output routinely contain paths, and the log is not the
	// place to re-derive a failure — the thread card has it.
	var verifyErr error
	if !allOK {
		verifyErr = errVerifyFailed
	}
	b.auditCmdMsg(audit.ActionVerifyRun, m, project, verifyErr, map[string]any{
		"names": names,
	})
	body := strings.Join(cards, "\n\n")
	if !allOK {
		body = "**Verify failed**\n\n" + body
	} else {
		body = "**Verify passed**\n\n" + body
	}
	msg, err := s.ChannelMessageSend(m.ChannelID, sanitizeDiscordContent(clampDiscord(body)))
	if err != nil {
		log.Printf("error: verify card: %v", err)
		// Still persist result for web session panel.
		b.storeLastVerify(m.ChannelID, results, v.runID, "")
		return
	}
	b.storeLastVerify(m.ChannelID, results, v.runID, msg.ID)
}

// storeLastVerify persists a compact verify snapshot for the web session panel.
func (b *Bot) storeLastVerify(threadID string, results []verifyResult, runID, discordMsgID string) {
	if b == nil || b.sessions == nil || len(results) == 0 {
		return
	}
	lv := lastVerifyFromResults(results)
	lv.RunID = runID
	_, _, _ = b.sessions.Patch(threadID, func(ent *sessionstore.Entry) {
		if discordMsgID != "" {
			ent.VerifyMsgID = discordMsgID
		}
		ent.LastVerify = lv
		_ = sessionstore.ClampWave2Fields(ent)
	})
}

func lastVerifyFromResults(results []verifyResult) *sessionstore.LastVerify {
	if len(results) == 0 {
		return nil
	}
	allOK := true
	var names []string
	var parts []string
	var logTail string
	exit := 0
	for _, r := range results {
		names = append(names, r.Name)
		status := "pass"
		if !r.OK {
			allOK = false
			status = "fail"
			exit = r.ExitCode
		}
		parts = append(parts, fmt.Sprintf("%s %s · %s", r.Name, status, r.Elapsed.Round(time.Millisecond)))
		if r.Log != "" {
			logTail = r.Log
		}
	}
	if allOK {
		exit = 0
	}
	if len(logTail) > 1200 {
		logTail = "…\n" + logTail[len(logTail)-1200:]
	}
	return &sessionstore.LastVerify{
		Name:     strings.Join(names, ", "),
		OK:       allOK,
		ExitCode: exit,
		At:       time.Now().UTC().Format(time.RFC3339),
		Summary:  strings.Join(parts, "; "),
		LogTail:  logTail,
	}
}

type verifyResult struct {
	Name     string
	Command  string
	OK       bool
	ExitCode int
	Log      string
	Elapsed  time.Duration
	Err      string
}

func formatVerifyCard(r verifyResult) string {
	status := "pass"
	if !r.OK {
		status = "fail"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "**`%s`** · **%s** · exit `%d` · %s\n", r.Name, status, r.ExitCode, r.Elapsed.Round(time.Millisecond))
	fmt.Fprintf(&b, "```\n%s\n```\n", r.Command)
	if r.Err != "" {
		fmt.Fprintf(&b, "_%s_\n", r.Err)
	}
	// A check runs in the data folder, and compilers print whole paths.
	if log := strings.TrimSpace(audit.ScrubPaths(r.Log)); log != "" {
		if len(log) > 1500 {
			log = log[len(log)-1500:]
			log = "…\n" + log
		}
		fmt.Fprintf(&b, "```\n%s\n```", log)
	}
	return b.String()
}

func clampDiscord(s string) string {
	if len(s) <= maxMsg {
		return s
	}
	return s[:maxMsg-20] + "\n…(truncated)"
}
