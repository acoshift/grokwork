package web

import (
	"github.com/acoshift/grokwork/internal/bot"
	"net/http"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// userAPILiveRun is the streaming half of one unit. The status payload that
// Live Activity and the user MCP read stays free of prompts and reply text.
func (s *Server) userAPILiveRun(threadID string) map[string]any {
	out := map[string]any{"sessionId": threadID, "running": false, "queueLen": 0}
	if s.bot == nil {
		return out
	}
	rt := s.bot.SessionRuntime(threadID)
	out["running"], out["queueLen"] = rt.Running, rt.QueueLen
	for _, run := range s.bot.StatusSnapshot().ActiveRuns {
		if run.ThreadID != threadID {
			continue
		}
		out["elapsed"] = run.Elapsed
		out["activity"] = run.Activity
		out["phases"] = run.Phases
		out["prompt"] = bot.TypedPrompt(run.Prompt)
		out["liveText"] = run.LiveText
		break
	}
	return out
}

func (s *Server) userAPISessionLive(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	id := r.PathValue("sessionId")
	if _, _, err := s.userMCPLoadVisibleSession(p, id); err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	writeUserAPIJSON(w, http.StatusOK, s.userAPILiveRun(id))
}

// userAPIPRAskGet is the caller's own in-page question on a PR. Like the web
// panel it makes no gh call, so a phone may poll it.
func (s *Server) userAPIPRAskGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIPRArgs(r, false, w)
	if !ok {
		return
	}
	ref, err := s.userMCPResolvePR(p, args)
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	id := ""
	if s.bot != nil {
		id = s.bot.FindPRAsk(ref.Project, sessionstore.FormatAskPRKey(ref.Owner, ref.Repo, ref.Number), p.ActorID)
	}
	if id == "" {
		writeUserAPIJSON(w, http.StatusOK, map[string]any{"turns": []any{}, "running": false, "queueLen": 0})
		return
	}
	out := s.userAPILiveRun(id)
	out["turns"] = s.userMCPRecentTurns(id)
	out["runFiles"] = s.userMCPRunFiles(id)
	writeUserAPIJSON(w, http.StatusOK, out)
}

// userAPIModels is the web model picker: the enabled models, and what Default
// means for a task, a review, and a PR question. It is empty for someone who
// may not choose a model.
func (s *Server) userAPIModels(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project := r.PathValue("project")
	if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	writeUserAPIJSON(w, http.StatusOK, s.userModelsJSON(p, project))
}

// userModelsJSON is the picker for a project the caller was already found to see.
func (s *Server) userModelsJSON(p userMCPPrincipal, project string) map[string]any {
	var m modelPicker
	if config.RoleAtLeast(p.Role, config.WebRoleMember) && s.cfg.FeatureStartSessions() {
		m = s.modelPickerFor(project, p.ActorID)
	}
	groups := make([]map[string]any, 0, len(m.Groups))
	for _, g := range m.Groups {
		models := make([]map[string]any, 0, len(g.Choices))
		for _, c := range g.Choices {
			models = append(models, map[string]any{"value": c.Value, "label": c.Label, "limits": c.Limits})
		}
		groups = append(groups, map[string]any{"agent": g.Agent, "label": g.Label, "models": models})
	}
	return map[string]any{
		"project": project,
		"groups":  groups,
		"defaults": map[string]any{
			"task":   map[string]any{"label": m.Task.Label, "limits": m.Task.Limits},
			"review": map[string]any{"label": m.Review.Label, "limits": m.Review.Limits},
			"ask":    map[string]any{"label": m.Ask.Label, "limits": m.Ask.Limits},
		},
	}
}

// userAPICodeTokens adds the web code browser's coloring to a file read, one
// row per line of [class, text] pairs. Agents reading the same file over the
// user MCP do not get it.
func userAPICodeTokens(out map[string]any) {
	content, _ := out["content"].(string)
	path, _ := out["path"].(string)
	if content == "" {
		return
	}
	if _, ok := langFor(path); !ok {
		return
	}
	lines := highlightSource(path, content)
	rows := make([][][2]string, len(lines))
	for i, line := range lines {
		rows[i] = make([][2]string, len(line.Tokens))
		for j, tok := range line.Tokens {
			rows[i][j] = [2]string{tok.Class, tok.Text}
		}
	}
	out["tokens"] = rows
}

func (s *Server) userAPICodeRead(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args := userAPIQueryArgs(r)
	args["project"] = r.PathValue("project")
	if !usermcp.ToolAllowed(usermcp.ToolCodeRead, s.userMCPGates(p)) {
		s.userAPICall(w, r, p, usermcp.ToolCodeRead, args) // writes the refusal
		return
	}
	out, err := s.userMCPCodeRead(p, args)
	if err == nil {
		userAPICodeTokens(out)
	}
	s.writeUserAPIResult(w, err, out)
}

// userAPIAccountSettings never returns the Cursor key, only whether one is set.
func (s *Server) userAPIAccountSettings(w http.ResponseWriter, _ *http.Request, p userMCPPrincipal) {
	writeUserAPIJSON(w, http.StatusOK, s.userAPIAccountSettingsJSON(p))
}

func (s *Server) userAPIAccountSettingsJSON(p userMCPPrincipal) map[string]any {
	out := map[string]any{"available": false, "cursorKeySet": false, "wakeOn": false, "actorId": p.ActorID}
	if s.bot.Messages() != nil {
		out["messages"] = map[string]any{"discord": s.bot.Messages().WantsDiscord(p.ActorID), "canDiscord": s.bot.CanMessageOnDiscord(p.ActorID)}
	}
	if s.bot == nil || s.bot.CursorKeys() == nil {
		return out
	}
	out["available"] = true
	out["wakeOn"] = s.cfg.GrokBuildHookEnabled()
	if at, ok := s.bot.CursorKeys().SavedAt(p.ActorID); ok {
		out["cursorKeySet"] = true
		out["cursorKeySavedAt"] = at.UTC().Format(time.RFC3339)
	}
	return out
}

func (s *Server) userAPICursorKeySet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	if s.bot == nil {
		writeUserAPIError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	replaced, err := s.bot.CursorKeys().Set(p.ActorID, argString(args, "key"))
	s.auditUserP(p, audit.ActionCursorKeySet, err, map[string]any{"replaced": replaced})
	if err != nil {
		writeUserAPIError(w, http.StatusBadRequest, "invalid_request", audit.ScrubPaths(err.Error()))
		return
	}
	writeUserAPIJSON(w, http.StatusOK, s.userAPIAccountSettingsJSON(p))
}

func (s *Server) userAPICursorKeyClear(w http.ResponseWriter, _ *http.Request, p userMCPPrincipal) {
	if s.bot == nil {
		writeUserAPIError(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	had, err := s.bot.CursorKeys().Clear(p.ActorID)
	s.auditUserP(p, audit.ActionCursorKeyClear, err, map[string]any{"had": had})
	if err != nil {
		writeUserAPIError(w, http.StatusBadRequest, "invalid_request", audit.ScrubPaths(err.Error()))
		return
	}
	writeUserAPIJSON(w, http.StatusOK, s.userAPIAccountSettingsJSON(p))
}
