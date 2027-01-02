package web

import (
	"cmp"
	"errors"
	"net/http"
	"strings"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const (
	// agentTurnsShown bounds the transcript, because a chat has no end.
	agentTurnsShown = 30
	agentTasksShown = 8
	// agentPreviewMax bounds the last message in the list of chats, in characters.
	agentPreviewMax = 400
)

// Project-agent chat on the user API. Gates: feature
// projectAgent, member role, and project access. The chat is looked up by
// the signed-in actor; the request never names a session id.

// userAPIAgentFeatureGate is the part of the gate that no project decides.
func (s *Server) userAPIAgentFeatureGate(w http.ResponseWriter, p userMCPPrincipal, project string) bool {
	if s.cfg == nil || !s.cfg.FeatureProjectAgent() {
		s.auditUserMCP(p.ActorID, string(p.Role), audit.ActionAccessDeny, errUserMCPNotFound, map[string]any{
			"reason": "feature_off", "project": project, "source": p.auditSource(),
		}, p.TokenID)
		writeUserAPIError(w, http.StatusNotFound, "not_found", "not found")
		return false
	}
	if !config.RoleAtLeast(p.Role, config.WebRoleMember) {
		s.auditUserMCP(p.ActorID, string(p.Role), audit.ActionAccessDeny, errUserMCPForbidden, map[string]any{
			"reason": "forbidden", "project": project, "source": p.auditSource(),
		}, p.TokenID)
		writeUserAPIError(w, http.StatusForbidden, "forbidden", "forbidden")
		return false
	}
	return true
}

func (s *Server) userAPIProjectAgentGate(w http.ResponseWriter, p userMCPPrincipal, project string) bool {
	if !s.userAPIAgentFeatureGate(w, p, project) {
		return false
	}
	if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
		s.writeUserAPIResult(w, err, nil)
		return false
	}
	return true
}

// userAPIAgentChats lists the caller's own chats with the last thing said in each,
// for the phone's first page. A project without a chat yet is left out.
func (s *Server) userAPIAgentChats(w http.ResponseWriter, _ *http.Request, p userMCPPrincipal) {
	if !s.userAPIAgentFeatureGate(w, p, "") {
		return
	}
	rows, off := []map[string]any{}, []string{}
	chats := s.bot.ProjectAgentChats(p.ActorID)
	for _, project := range s.cfg.ProjectsVisibleTo(p.ActorID, p.Role) {
		if s.projectAgentOff(project, p.ActorID) != nil {
			off = append(off, project)
		}
		chatID := chats[strings.ToLower(project)]
		if chatID == "" {
			continue
		}
		row := map[string]any{"project": project, "unread": false}
		if s.history != nil {
			if th, err := s.history.Get(chatID); err == nil && len(th.Turns) > 0 {
				t := th.Turns[len(th.Turns)-1]
				text := []rune(strings.TrimSpace(cmp.Or(t.Response, t.Error)))
				row["at"], row["status"] = t.At, t.Status
				row["unread"] = s.bot.ChatUnread(chatID, th.Turns)
				row["text"] = string(text[:min(len(text), agentPreviewMax)])
			}
		}
		rows = append(rows, row)
	}
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"chats": rows, "off": off})
}

// projectAgentOff is why the actor cannot send to the project's agent now, or nil.
func (s *Server) projectAgentOff(project, actorID string) error {
	if !s.cfg.AgentMCPEnabled() {
		return bot.ErrProjectAgentNoTools
	}
	return s.bot.ProjectAgentAllowed(project, actorID)
}

func (s *Server) userAPIProjectAgentGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project := strings.TrimSpace(r.PathValue("project"))
	if !s.userAPIProjectAgentGate(w, p, project) {
		return
	}
	writeUserAPIJSON(w, http.StatusOK, s.userAPIProjectAgentJSON(project, p, r.URL.Query().Get("all") == "1"))
}

