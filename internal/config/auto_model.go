package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/acoshift/grokwork/internal/grokrun"
)

// ModelAuto, as the task model, means grokwork picks the model of each new
// session: a small model judges how hard the task is, and the session gets the
// first model listed for that level whose account has room (bot.resolveAutoCLI).
//
// It is not the name of a model. Anything that runs a CLI without that choice
// gets the first standard model instead (taskModelLocked).
const ModelAuto = "auto"

const defaultAutoMaxUsedPercent = 85

// AutoModel is what Auto may choose from.
type AutoModel struct {
	// ClassifierModel judges the task. Empty falls back to SummarizeModel, then to
	// the first standard model.
	ClassifierModel string `json:"classifierModel,omitempty"`
	// The models for each level, best first. An empty Light or Hard uses Standard.
	Light    []string `json:"light,omitempty"`
	Standard []string `json:"standard,omitempty"`
	Hard     []string `json:"hard,omitempty"`
	// MaxUsedPercent is how full an account's plan may be before Auto prefers
	// another one. Unset means 85.
	MaxUsedPercent *int `json:"maxUsedPercent,omitempty"`
}

func (a *AutoModel) clone() *AutoModel {
	if a == nil {
		return nil
	}
	return &AutoModel{
		ClassifierModel: a.ClassifierModel,
		Light:           slices.Clone(a.Light),
		Standard:        slices.Clone(a.Standard),
		Hard:            slices.Clone(a.Hard),
		MaxUsedPercent:  cloneIntPtr(a.MaxUsedPercent),
	}
}

func isAuto(model string) bool { return strings.EqualFold(strings.TrimSpace(model), ModelAuto) }

// AutoTaskModel reports whether the task model is Auto.
func (c *Config) AutoTaskModel() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return isAuto(c.Model)
}

