package config

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/acoshift/grokwork/internal/grokrun"
)

// customModelsMax keeps the model menus usable.
const customModelsMax = 100

// ModelOptions is every model that can be chosen, the disabled ones too: the curated
// ones, and after them those that admins added. Names of one CLI are not all together.
func (c *Config) ModelOptions() []grokrun.ModelOption {
	if c == nil {
		return grokrun.ModelOptions()
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.modelOptionsLocked()
}

func (c *Config) modelOptionsLocked() []grokrun.ModelOption {
	out := grokrun.ModelOptions()
	for _, name := range c.CustomModels {
		if a, ok := grokrun.AgentForModel(name); ok {
			out = append(out, grokrun.ModelOption{Value: name, Label: name, Agent: a})
		}
	}
	return out
}

// CustomModelNames is a copy of the models that admins added.
func (c *Config) CustomModelNames() []string {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Clone(c.CustomModels)
}

// KnownModel reports whether name can be chosen: it is curated or was added.
func (c *Config) KnownModel(name string) bool {
	if c == nil {
		return grokrun.IsKnownModel(name)
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.knownModelLocked(name)
}

func (c *Config) knownModelLocked(name string) bool {
	return grokrun.IsKnownModel(name) || slices.Contains(c.CustomModels, strings.TrimSpace(name))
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
	for i, name := range names {
		if _, ok := grokrun.AgentForModel(name); !ok {
			return fmt.Errorf("model %q does not identify a program", name)
		}
		for _, opt := range c.modelOptionsLocked() {
			if !grokrun.SameModel(opt.Value, name) {
				continue
			}
			if !c.modelAllowedLocked(opt.Value) {
				return fmt.Errorf("%s is already in the list, but turned off: turn it on there", opt.Value)
			}
			return fmt.Errorf("%s is already in the list", opt.Value)
		}
		if slices.Contains(names[:i], name) {
			return fmt.Errorf("%s is there twice", name)
		}
	}
	if len(c.CustomModels)+len(names) > customModelsMax {
		return fmt.Errorf("there can be at most %d added models: remove some first", customModelsMax)
	}
	return nil
}

// AddModels lets people choose more models. They work at once, without a restart.
func (c *Config) AddModels(names []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkNewModelsLocked(names); err != nil {
		return err
	}
	c.CustomModels = slices.Concat(c.CustomModels, names)
	return c.saveLocked()
}

// RemoveModel takes an added model out of the list. Sessions that run on it keep it. One
// that a setting names stays, because that setting would then quietly mean another model.
func (c *Config) RemoveModel(name string) error {
	name = strings.TrimSpace(name)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !slices.Contains(c.CustomModels, name) {
		if grokrun.IsKnownModel(name) {
			return fmt.Errorf("%s came with Grok Work and cannot be removed: turn it off instead", name)
		}
		return fmt.Errorf("model %q is not in the list", name)
	}
	if uses := c.modelUsesLocked(name); len(uses) > 0 {
		return fmt.Errorf("%s is still used by %s: choose another model there first", name, strings.Join(uses, ", "))
	}
	c.CustomModels = slices.DeleteFunc(slices.Clone(c.CustomModels), func(m string) bool { return m == name })
	c.DisabledModels = slices.DeleteFunc(slices.Clone(c.DisabledModels), func(m string) bool { return m == name })
	return c.saveLocked()
}

// modelUsesLocked names the settings that hold name, as the page calls them. The ones
// for Auto count while it is off too, because they come back with it.
func (c *Config) modelUsesLocked(name string) []string {
	auto := c.AutoModel
	if auto == nil {
		auto = &AutoModel{}
	}
	var uses []string
	for _, s := range []struct {
		label  string
		models []string
	}{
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
	} {
		if slices.ContainsFunc(s.models, func(m string) bool { return strings.TrimSpace(m) == name }) {
			uses = append(uses, s.label)
		}
	}
	return uses
}

// normalizeCustomModels cleans a stored list. A model that Grok Work has come with since
// it was added is left out, as the curated one has the same name.
func normalizeCustomModels(in []string) []string {
	var out []string
	for _, name := range in {
		name = strings.TrimSpace(name)
		if name == "" || grokrun.IsKnownModel(name) || slices.Contains(out, name) {
			continue
		}
		if _, ok := grokrun.AgentForModel(name); !ok {
			fmt.Fprintf(os.Stderr, "[warn] customModels %q does not say which program runs it and was IGNORED\n", name)
			continue
		}
		out = append(out, name)
	}
	return out
}
