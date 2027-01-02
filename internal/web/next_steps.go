package web

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/agentmcp"
	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/nextstep"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// Next steps (internal/bot/next_steps.go): the agent's tools that write them down, the
// way from a step to the tool that it names, and the routes of the app.
//
// The tools are not in the user MCP, because a step belongs to a chat.

const (
	toolNextStepAdd    = "next_step_add"
	toolNextStepCancel = "next_step_cancel"
	toolNextStepsList  = "next_steps_list"
)

func isNextStepTool(name string) bool {
	return name == toolNextStepAdd || name == toolNextStepCancel || name == toolNextStepsList
}

// stepArgs are the arguments of next_step_add that belong to each action.
var stepArgs = map[string][]string{
	nextstep.StartSession:    {"prompt", "title", "mode", "model"},
	nextstep.ContinueSession: {"sessionId", "prompt", "intent"},
	nextstep.Merge:           {"pr", "sessionId", "method"},
	nextstep.Deploy:          {"services", "env", "ref", "repo"},
}

// nextStepTools lists the tools for next steps. offered is what the person may use now:
// a step can do nothing else.
func nextStepTools(cred agentauth.Cred, caps config.Capabilities, offered []agentmcp.ToolDef) []agentmcp.ToolDef {
	if caps.AsksOnly() {
		return nil
	}
	object := func(props map[string]any, required ...string) map[string]any {
		return map[string]any{"type": "object", "properties": props, "required": append([]string{}, required...)}
	}
	out := []agentmcp.ToolDef{{
		Name:        toolNextStepsList,
		Description: "List the next steps that are written down in this chat: those that wait, and those that were stopped a short time ago, with the reason.",
		InputSchema: object(map[string]any{}),
	}}
	var can []string
	for _, tool := range []string{nextstep.StartSession, nextstep.ContinueSession, nextstep.Merge, nextstep.Deploy} {
		if slices.ContainsFunc(offered, func(d agentmcp.ToolDef) bool { return d.Name == tool }) {
			can = append(can, tool)
		}
	}
	if cred.Caps.ProjectAgentReadOnly {
		return out
	}
	out = append(out, agentmcp.ToolDef{
		Name:        toolNextStepCancel,
		Description: "Cancel a next step that has not run, with every step that waits for it. To change a step, cancel it and add another.",
		InputSchema: object(map[string]any{"stepId": textArg("From next_steps_list, such as step_1a2b3c4d.")}, "stepId"),
	})
	if len(can) == 0 {
		return out
	}
	return append(out, agentmcp.ToolDef{
		Name: toolNextStepAdd,
		Description: "Write down one thing that Grok Work does by itself as soon as something else is done. Use it when the person says what comes after something that is not done yet: \"when that is merged, start the next one\". " +
			"It runs once, without asking you again, with exactly what you give here. " +
			"For a chain, add the steps in order: the answer has the id of the step, which the next one names in after. " +
			"It cannot judge: for \"if it looks good, merge it\", ask the person when it is time. If nothing has to happen first, use the tool itself. " +
			"pr_merge waits for checks anyway, so \"merge it when the checks pass\" needs no step. " +
			"Then tell the person what you wrote down.",
		InputSchema: object(map[string]any{
			"do":    map[string]any{"type": "string", "enum": can, "description": "What to do. Each needs its own arguments, listed below."},
			"after": textArg("What has to be done first, one of: a session id, a step id (step_...), a pull request as owner/repo#12, or the run ids of one deploy, separated by commas."),
			"until": map[string]any{"type": "string", "enum": []string{nextstep.UntilMerged, nextstep.UntilFinished},
				"description": "Only when after is a session, or a step that starts or continues one. merged, the default: its work is merged. finished: its run ended well, also without a merge."},
			"prompt":    textArg("For session_start and session_continue: the whole task. The session cannot see this chat, and the text cannot be changed later."),
			"title":     textArg("For session_start: a short title."),
			"mode":      map[string]any{"type": "string", "enum": []string{"fix", "investigate", "explain", "plan", "operate"}, "description": "For session_start. Default is the project's."},
			"model":     textArg("For session_start, only when the person named one."),
			"sessionId": textArg("For session_continue: the session, or the id of the step that starts it. For pr_merge in place of pr: merge what this session opens itself. Only when the person said so, since nobody has seen that code."),
			"intent":    map[string]any{"type": "string", "enum": []string{"fix"}, "description": "For session_continue: turns an investigation into a session that changes code."},
			"pr":        textArg("For pr_merge: the pull request as owner/repo#12. If it gets other commits before the step runs, the step asks the person first."),
			"method":    map[string]any{"type": "string", "enum": []string{"merge", "squash", "rebase"}, "description": "For pr_merge. Left out, the project's own."},
			"services":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "For deploy_trigger: one or more services."},
			"env":       textArg("For deploy_trigger: the environment. One with a gate cannot be used, because a person has to see the commit first."),
			"ref":       textArg("For deploy_trigger: a branch, as it is when the step runs. Left out, the main branch."),
			"repo":      textArg("For deploy_trigger: owner/repo, when the project has several repositories."),
		}, "do", "after"),
	})
}

