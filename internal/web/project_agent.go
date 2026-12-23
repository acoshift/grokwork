package web

import (
	"cmp"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/moonrhythm/hime"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/history"
)

// The Agent page: one person's chat with a project's agent, and the sessions
// that chat started. Every route is behind the projectAgent flag and member.

const (
	// agentTurnsShown bounds the transcript. A chat has no end, and its region is
	// rendered again whenever any session on the host changes.
	agentTurnsShown = 30
	agentTasksShown = 8
)

// agentChat is the page's own data.
type agentChat struct {
	Turns   []history.Turn // newest first, notices included
	Older   int            // turns left out; ?all=1 shows them
	All     bool
	Tasks   []history.Summary
	Started bool   // there is a conversation to start over
	Draft   string // a message that was not sent
	Off     string // why the agent cannot run on this host
}

func projectAgentPath(project string) string {
	return "/projects/" + url.PathEscape(project) + "/agent"
}

// agentPage is the data every part of the page shares, with the viewer's chat id
// ("" before the first message).
func (s *Server) agentPage(ctx *hime.Context) (d pageData, chatID string, err error) {
	project := strings.TrimSpace(ctx.PathValue("project"))
	if err := s.ensureProjectAccess(ctx, project); err != nil {
		return d, "", err
	}
	d = s.basePage(ctx)
	d.Title = project + " · Agent"
	d.IsAgent = true
	d.Project = project
	if !s.cfg.AgentMCPEnabled() {
		d.AgentChat.Off = bot.ErrProjectAgentNoTools.Error()
	}
	chatID = s.bot.FindProjectAgent(project, d.UserID)
	d.AgentChat.Started = chatID != ""
	return d, chatID, nil
}

func (s *Server) attachAgentRun(d *pageData, chatID string) {
	if chatID == "" {
		return
	}
	for _, r := range s.bot.StatusSnapshot().ActiveRuns {
		if r.ThreadID == chatID {
			d.RunBusy = true
			d.RunElapsed = r.Elapsed
			d.RunActivity = r.Activity
			d.RunPrompt = r.Prompt
			d.RunLiveText = r.LiveText
			break
		}
	}
	d.QueueItems = s.bot.QueueItems(chatID)
}

func (s *Server) attachAgentTurns(ctx *hime.Context, d *pageData, chatID string) {
	if chatID == "" {
		return
	}
	d.AgentChat.All = ctx.FormValue("all") == "1"
	th, err := s.history.Get(chatID)
	if err != nil {
		return
	}
	turns := th.Turns
	if n := len(turns) - agentTurnsShown; n > 0 && !d.AgentChat.All {
		d.AgentChat.Older = n
		turns = turns[n:]
	}
	slices.Reverse(turns)
	d.AgentChat.Turns = turns
}

func (s *Server) attachAgentTasks(d *pageData, chatID string) {
	rows := mergeSessionRows(nil, s.bot.ProjectAgentTasks(chatID))
	annotateSessionRunning(rows, s.bot)
	slices.SortStableFunc(rows, func(x, y history.Summary) int {
		if x.Running == y.Running {
			return cmp.Compare(y.UpdatedAt, x.UpdatedAt)
		}
		if x.Running {
			return -1
		}
		return 1
	})
	d.AgentChat.Tasks = rows[:min(len(rows), agentTasksShown)]
}

func (s *Server) projectAgentPage(ctx *hime.Context) error {
	return s.renderAgentPage(ctx, strings.TrimSpace(ctx.FormValue("err")), "")
}

// renderAgentPage shows the page. draft is a message that could not be sent, put
// back in the composer so it is not lost.
func (s *Server) renderAgentPage(ctx *hime.Context, errText, draft string) error {
	d, chatID, err := s.agentPage(ctx)
	if err != nil {
		return forbiddenProject(ctx, err)
	}
	d.Error = errText
	d.AgentChat.Draft = draft
	s.attachAgentRun(&d, chatID)
	s.attachAgentTurns(ctx, &d, chatID)
	s.attachAgentTasks(&d, chatID)
	return s.viewPage(ctx, "agent", d)
}