// AutoModelSettings is a copy of the stored settings.
func (c *Config) AutoModelSettings() AutoModel {
	if c == nil {
		return AutoModel{}
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.AutoModel == nil {
		return AutoModel{}
	}
	return *c.AutoModel.clone()
}

// AutoMaxUsedPercent is how full a plan may be before Auto prefers another.
func (c *Config) AutoMaxUsedPercent() int {
	if m := c.AutoModelSettings().MaxUsedPercent; m != nil {
		return *m
	}
	return defaultAutoMaxUsedPercent
}

// AutoCandidates is what Auto may choose for each level, best first, without the
// disabled models. A level with no list of its own is left out.
func (c *Config) AutoCandidates() map[grokrun.Difficulty][]AgentCLI {
	out := map[grokrun.Difficulty][]AgentCLI{}
	if c == nil {
		return out
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.AutoModel == nil {
		return out
	}
	for level, models := range map[grokrun.Difficulty][]string{
		grokrun.TaskLight: c.AutoModel.Light, grokrun.TaskStandard: c.AutoModel.Standard, grokrun.TaskHard: c.AutoModel.Hard,
	} {
		for _, m := range models {
			if a, ok := c.usableModelLocked(m); ok {
				out[level] = append(out[level], c.cliLocked(a, m))
			}
		}
	}
	return out
}

// AutoClassifierCLI is the invocation that judges a task.
func (c *Config) AutoClassifierCLI() (AgentCLI, error) {
	if c == nil {
		return AgentCLI{}, ErrNoTaskModel
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	var judge string
	if c.AutoModel != nil {
		judge = c.AutoModel.ClassifierModel
	}
	models := c.backupsLocked("", []string{judge, c.SummarizeModel}, c.SummarizeBackupModels, c.taskModelsLocked())
	if len(models) == 0 {
		return AgentCLI{}, ErrNoTaskModel
	}
	a, _ := c.usableModelLocked(models[0])
	cli := c.cliLocked(a, models[0])
	cli.Backups = models[1:]
	return cli, nil
}

// usableModelLocked reports which CLI runs m, if m is enabled and names one.
func (c *Config) usableModelLocked(m string) (grokrun.Agent, bool) {
	if !c.modelAllowedLocked(m) {
		return "", false
	}
	return grokrun.AgentForModel(m)
}

// taskModelLocked is the task model as a name a CLI knows. Read it, never c.Model,
// to run or label something: under Auto it is the first enabled standard model,
// or empty when there is none.
func (c *Config) taskModelLocked() string {
	if !isAuto(c.Model) {
		return strings.TrimSpace(c.Model)
	}
	if models := c.backupsLocked("", c.taskModelsLocked()); len(models) > 0 {
		return models[0]
	}
	return ""
}

// taskModelsLocked is every model that can stand in for the task model, best first:
// under Auto the standard ones, else only the model itself.
func (c *Config) taskModelsLocked() []string {
	switch {
	case !isAuto(c.Model):
		return []string{c.Model}
	case c.AutoModel != nil:
		return c.AutoModel.Standard
	default:
		return nil
	}
}

// backupsLocked joins lists in order, without primary, repeats, and models that are
// disabled or that no CLI owns.
func (c *Config) backupsLocked(primary string, lists ...[]string) []string {
	var out []string
	for _, m := range slices.Concat(lists...) {
		m = strings.TrimSpace(m)
		if m == "" || isAuto(m) || m == strings.TrimSpace(primary) || slices.Contains(out, m) {
			continue
		}
		if _, ok := c.usableModelLocked(m); ok {
			out = append(out, m)
		}
	}
	return out
}

// BackupCLI is the invocation of a model from AgentCLI.Backups. It is false when the
// model has been disabled since.
func (c *Config) BackupCLI(model string) (AgentCLI, bool) {
	if c == nil {
		return AgentCLI{}, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	a, ok := c.usableModelLocked(model)
	if !ok {
		return AgentCLI{}, false
	}
	return c.cliLocked(a, model), true
}

// ChosenForAutoOnly reports whether model is a backup only because Auto lists it.
// Auto promises to never pay by use, so such a model must keep that promise.
func (c *Config) ChosenForAutoOnly(model string) bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	named := slices.Concat([]string{c.SummarizeModel, c.ReviewModel, c.AskModel, c.QuickReviewModel}, c.SummarizeBackupModels, c.ReviewBackupModels, c.AskBackupModels, c.QuickReviewBackupModels)
	return isAuto(c.Model) && !slices.Contains(named, model)
}

// cleanModelListLocked removes repeats and refuses a name that is neither curated nor
// stored already. A disabled model may stay: it is passed over.
func (c *Config) cleanModelListLocked(label string, submitted, stored []string) ([]string, error) {
	var out []string
	for _, m := range submitted {
		m = strings.TrimSpace(m)
		if m == "" || slices.Contains(out, m) {
			continue
		}
		if !c.knownModelLocked(m) && !slices.Contains(stored, m) {
			return nil, fmt.Errorf("%s model %q is not a known model", label, m)
		}
		out = append(out, m)
	}
	return out, nil
}

// checkAutoModelLocked cleans submitted settings. model is the task model being
// saved with them.
func (c *Config) checkAutoModelLocked(in *AutoModel, model string) (*AutoModel, error) {
	out := in.clone()
	if out == nil {
		out = &AutoModel{}
	}
	var stored AutoModel
	if c.AutoModel != nil {
		stored = *c.AutoModel
	}
	out.ClassifierModel = strings.TrimSpace(out.ClassifierModel)
	if err := c.checkModelChoiceLocked("Auto's judge model", out.ClassifierModel, stored.ClassifierModel); err != nil {
		return nil, err
	}
	for _, l := range []struct {
		label  string
		models *[]string
		stored []string
	}{{"light", &out.Light, stored.Light}, {"standard", &out.Standard, stored.Standard}, {"hard", &out.Hard, stored.Hard}} {
		clean, err := c.cleanModelListLocked(l.label, *l.models, l.stored)
		if err != nil {
			return nil, err
		}
		*l.models = clean
	}
	if p := out.MaxUsedPercent; p != nil && (*p < 1 || *p > 100) {
		return nil, errors.New("the limit for Auto must be from 1 to 100 percent")
	}
	if isAuto(model) && !slices.ContainsFunc(out.Standard, func(m string) bool { _, ok := c.usableModelLocked(m); return ok }) {
		return nil, errors.New("Auto needs at least one enabled model for standard tasks")
	}
	return out, nil
}
