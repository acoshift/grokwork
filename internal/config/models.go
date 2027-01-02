package config

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/acoshift/grokwork/internal/grokrun"
)

// modelsMax keeps the model menus usable.
const modelsMax = 200

// The models that people can choose are one list, and admins decide all of it. Until
// they change it, it is grokrun.DefaultModels, so an update can still bring new ones.
// From then on it is what is stored in Models, and an update adds and removes nothing.

// modelNamesLocked is the list. Do not change the result.
func (c *Config) modelNamesLocked() []string {
	if c.Models != nil {
		return c.Models
	}
	return defaultModelNames()
}

func defaultModelNames() []string {
	var out []string
	for _, opt := range grokrun.DefaultModels() {
		out = append(out, opt.Value)
	}
	return out
}

// ModelNames is a copy of the list, the disabled ones too.
func (c *Config) ModelNames() []string {
	if c == nil {
		return defaultModelNames()
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Clone(c.modelNamesLocked())
}

// ModelOptions is the list with the CLI of each model. Names of one CLI are not all
// together.
func (c *Config) ModelOptions() []grokrun.ModelOption {
	if c == nil {
		return grokrun.DefaultModels()
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.modelOptionsLocked()
}

func (c *Config) modelOptionsLocked() []grokrun.ModelOption {
	var out []grokrun.ModelOption
	for _, name := range c.modelNamesLocked() {
		if a, ok := grokrun.AgentForModel(name); ok {
			out = append(out, grokrun.ModelOption{Value: name, Label: name, Agent: a})
		}
	}
	return out
}

// KnownModel reports whether name is in the list.
func (c *Config) KnownModel(name string) bool {
	return slices.Contains(c.ModelNames(), strings.TrimSpace(name))
}

func (c *Config) knownModelLocked(name string) bool {
	return slices.Contains(c.modelNamesLocked(), strings.TrimSpace(name))
}

// CheckNewModels reports why names, from grokrun.CustomModelName, cannot be added.
func (c *Config) CheckNewModels(names []string) error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.checkNewModelsLocked(names)
}

func (c *Config) checkNewModelsLocked(names []string) error {
	if len(names) == 0 {
		return errors.New("enter a model")
	}
	list := c.modelNamesLocked()
	for i, name := range names {
		if _, ok := grokrun.AgentForModel(name); !ok {
			return fmt.Errorf("model %q does not identify a program", name)
		}
		for _, have := range list {
			if !grokrun.SameModel(have, name) {
				continue
			}
			if !c.modelAllowedLocked(have) {
				return fmt.Errorf("%s is already in the list, but turned off: turn it on there", have)
			}
			return fmt.Errorf("%s is already in the list", have)
		}
		if slices.Contains(names[:i], name) {
			return fmt.Errorf("%s is there twice", name)
		}
	}
	if len(list)+len(names) > modelsMax {
		return fmt.Errorf("there can be at most %d models: remove some first", modelsMax)
	}
	return nil
}

// AddModels lets people choose more models. They work at once, without a restart. New
// ones come first, or next to the other efforts of the same model.
func (c *Config) AddModels(names []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkNewModelsLocked(names); err != nil {
		return err
	}
	list := slices.Clone(c.modelNamesLocked())
	for _, name := range names { // one before the other, so the highest effort is on top
		base := grokrun.RateModel(name)
		i := slices.IndexFunc(list, func(m string) bool { return grokrun.RateModel(m) == base })
		list = slices.Insert(list, max(i, 0), name)
	}
	c.Models = list
	return c.saveLocked()
}

// RemoveModels takes models out of the list. Sessions that run on one keep it. One that
// a setting names stays, because that setting would then quietly mean another model; kept
// says which and why.
func (c *Config) RemoveModels(names []string) (removed, kept []string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, name := range names {
		name = strings.TrimSpace(name)
		switch uses := c.modelUsesLocked(name); {
		case !c.knownModelLocked(name):
			return nil, nil, fmt.Errorf("model %q is not in the list", name)
		case len(uses) > 0:
			kept = append(kept, fmt.Sprintf("%s is still used by %s: choose another model there first", name, strings.Join(uses, ", ")))
		default:
			removed = append(removed, name)
		}
	}
	if len(removed) == 0 {
		return nil, kept, nil
	}
	gone := func(m string) bool { return slices.Contains(removed, m) }
	c.Models = slices.DeleteFunc(slices.Clone(c.modelNamesLocked()), gone)
	c.DisabledModels = slices.DeleteFunc(slices.Clone(c.DisabledModels), gone)
	return removed, kept, c.saveLocked()
}

// modelUsesLocked names the settings that hold name, as the page calls them. The ones
// for Auto count while it is off too, because they come back with it.
func (c *Config) modelUsesLocked(name string) []string {
	var uses []string
	for _, s := range c.modelSettingsLocked() {
		if slices.ContainsFunc(s.models, func(m string) bool { return strings.TrimSpace(m) == name }) {
			uses = append(uses, s.label)
		}
	}
	return uses
}

type modelSetting struct {
	label  string
	models []string
}

// modelSettingsLocked lists the settings that name models.
func (c *Config) modelSettingsLocked() []modelSetting {
	auto := c.AutoModel
	if auto == nil {
		auto = &AutoModel{}
	}
	return []modelSetting{
		{"Tasks", []string{c.Model}},
		{"Auto: standard tasks", auto.Standard},
		{"Auto: light tasks", auto.Light},
		{"Auto: hard tasks", auto.Hard},
		{"Auto: model that judges the task", []string{auto.ClassifierModel}},
		{"Quick reviews", append([]string{c.QuickReviewModel}, c.QuickReviewBackupModels...)},
		{"Deep reviews", append([]string{c.ReviewModel}, c.ReviewBackupModels...)},
		{"Questions on a pull request", append([]string{c.AskModel}, c.AskBackupModels...)},
		{"Project agent", []string{c.ProjectAgentModel}},
		{"Session titles", append([]string{c.SummarizeModel}, c.SummarizeBackupModels...)},
	}
}

// normalizeModels cleans a stored list. Nil stays nil: nobody has changed the list.
func normalizeModels(in []string) []string {
	if in == nil {
		return nil
	}
	out := []string{}
	for _, name := range in {
		name = strings.TrimSpace(name)
		if name == "" || slices.Contains(out, name) {
			continue
		}
		if _, ok := grokrun.AgentForModel(name); !ok {
			fmt.Fprintf(os.Stderr, "[warn] models: %q does not say which program runs it and was IGNORED\n", name)
			continue
		}
		out = append(out, name)
	}
	return out
}
