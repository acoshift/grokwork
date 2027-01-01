package web

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
)

// The list of models that people can choose. The page tests a model before it adds it:
// only the CLI can say whether its account may use a name.

const modelTestTimeout = 90 * time.Second

func argAgent(args map[string]any) (grokrun.Agent, error) {
	raw := strings.TrimSpace(argString(args, "agent"))
	a, ok := grokrun.ParseAgent(raw)
	if !ok || raw == "" {
		return "", errors.New("agent must be grok, claude, or gemini")
	}
	return a, nil
}

// newModelNames is what agent, model, and efforts in args are called here, one name for
// each effort. Without efforts it is one name, and the program chooses the effort.
func (s *Server) newModelNames(args map[string]any) (names, efforts []string, err error) {
	agent, err := argAgent(args)
	if err != nil {
		return nil, nil, err
	}
	efforts = opsArgStringSlice(args, "efforts")
	if len(efforts) == 0 {
		efforts = []string{""}
	}
	for _, effort := range efforts {
		name, err := grokrun.CustomModelName(agent, argString(args, "model"), effort)
		if err != nil {
			return nil, nil, err
		}
		names = append(names, name)
	}
	return names, efforts, s.cfg.CheckNewModels(names)
}

// listProgramModels asks a program which models its account has. listed are the ones that
// can be chosen already: another program may have a model of the same name, so names alone
// do not tell.
func (s *Server) listProgramModels(args map[string]any) (map[string]any, error) {
	agent, err := argAgent(args)
	if err != nil {
		return nil, err
	}
	models, err := grokrun.ListModels(context.Background(), s.cfg.ProjectCLI("", s.cfg.ResolveAgentCLI(agent.String())))
	if err != nil {
		return nil, err
	}
	options := s.cfg.ModelOptions()
	var listed []string
	for _, id := range models {
		name, err := grokrun.CustomModelName(agent, id, "")
		if err == nil && slices.ContainsFunc(options, func(o grokrun.ModelOption) bool { return grokrun.SameModel(o.Value, name) }) {
			listed = append(listed, id)
		}
	}
	return map[string]any{"models": userMCPStringList(models), "listed": userMCPStringList(listed), "efforts": userMCPStringList(grokrun.Efforts(agent))}, nil
}

// testModels asks each new model for one word. It costs a little, and nothing is saved.
func (s *Server) testModels(args map[string]any) (map[string]any, error) {
	names, efforts, err := s.newModelNames(args)
	if err != nil {
		return nil, err
	}
	results := make([]map[string]any, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() {
			out := map[string]any{"name": name, "effort": efforts[i], "ok": true}
			if err := s.testModel(name); err != nil {
				out["ok"], out["error"] = false, err.Error()
			}
			results[i] = out
		})
	}
	wg.Wait()
	return map[string]any{"results": results}, nil
}

func (s *Server) testModel(name string) error {
	cli, ok := s.cfg.BackupCLI(name)
	if !ok {
		return fmt.Errorf("model %q does not identify a program", name)
	}
	ctx := context.Background()
	return s.bot.TryModels(ctx, "", cli, false, func(cli config.AgentCLI) error {
		_, _, err := grokrun.AnswerOnce(ctx, s.bot.OneOffCLI("", cli, "Model test"), "Reply with the single word ok.", modelTestTimeout, nil)
		return err
	})
}

func (s *Server) addModels(args map[string]any) (map[string]any, error) {
	names, _, err := s.newModelNames(args)
	if err != nil {
		return nil, err
	}
	if err := s.cfg.AddModels(names); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "models": names}, nil
}

// removeModels takes model, or several models at once. What is in use stays, and kept says
// why. One model that stays is an error.
func (s *Server) removeModels(args map[string]any) (map[string]any, error) {
	names := opsArgStringSlice(args, "models")
	one := len(names) == 0
	if one {
		names = []string{argString(args, "model")}
	}
	var unused, kept []string
	for _, name := range names {
		name = strings.TrimSpace(name)
		if why := s.scheduleWithModel(name); why != "" {
			kept = append(kept, why)
			continue
		}
		unused = append(unused, name)
	}
	removed, used, err := s.cfg.RemoveModels(unused)
	kept = append(kept, used...)
	if err == nil && one && len(kept) > 0 {
		err = errors.New(kept[0])
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "removed": userMCPStringList(removed), "kept": userMCPStringList(kept)}, nil
}

// scheduleWithModel says which schedule names a model. It would fail at its next run,
// when nobody looks.
func (s *Server) scheduleWithModel(name string) string {
	if s.bot == nil {
		return ""
	}
	for _, project := range s.cfg.ProjectNames() {
		for _, x := range s.bot.Schedules().List(project) {
			if x.Model == name {
				return fmt.Sprintf("%s is still used by the schedule %q in %s: choose another model there first", name, x.Name, project)
			}
		}
	}
	return ""
}

// modelOptionsJSON lists every model that can be chosen, the disabled ones too: these are
// the names that model settings and disabledModels take. priced marks the ones whose cost counts in the spend report.
func (s *Server) modelOptionsJSON() []map[string]any {
	options := s.cfg.ModelOptions()
	out := make([]map[string]any, 0, len(options))
	for _, o := range options {
		_, priced := s.cfg.ModelRateFor(o.Value)
		out = append(out, map[string]any{"priced": priced, "value": o.Value, "label": o.Label, "agent": o.Agent.Label()})
	}
	return out
}