func (s *Server) userAPIProjectAgentJSON(project string, p userMCPPrincipal, all bool) map[string]any {
	out := map[string]any{
		"project": project,
		"started": false,
		"turns":   []map[string]any{},
		"tasks":   []map[string]any{},
		"queue":   []map[string]any{},
		"steps":   []bot.NextStepView{},
		"busy":    false,
		// Served under this chat's own address, since the page does not know its id.
		"runFiles": []map[string]any{},
	}
	if s.bot == nil {
		return out
	}
	if err := s.projectAgentOff(project, p.ActorID); err != nil {
		out["off"] = err.Error()
	}
	chatID := s.bot.FindProjectAgent(project, p.ActorID)
	if chatID == "" {
		return out
	}
	out["started"] = true
	for _, run := range s.bot.StatusSnapshot().ActiveRuns {
		if run.ThreadID != chatID {
			continue
		}
		out["busy"] = true
		out["elapsed"] = run.Elapsed
		if run.Activity != "" {
			out["activity"] = run.Activity
		}
		if run.Prompt != "" {
			out["prompt"] = bot.TypedPrompt(run.Prompt)
		}
		if run.LiveText != "" {
			out["liveText"] = run.LiveText
		}
		out["runFiles"] = s.userMCPRunFiles(chatID)
		break
	}
	queue := s.bot.QueueItems(chatID)
	qrows := make([]map[string]any, 0, len(queue))
	for _, item := range queue {
		qrows = append(qrows, map[string]any{
			"taskId": item.TaskID, "intent": item.Intent, "position": item.Position, "prompt": item.Prompt, "editable": item.Editable, "files": append([]string{}, item.Files...),
		})
	}
	out["queue"] = qrows
	if s.history != nil {
		if th, err := s.history.Get(chatID); err == nil {
			turns, older := th.Turns, 0
			if n := len(turns) - agentTurnsShown; n > 0 && !all {
				out["older"] = n
				turns, older = turns[n:], n
			}
			rows := make([]map[string]any, 0, len(turns))
			for i, t := range turns {
				rows = append(rows, map[string]any{
					"n": older + i + 1, "at": t.At, "user": t.User, "prompt": bot.TypedPrompt(t.Prompt),
					"response": t.Response, "status": t.Status, "error": t.Error,
					"elapsed": t.Elapsed, "runKind": t.RunKind, "next": t.Next,
					"files": userMCPAttachmentJSON(t.Attachments),
				})
			}
			out["turns"] = rows
		}
	}
	tasks := s.bot.ProjectAgentTasks(chatID)
	facts := s.prFactsFor(p, project)
	trows := make([]map[string]any, 0, min(len(tasks), agentTasksShown))
	for _, listed := range tasks[:min(len(tasks), agentTasksShown)] {
		row := userAPIProjectAgentTaskJSON(listed)
		row["prs"] = facts.ofSession(listed.ThreadID)
		trows = append(trows, row)
	}
	out["tasks"] = trows
	out["steps"] = s.bot.ListNextSteps(project, p.ActorID)
	return out
}

func userAPIProjectAgentTaskJSON(listed sessionstore.Listed) map[string]any {
	return map[string]any{
		"sessionId": listed.ThreadID,
		"project":   listed.Project,
		"goal":      listed.Goal,
		"label":     listed.EffectiveLabel(),
		"caseKey":   listed.CaseKey,
		"caseTitle": listed.CustomerTitle,
		"ownerName": listed.OwnerName,
	}
}

func (s *Server) userAPIProjectAgentPost(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project := strings.TrimSpace(r.PathValue("project"))
	if !s.userAPIProjectAgentGate(w, p, project) {
		return
	}
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	prompt := strings.TrimSpace(argString(args, "prompt"))
	var res bot.FixStartResult
	var paths []string
	err := s.checkStartRateActor(p.ActorID)
	if err == nil && s.bot == nil {
		err = errors.New("bot is nil")
	}
	logged := err
	if err == nil {
		var cleanup func()
		if paths, cleanup, err = s.userMCPStageAttachments(args); err != nil {
			logged = errFilesRefused
		} else {
			res, err = s.bot.StartProjectAgent(bot.ProjectAgentOpts{
				Project: project, Actor: s.userMCPBrowseActor(p), Prompt: prompt, AttachmentPaths: paths,
			})
			if logged = err; err != nil {
				cleanup()
			}
		}
	}
	s.auditUserMCP(p.ActorID, string(p.Role), audit.ActionProjectAgentMessage, logged, map[string]any{
		"project": project, "threadId": res.ThreadID, "status": string(res.Status),
		"queuePos": res.QueuePos, "attachments": len(paths), "source": p.auditSource(),
	}, p.TokenID)
	if err != nil {
		s.writeUserAPIProjectAgentErr(w, err)
		return
	}
	writeUserAPIJSON(w, http.StatusOK, map[string]any{
		"ok": true, "status": string(res.Status), "queuePos": res.QueuePos,
	})
}