func textArg(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

// nextStepCall runs one of the tools for next steps, as the person in the chat.
func (s *Server) nextStepCall(p userMCPPrincipal, cred agentauth.Cred, name string, args map[string]any) (out any, err error) {
	need, action := needsNothingMore, audit.ActionNextStepAdd
	switch name {
	case toolNextStepsList:
		need, action = readsOnly, audit.ActionAccessDeny
	case toolNextStepCancel:
		action = audit.ActionNextStepCancel
	}
	detail := map[string]any{"project": cred.Project, "tool": name}
	defer func() {
		if err != nil {
			s.auditUserP(p, action, err, detail)
		}
	}()
	caps := s.cfg.ResolveCapabilities(cred.Project, p.ActorID)
	if caps.AsksOnly() {
		return nil, errors.New("your role on this project is for questions, so there are no next steps here")
	}
	if err := need.errFor(cred, caps); err != nil {
		return nil, err
	}
	if other := strings.TrimSpace(argString(args, "project")); other != "" && !strings.EqualFold(other, cred.Project) {
		return nil, fmt.Errorf("this agent works on project %q only", cred.Project)
	}
	switch name {
	case toolNextStepsList:
		return map[string]any{"steps": s.bot.ListNextSteps(cred.Project, p.ActorID)}, nil
	case toolNextStepCancel:
		gone, err := s.bot.CancelNextStep(cred.Project, p.ActorID, strings.TrimSpace(argString(args, "stepId")))
		if err != nil {
			return nil, err
		}
		names := make([]string, len(gone))
		for i, x := range gone {
			names[i] = s.bot.ViewNextStep(x).What
		}
		return map[string]any{"cancelled": names}, nil
	}
	detail["do"] = argString(args, "do")
	step, err := s.parseNextStep(p, cred.Project, args)
	if err != nil {
		return nil, err
	}
	if step, err = s.bot.AddNextStep(step); err != nil {
		return nil, err
	}
	return map[string]any{"step": s.bot.ViewNextStep(step)}, nil
}

// prNameRe is owner/repo#12, or the address of a pull request on GitHub.
var prNameRe = regexp.MustCompile(`^(?:https://github\.com/)?([\w.-]+)/([\w.-]+)(?:#|/pull/)([0-9]{1,9})/?$`)

func (s *Server) stepPR(p userMCPPrincipal, project, name string) (*nextstep.PR, error) {
	m := prNameRe.FindStringSubmatch(strings.TrimSpace(name))
	if m == nil {
		return nil, errors.New("pr is not a pull request: write it as owner/repo#12")
	}
	n, _ := strconv.Atoi(m[3])
	ref, err := s.userMCPResolvePR(p, map[string]any{"project": project, "owner": m[1], "repo": m[2], "number": n})
	if err != nil {
		return nil, fmt.Errorf("%s/%s is not a repository of this project", m[1], m[2])
	}
	return &nextstep.PR{Owner: ref.Owner, Repo: ref.Repo, Number: ref.Number}, nil
}

// parseNextStep turns the arguments of next_step_add into a step. What does not belong
// to the action is refused: the agent would think that it counts.
func (s *Server) parseNextStep(p userMCPPrincipal, project string, args map[string]any) (step nextstep.Step, err error) {
	arg := func(key string) string { return strings.TrimSpace(argString(args, key)) }
	step = nextstep.Step{Project: project, OwnerID: p.ActorID, OwnerName: p.DisplayName}
	tool := arg("do")
	fits, ok := stepArgs[tool]
	if !ok {
		return step, fmt.Errorf("do must be one of %s", strings.Join(slices.Sorted(maps.Keys(stepArgs)), ", "))
	}
	for _, key := range slices.Sorted(maps.Keys(args)) {
		if slices.Contains([]string{"do", "after", "until", "project"}, key) || slices.Contains(fits, key) ||
			arg(key) == "" && len(opsArgStringSlice(args, key)) == 0 { // models send empty strings for what they leave out
			continue
		}
		return step, fmt.Errorf("%s does not take %q here: it takes %s", tool, key, strings.Join(fits, ", "))
	}

	step.Do = nextstep.Do{
		Tool: tool, Prompt: arg("prompt"), Title: arg("title"), Mode: strings.ToLower(arg("mode")), Model: arg("model"), Intent: arg("intent"),
		Method: arg("method"), Services: opsArgStringSlice(args, "services"), Env: arg("env"), Ref: arg("ref"),
	}
	if id := arg("sessionId"); strings.HasPrefix(id, nextstep.IDPrefix) {
		if err := s.stepWithSession(p, project, id); err != nil {
			return step, err
		}
		step.Do.FromStep = id
	} else {
		step.Do.Session = id
	}
	switch tool {
	case nextstep.StartSession, nextstep.ContinueSession:
		if step.Do.Prompt == "" {
			return step, errors.New("prompt is required")
		}
		if tool == nextstep.ContinueSession && step.Do.Session == "" && step.Do.FromStep == "" {
			return step, errors.New("sessionId is required")
		}
	case nextstep.Merge:
		if name := arg("pr"); name != "" {
			if step.Do.PR, err = s.stepPR(p, project, name); err != nil {
				return step, err
			}
		}
		if (step.Do.PR != nil) == (step.Do.Session != "" || step.Do.FromStep != "") {
			return step, errors.New("give either pr or sessionId")
		}
	case nextstep.Deploy:
		if err := s.stepDeploy(p, project, arg("repo"), &step.Do); err != nil {
			return step, err
		}
	}
	return step, s.stepAfter(p, project, arg("after"), strings.ToLower(arg("until")), &step)
}

// stepWithSession refuses a step that starts or continues no session.
func (s *Server) stepWithSession(p userMCPPrincipal, project, id string) error {
	for _, x := range s.bot.NextSteps().Of(project, p.ActorID) {
		if x.ID == id {
			if x.Do.Tool != nextstep.StartSession && x.Do.Tool != nextstep.ContinueSession {
				return fmt.Errorf("step %s has no session", id)
			}
			return nil
		}
	}
	return nextstep.ErrNotFound
}

func (s *Server) stepDeploy(p userMCPPrincipal, project, repo string, do *nextstep.Do) error {
	if len(do.Services) == 0 || do.Env == "" {
		return errors.New("services and env are required")
	}
	owner, name, found := strings.Cut(repo, "/")
	if !found {
		owner, name = "", repo
	}
	dir, slug, err := s.userMCPDeployRepo(p, project, owner, name)
	if err != nil {
		return err
	}
	do.Owner, do.Repo, _ = strings.Cut(slug, "/")
	if do.Ref != "" {
		return nil // its pipeline can be another one
	}
	ctx := userMCPCtx()
	s.fetchDeployRepo(ctx, project, dir)
	m, err := deploy.LoadAt(ctx, deploy.Runner(s.ghRun()), dir,
		gitworktree.PrimaryStartRef(ctx, dir, s.cfg.ProjectPrimaryBranch(project)), s.cfg.ProjectDeployManifestPath(project))
	if err != nil {
		return err
	}
	for _, service := range do.Services {
		if _, err := m.Resolve(service, do.Env); err != nil {
			return fmt.Errorf("%w (services: %s; environments: %s)", err, strings.Join(m.ServiceNames(), ", "), strings.Join(m.Environments, ", "))
		}
	}
	return nil
}

// stepAfter reads what a step waits for.
func (s *Server) stepAfter(p userMCPPrincipal, project, after, until string, step *nextstep.Step) error {
	if until != "" && until != nextstep.UntilMerged && until != nextstep.UntilFinished {
		return fmt.Errorf("until must be %s or %s", nextstep.UntilMerged, nextstep.UntilFinished)
	}
	ids := strings.FieldsFunc(after, func(r rune) bool { return r == ',' || r == ' ' })
	switch {
	case len(ids) == 0:
		return errors.New("after is required: a step waits for something. To do it now, use the tool itself")
	case prNameRe.MatchString(after):
		pr, err := s.stepPR(p, project, after)
		step.After.PR = pr
		return err
	case strings.HasPrefix(ids[0], "d_"):
		for _, id := range ids {
			if _, err := s.userMCPLoadDeployRun(p, project, id); err != nil {
				return fmt.Errorf("there is no deploy %q in this project", id)
			}
		}
		step.After.Deploys = ids
		return nil
	case strings.HasPrefix(after, nextstep.IDPrefix):
		step.After.Step = after
		i := slices.IndexFunc(s.bot.NextSteps().Of(project, p.ActorID), func(x nextstep.Step) bool { return x.ID == after })
		if i < 0 {
			return nextstep.ErrNotFound
		}
		if s.stepWithSession(p, project, after) != nil {
			return nil // a merge or a deploy is done in one way only
		}
	default:
		if err := s.projectAgentScope(p, project, toolNextStepAdd, map[string]any{"sessionId": after}); err != nil {
			return errors.New("after: there is no such session in this project")
		}
		step.After.Session = after
	}
	step.After.Until = until
	own := step.Do.Tool == nextstep.Merge && (step.After.Session != "" && step.After.Session == step.Do.Session || step.After.Step != "" && step.After.Step == step.Do.FromStep)
	switch {
	case own && until == nextstep.UntilMerged:
		return errors.New("this would wait for the merge that it has to do: use until finished")
	case own:
		step.After.Until = nextstep.UntilFinished
	case until == "":
		step.After.Until = nextstep.UntilMerged
	}
	return nil
}

// stepCred is what a turn of the owner's chat would have.
func stepCred(chatID string, step nextstep.Step) agentauth.Cred {
	return agentauth.Cred{ThreadID: chatID, Project: step.Project, ActorID: step.OwnerID, Caps: agentauth.Caps{ProjectAgent: true}}
}

// CheckNextStep is why the owner of a step may not do it now. It is asked when the step
// is written and again before it runs, and the tool that runs it checks again itself.
func (s *Server) CheckNextStep(step nextstep.Step) error {
	cred := stepCred("", step)
	p, err := s.projectAgentPrincipal(cred)
	if err != nil {
		if errors.Is(err, errUserMCPForbidden) {
			return errors.New("you have no access to this project")
		}
		return err
	}
	if _, ok := stepArgs[step.Do.Tool]; !ok {
		return fmt.Errorf("a step cannot do %q", step.Do.Tool)
	}
	if err := projectAgentTools[step.Do.Tool].errFor(cred, s.cfg.ResolveCapabilities(step.Project, p.ActorID)); err != nil {
		return err
	}
	if !usermcp.ToolAllowed(step.Do.Tool, s.userMCPGates(p)) {
		return fmt.Errorf("%s is turned off on this server, or not part of your role", step.Do.Tool)
	}
	switch {
	case step.Do.Session != "":
		if err := s.projectAgentScope(p, step.Project, step.Do.Tool, map[string]any{"sessionId": step.Do.Session}); err != nil {
			return errors.New("there is no such session in this project")
		}
	case step.Do.Tool == nextstep.Deploy:
		policy, ok := s.cfg.ProjectDeployEnv(step.Project, step.Do.Env)
		switch {
		case !s.cfg.ProjectDeployEnabled(step.Project):
			return deploy.ErrNotEnabled
		case !ok:
			return fmt.Errorf("there is no environment %q here", step.Do.Env)
		case strings.TrimSpace(policy.RequireCapability) != "":
			return fmt.Errorf("%s has a gate: a person has to see the commit first, so a step cannot deploy to it", step.Do.Env)
		case !s.userMCPCanDeploy(p, step.Project, step.Do.Env):
			return deploy.ErrForbidden
		}
	}
	return nil
}

// RunNextStep calls the tool of a step as its owner.
func (s *Server) RunNextStep(ctx context.Context, chatID string, step nextstep.Step, args map[string]any) (map[string]any, error) {
	out, err := s.projectAgentCall(ctx, stepCred(chatID, step), bot.ViaNextStep, step.Do.Tool, args)
	if errors.Is(err, errRateLimited) {
		err = fmt.Errorf("%w: %w", err, bot.ErrNextStepLater)
	}
	res, _ := out.(map[string]any)
	return res, err
}

// DeployRun reads one deploy for the steps that wait for it.
func (s *Server) DeployRun(id string) (deploy.Run, bool, error) {
	if s.deploys == nil {
		return deploy.Run{}, false, errors.New("deploy engine unavailable")
	}
	return s.deploys.Store().Get(id)
}

// userAPINextStepStart runs a step of the caller's own chat now. commit is for a step
// that was held: the one that the page showed.
func (s *Server) userAPINextStepStart(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project := strings.TrimSpace(r.PathValue("project"))
	if !s.userAPIProjectAgentGate(w, p, project) {
		return
	}
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	id := r.PathValue("step")
	err := s.bot.StartNextStep(project, p.ActorID, id, strings.TrimSpace(argString(args, "commit")))
	if err != nil {
		s.auditUserP(p, audit.ActionNextStepRun, err, map[string]any{"project": project, "stepId": id})
	}
	s.writeUserAPIResult(w, err, nil)
}

// userAPINextStepCancel takes out a step, and the steps that wait for it.
func (s *Server) userAPINextStepCancel(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project := strings.TrimSpace(r.PathValue("project"))
	if !s.userAPIProjectAgentGate(w, p, project) {
		return
	}
	gone, err := s.bot.CancelNextStep(project, p.ActorID, r.PathValue("step"))
	s.writeUserAPIResult(w, err, map[string]any{"ok": true, "cancelled": len(gone)})
}

// userAPINextStepsClear takes the stopped steps off the caller's list. They ended
// already, so this writes no audit row.
func (s *Server) userAPINextStepsClear(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project := strings.TrimSpace(r.PathValue("project"))
	if !s.userAPIProjectAgentGate(w, p, project) {
		return
	}
	s.writeUserAPIResult(w, s.bot.NextSteps().Clear(project, p.ActorID), nil)
}
