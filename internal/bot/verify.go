package bot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const (
	defaultVerifyTimeoutMs = 600_000
	maxVerifyLogBytes      = 8 * 1024
)

var errVerifyFailed = errors.New("verify failed")

// handleVerify: @Grok /verify [name]
// Runs project verifyCommands without Grok; posts pass/fail card.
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
	project := e.Project
	if project == "" {
		parentID := parentChannelID(s, m.ChannelID)
		if p, err := b.resolveProject(parentID); err == nil {
			project = p.Name
		}
	}
	cmds := b.cfg.ProjectVerifyCommands(project)
	if len(cmds) == 0 {
		replyText(s, m, "No verify commands configured for this project. Admin: set `projects.*.verifyCommands` in config (name + command).")
		return
	}
	want := strings.TrimSpace(stripCmdPrefix(parsed.Prompt, "/verify", "verify"))
	toRun := filterVerifyCmds(cmds, want)
	if len(toRun) == 0 {
		var names []string
		for _, c := range cmds {
			names = append(names, c.Name)
		}
		replyText(s, m, fmt.Sprintf("Unknown verify `%s`. Configured: `%s`", want, strings.Join(names, "`, `")))
		return
	}
	cwd := e.Cwd
	if cwd == "" && len(liveRepos(e)) == 0 {
		if p, ok := b.cfg.ProjectPath(project); ok {
			cwd = p
		}
		if cwd == "" {
			replyText(s, m, "No cwd for verify.")
			return
		}
	}
	e.Cwd = cwd
	toRun, dirs, err := b.verifyDirs(e, toRun, want != "" && !strings.EqualFold(want, "all"))
	if err != nil {
		replyText(s, m, "Cannot verify: "+err.Error())
		return
	}

	replyText(s, m, fmt.Sprintf("Running **%d** verify command(s)…", len(toRun)))
	var cards []string
	var results []verifyResult
	var names []string
	allOK := true
	for i, cmd := range toRun {
		res := b.runOneVerify(dirs[i], cmd)
		results = append(results, res)
		names = append(names, res.Name)
		cards = append(cards, formatVerifyCard(res))
		if !res.OK {
			allOK = false
		}
		log.Printf("verify.run thread=%s name=%s ok=%v exit=%d", m.ChannelID, res.Name, res.OK, res.ExitCode)
	}
	// /verify runs admin-configured shell on the host, so it is audited even
	// though it changes no state of ours. Configured *names* only: the command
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
		b.storeLastVerify(m.ChannelID, results, "")
		return
	}
	b.storeLastVerify(m.ChannelID, results, msg.ID)
}

// storeLastVerify persists a compact verify snapshot for the web session panel.
func (b *Bot) storeLastVerify(threadID string, results []verifyResult, discordMsgID string) {
	if b == nil || b.sessions == nil || len(results) == 0 {
		return
	}
	lv := lastVerifyFromResults(results)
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

func (b *Bot) runOneVerify(cwd string, cmd config.VerifyCommand) verifyResult {
	timeoutMs := cmd.TimeoutMs
	if timeoutMs <= 0 {
		timeoutMs = defaultVerifyTimeoutMs
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutMs)*time.Millisecond)
	defer cancel()
	start := time.Now()
	// shell -c for project-defined commands (trusted admin config).
	c := exec.CommandContext(ctx, "sh", "-c", cmd.Command)
	c.Dir = cwd
	var buf bytes.Buffer
	c.Stdout = &buf
	c.Stderr = &buf
	err := c.Run()
	elapsed := time.Since(start)
	res := verifyResult{
		Name:    cmd.Name,
		Command: cmd.Command,
		Elapsed: elapsed,
		Log:     truncateBytes(buf.String(), maxVerifyLogBytes),
	}
	if ctx.Err() == context.DeadlineExceeded {
		res.OK = false
		res.ExitCode = -1
		res.Err = "timeout"
		return res
	}
	if err != nil {
		res.OK = false
		if ee, ok := err.(*exec.ExitError); ok {
			res.ExitCode = ee.ExitCode()
		} else {
			res.ExitCode = -1
			res.Err = err.Error()
		}
		return res
	}
	res.OK = true
	res.ExitCode = 0
	return res
}

// verifyDirs gives the folder each command runs in. A command named api/test runs
// in the repository api. One that names none runs where the session works, which
// must then be a single place. Commands of repositories that are not open are left
// out, unless the person asked for them by name.
func (b *Bot) verifyDirs(e sessionstore.Entry, cmds []config.VerifyCommand, asked bool) (run []config.VerifyCommand, dirs []string, err error) {
	repos := liveRepos(e)
	known := map[string]bool{}
	for _, dir := range b.projectRepoDirs(e.Project) {
		known[strings.ToLower(filepath.Base(dir))] = true
	}
	for _, c := range cmds {
		dir := e.Cwd
		repo, _, named := strings.Cut(c.Name, "/")
		if i := slices.IndexFunc(repos, func(r sessionstore.SessionRepo) bool { return strings.EqualFold(r.Name, repo) }); named && i >= 0 {
			dir = repos[i].Cwd
		} else if named && known[strings.ToLower(repo)] {
			if asked {
				return nil, nil, fmt.Errorf("%s: this session has not opened %s", c.Name, repo)
			}
			continue
		} else if dir == "" && len(repos) == 1 {
			dir = repos[0].Cwd
		} else if dir == "" && len(repos) > 1 {
			return nil, nil, fmt.Errorf("the command %s does not say its repository: an admin can name it %s/%s", c.Name, repos[0].Name, c.Name)
		}
		if dir == "" {
			return nil, nil, errNoWorktree
		}
		run, dirs = append(run, c), append(dirs, dir)
	}
	if len(run) == 0 {
		return nil, nil, errors.New("no verify command is for a repository this session has open")
	}
	return run, dirs, nil
}

func filterVerifyCmds(cmds []config.VerifyCommand, want string) []config.VerifyCommand {
	want = strings.TrimSpace(strings.ToLower(want))
	if want == "" || want == "all" {
		return cmds
	}
	var out []config.VerifyCommand
	for _, c := range cmds {
		if strings.EqualFold(c.Name, want) {
			out = append(out, c)
		}
	}
	return out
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
	if log := strings.TrimSpace(r.Log); log != "" {
		if len(log) > 1500 {
			log = log[len(log)-1500:]
			log = "…\n" + log
		}
		fmt.Fprintf(&b, "```\n%s\n```", log)
	}
	return b.String()
}

func truncateBytes(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	return s[len(s)-max:]
}

func clampDiscord(s string) string {
	if len(s) <= maxMsg {
		return s
	}
	return s[:maxMsg-20] + "\n…(truncated)"
}
