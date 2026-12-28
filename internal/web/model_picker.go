package web

import (
	"cmp"
	"slices"
	"strings"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
)

// modelDefault is what "Default" means for one kind of run: the model it
// resolves to, and the caveat of the CLI that model runs on.
type modelDefault struct {
	Label  string
	Limits string
}

// modelPicker is the choice of model a person has for a new session. The
// options carry no selection: a page can only start a *new* session with one,
// never re-point an existing one.
type modelPicker struct {
	Groups []config.ModelGroup
	// Task, Review, and Ask are named apart because each can resolve to another
	// model, and a Default that names the wrong one is worse than no name.
	Task, Review, Ask modelDefault
}

// modelPickerFor is empty for someone who may not choose. Builder-class project
// caps are the same bar as Fix & ship: naming a model names the spend.
func (s *Server) modelPickerFor(project, actorID string) modelPicker {
	if !s.cfg.ResolveCapabilities(project, actorID).CanShip() {
		return modelPicker{}
	}
	fallback := s.cfg.DefaultAgent()
	def := func(model string) modelDefault {
		model = strings.TrimSpace(model)
		return modelDefault{
			Label:  cmp.Or(model, "not set"),
			Limits: grokrun.LimitationsForModel(model, fallback),
		}
	}
	task := strings.TrimSpace(s.cfg.TaskModel())
	auto := s.cfg.AutoTaskModel()
	if !s.cfg.ModelAllowed(task) {
		// Same rule as EffectiveReviewModel: a Default label that names a model
		// the run will not use is worse than no label.
		task = ""
	}
	// A backup model takes over while the configured one is not available.
	review, ask := s.cfg.EffectiveReviewModel(), s.cfg.EffectiveAskModel()
	if s.bot != nil {
		review, ask = s.bot.DefaultReviewModel(project), s.bot.DefaultAskModel(project)
	}
	p := modelPicker{
		Groups: s.cfg.PickerModelGroups(""),
		Task:   def(task),
		Review: def(review),
		Ask:    def(ask),
	}
	if auto {
		p.Task = modelDefault{Label: "Auto"}
		if s.autoMayUseGrok() {
			p.Task.Limits = grokrun.AgentGrok.Limitations()
		}
	}
	if s.cfg.AgentMCPEnabled() && s.cfg.ProjectAgentMCPAlways(project) {
		p.dropGrokLimits()
	}
	return p
}

// autoMayUseGrok reports whether Auto can choose a Grok model.
func (s *Server) autoMayUseGrok() bool {
	for _, clis := range s.cfg.AutoCandidates() {
		if slices.ContainsFunc(clis, func(c config.AgentCLI) bool { return c.Agent == grokrun.AgentGrok }) {
			return true
		}
	}
	return false
}

// dropGrokLimits removes Grok's "investigate cannot attach MCP" caveat, for a
// project that always attaches the grokwork MCP server.
func (p *modelPicker) dropGrokLimits() {
	grok := grokrun.AgentGrok.Limitations()
	if grok == "" {
		return
	}
	drop := func(limits *string) {
		if *limits == grok {
			*limits = ""
		}
	}
	drop(&p.Task.Limits)
	drop(&p.Review.Limits)
	drop(&p.Ask.Limits)
	for i := range p.Groups {
		for j := range p.Groups[i].Choices {
			drop(&p.Groups[i].Choices[j].Limits)
		}
	}
}