func (s *Server) partialProjectAgent(ctx *hime.Context) error {
	d, chatID, err := s.agentPage(ctx)
	if err != nil {
		return forbiddenProject(ctx, err)
	}
	s.attachAgentRun(&d, chatID)
	s.attachAgentTurns(ctx, &d, chatID)
	return s.viewFragment(ctx, "agent", "agent_live", d)
}

// partialProjectAgentRun is the dashboard tick, about every 2s while anything on
// the host runs, so it must not open the transcript.
func (s *Server) partialProjectAgentRun(ctx *hime.Context) error {
	d, chatID, err := s.agentPage(ctx)
	if err != nil {
		return forbiddenProject(ctx, err)
	}
	s.attachAgentRun(&d, chatID)
	return s.viewFragment(ctx, "agent", "agent_run", d)
}

func (s *Server) partialProjectAgentTasks(ctx *hime.Context) error {
	d, chatID, err := s.agentPage(ctx)
	if err != nil {
		return forbiddenProject(ctx, err)
	}
	s.attachAgentTasks(&d, chatID)
	return s.viewFragment(ctx, "agent", "agent_tasks", d)
}

func (s *Server) postProjectAgent(ctx *hime.Context) error {
	project := strings.TrimSpace(ctx.PathValue("project"))
	if err := s.ensureProjectAccess(ctx, project); err != nil {
		return forbiddenProject(ctx, err)
	}
	prompt := strings.TrimSpace(ctx.PostFormValue("prompt"))
	var res bot.FixStartResult
	err := s.checkStartRate(ctx)
	if err == nil {
		res, err = s.bot.StartProjectAgent(bot.ProjectAgentOpts{Project: project, Actor: s.fixActor(ctx), Prompt: prompt})
	}
	s.auditAction(ctx, audit.ActionProjectAgentMessage, err, map[string]any{
		"project": project, "threadId": res.ThreadID, "status": string(res.Status), "queuePos": res.QueuePos,
	})
	if err != nil {
		return s.renderAgentPage(ctx, err.Error(), prompt)
	}
	return ctx.Redirect(projectAgentPath(project))
}

// agentChatAction resolves the viewer's own chat for a control on the page. The
// chat is looked up, never named by the request.
func (s *Server) agentChatAction(ctx *hime.Context, act func(project, chatID string) error) error {
	project := strings.TrimSpace(ctx.PathValue("project"))
	if err := s.ensureProjectAccess(ctx, project); err != nil {
		return forbiddenProject(ctx, err)
	}
	userID, _ := s.sessionIdentity(ctx)
	loc := projectAgentPath(project)
	if err := act(project, s.bot.FindProjectAgent(project, userID)); err != nil {
		loc += "?" + url.Values{"err": {err.Error()}}.Encode()
	}
	return ctx.Redirect(loc)
}

func (s *Server) postProjectAgentCancel(ctx *hime.Context) error {
	return s.agentChatAction(ctx, func(_, chatID string) (err error) {
		if msg, ok := s.bot.CancelRun(chatID, s.fixActor(ctx).String()); !ok {
			err = errors.New(msg)
		}
		s.auditAction(ctx, audit.ActionSessionCancel, err, map[string]any{"threadId": chatID})
		return err
	})
}

func (s *Server) postProjectAgentNew(ctx *hime.Context) error {
	return s.agentChatAction(ctx, func(project, chatID string) error {
		err := s.bot.ResetProjectAgent(project, s.fixActor(ctx).ID)
		s.auditAction(ctx, audit.ActionProjectAgentReset, err, map[string]any{"project": project, "threadId": chatID})
		return err
	})
}

func (s *Server) postProjectAgentQueueRemove(ctx *hime.Context) error {
	return s.agentChatAction(ctx, func(_, chatID string) error {
		taskID := strings.TrimSpace(ctx.PostFormValue("task_id"))
		err := s.bot.RemoveQueuedTask(chatID, taskID, s.fixActor(ctx).ID, true)
		s.auditAction(ctx, audit.ActionSessionDequeue, err, map[string]any{"threadId": chatID, "taskId": taskID})
		return err
	})
}