func (s *Server) userAPIProjectAgentCancel(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project := strings.TrimSpace(r.PathValue("project"))
	if !s.userAPIProjectAgentGate(w, p, project) {
		return
	}
	chatID := ""
	if s.bot != nil {
		chatID = s.bot.FindProjectAgent(project, p.ActorID)
	}
	var err error
	if chatID == "" {
		err = errUserMCPNotFound
	} else if msg, ok := s.bot.CancelRun(chatID, p.ActorID); !ok {
		err = errors.New(msg)
	}
	s.auditUserMCP(p.ActorID, string(p.Role), audit.ActionSessionCancel, err, map[string]any{
		"threadId": chatID, "source": p.auditSource(),
	}, p.TokenID)
	if err != nil {
		s.writeUserAPIProjectAgentErr(w, err)
		return
	}
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) userAPIProjectAgentNew(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project := strings.TrimSpace(r.PathValue("project"))
	if !s.userAPIProjectAgentGate(w, p, project) {
		return
	}
	if _, err := s.userProjectAgentReset(p, project); err != nil {
		s.writeUserAPIProjectAgentErr(w, err)
		return
	}
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// userAPIProjectAgentRead takes the number of the newest turn that the caller has seen.
// It writes no audit row: it says what somebody read, and comes with every answer.
func (s *Server) userAPIProjectAgentRead(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project := strings.TrimSpace(r.PathValue("project"))
	if !s.userAPIProjectAgentGate(w, p, project) {
		return
	}
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	turn, ok := opsArgInt(args, "turn")
	if !ok || turn < 1 {
		writeUserAPIError(w, http.StatusBadRequest, "invalid_request", "turn must be the number of a turn")
		return
	}
	found, err := s.bot.MarkProjectAgentRead(project, p.ActorID, turn)
	if !found {
		err = errUserMCPNotFound
	}
	s.writeUserAPIResult(w, err, map[string]any{"ok": true})
}

// userProjectAgentReset starts a new conversation in p's own chat and returns the
// chat's id, which is empty when p has none yet. It is refused while a turn
// runs, so an agent cannot reset the chat it is answering in.
func (s *Server) userProjectAgentReset(p userMCPPrincipal, project string) (string, error) {
	chatID := ""
	var err error
	if s.bot == nil {
		err = errors.New("bot is nil")
	} else {
		chatID = s.bot.FindProjectAgent(project, p.ActorID)
		err = s.bot.ResetProjectAgent(project, p.ActorID)
	}
	s.auditUserP(p, audit.ActionProjectAgentReset, err, map[string]any{
		"project": project, "threadId": chatID,
	})
	return chatID, err
}

func (s *Server) userAPIProjectAgentQueueRemove(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project := strings.TrimSpace(r.PathValue("project"))
	if !s.userAPIProjectAgentGate(w, p, project) {
		return
	}
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	taskID := strings.TrimSpace(argString(args, "taskId"))
	if taskID == "" {
		taskID = strings.TrimSpace(argString(args, "task_id"))
	}
	chatID := ""
	var err error
	if s.bot == nil {
		err = errors.New("bot is nil")
	} else {
		chatID = s.bot.FindProjectAgent(project, p.ActorID)
		if chatID == "" {
			err = errUserMCPNotFound
		} else {
			err = s.bot.RemoveQueuedTask(chatID, taskID, p.ActorID, true)
		}
	}
	s.auditUserMCP(p.ActorID, string(p.Role), audit.ActionSessionDequeue, err, map[string]any{
		"threadId": chatID, "taskId": taskID, "source": p.auditSource(),
	}, p.TokenID)
	if err != nil {
		s.writeUserAPIProjectAgentErr(w, err)
		return
	}
	writeUserAPIJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// userAPIProjectAgentQueueEdit changes a message that waits in the caller's own chat.
func (s *Server) userAPIProjectAgentQueueEdit(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project := strings.TrimSpace(r.PathValue("project"))
	if !s.userAPIProjectAgentGate(w, p, project) {
		return
	}
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	chatID := s.bot.FindProjectAgent(project, p.ActorID)
	if chatID == "" {
		s.writeUserAPIResult(w, errUserMCPNotFound, nil)
		return
	}
	s.editQueued(w, p, chatID, project, args)
}

// userAPISessionQueueEdit changes a message that waits in a session. Only its author
// can, so it asks for no more than sending one does.
func (s *Server) userAPISessionQueueEdit(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	id := r.PathValue("sessionId")
	_, project, err := s.userMCPLoadVisibleSession(p, id)
	if err == nil && !config.RoleAtLeast(p.Role, config.WebRoleMember) {
		err = errUserMCPForbidden
	}
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	s.editQueued(w, p, id, project, args)
}

func (s *Server) editQueued(w http.ResponseWriter, p userMCPPrincipal, threadID, project string, args map[string]any) {
	taskID := argString(args, "taskId")
	err := s.bot.EditQueuedTask(threadID, taskID, p.ActorID, argString(args, "prompt"))
	s.auditUserP(p, audit.ActionSessionQueueEdit, err, map[string]any{"threadId": threadID, "project": project, "taskId": taskID})
	s.writeUserAPIResult(w, err, map[string]any{"ok": true})
}

func (s *Server) writeUserAPIProjectAgentErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, bot.ErrProjectAgentOff):
		writeUserAPIError(w, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, errRateLimited):
		writeUserAPIError(w, http.StatusTooManyRequests, "rate_limited", "rate limit exceeded")
	default:
		s.writeUserAPIResult(w, err, nil)
	}
}
