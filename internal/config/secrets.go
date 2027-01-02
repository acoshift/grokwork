package config

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Secrets are values that the tests of a project need. Runs that change code and the
// checks get them as environment variables. Deploys have their own.

const (
	maxSecrets     = 50
	maxSecretBytes = 32 << 10
	// minSecretLen is the shortest value that can be masked without hiding ordinary
	// words: with "test", every reply about tests would be full of holes.
	minSecretLen = 8
)

// ProjectSecrets is stored under projects.<name>.secrets. Never log it or send it to a
// client: Names is for that.
type ProjectSecrets struct {
	// Rev goes up with every change, also when one is removed. A check that passed with
	// other secrets is not taken over.
	Rev   int                      `json:"rev,omitzero"`
	Items map[string]ProjectSecret `json:"items,omitempty"`
}

// ProjectSecret is one of them.
type ProjectSecret struct {
	Value     string    `json:"value"`
	ChangedAt time.Time `json:"changedAt,omitzero"`
	// ChangedBy is a name to show. It decides nothing.
	ChangedBy string `json:"changedBy,omitempty"`
}

// SecretItem is what may be shown of one.
type SecretItem struct {
	Name      string
	ChangedAt time.Time
	ChangedBy string
}

func (s *ProjectSecrets) clone() *ProjectSecrets {
	if s == nil {
		return nil
	}
	return &ProjectSecrets{Rev: s.Rev, Items: maps.Clone(s.Items)}
}

// Names lists the secrets, by name.
func (s *ProjectSecrets) Names() []string {
	if s == nil {
		return nil
	}
	return slices.Sorted(maps.Keys(s.Items))
}

// Values are for the one who masks them.
func (s *ProjectSecrets) Values() []string {
	var out []string
	for _, name := range s.Names() {
		out = append(out, s.Items[name].Value)
	}
	return out
}

// Env has them as NAME=value.
func (s *ProjectSecrets) Env() []string {
	var out []string
	for _, name := range s.Names() {
		out = append(out, name+"="+s.Items[name].Value)
	}
	return out
}

func (s *ProjectSecrets) list() []SecretItem {
	var out []SecretItem
	for _, name := range s.Names() {
		out = append(out, SecretItem{Name: name, ChangedAt: s.Items[name].ChangedAt, ChangedBy: s.Items[name].ChangedBy})
	}
	return out
}

var (
	secretNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,99}$`)
	// Names that change how the agent, git, or a shell works, or that grokwork sets
	// itself. Everything else belongs to the project.
	reservedSecretNames = []string{
		"PATH", "HOME", "USER", "LOGNAME", "SHELL", "PWD", "OLDPWD", "TMPDIR", "TERM", "LANG", "IFS", "ENV", "CDPATH",
		"ZDOTDIR", "BASH_ENV", "BASHOPTS", "SHELLOPTS", "PS4", "PROMPT_COMMAND", "NODE_OPTIONS", "NODE_PATH", "PYTHONPATH", "PYTHONSTARTUP",
		"EDITOR", "VISUAL", "PAGER", "SSH_AUTH_SOCK", "SSH_ASKPASS", "CI",
		"GOCACHE", "GOMODCACHE", "GOTMPDIR", "GOFLAGS", "GOENV", "GOMAXPROCS",
	}
	reservedSecretPrefixes = []string{"GW_", "GROK", "XAI_", "CLAUDE", "ANTHROPIC_", "GEMINI_", "AGY_", "GH_", "GITHUB_", "GIT_", "LD_", "DYLD_", "LC_", "XDG_"}
)

// ValidateSecretName says why a name cannot be used. It does not repeat the name: errors
// go to the audit log, and somebody can paste a token into the wrong field.
func ValidateSecretName(name string) error {
	if !secretNameRe.MatchString(name) {
		return errors.New("a name has letters, digits, and _, does not start with a digit, and has at most 100 characters")
	}
	upper := strings.ToUpper(name)
	if slices.Contains(reservedSecretNames, upper) || slices.ContainsFunc(reservedSecretPrefixes, func(p string) bool { return strings.HasPrefix(upper, p) }) {
		return errors.New("this name is used by the server, the agent, or git: choose another one")
	}
	return nil
}

func validateSecretValue(value string) error {
	switch {
	case utf8.RuneCountInString(value) < minSecretLen:
		return fmt.Errorf("the value is shorter than %d characters, so it cannot be hidden in logs: one that is not secret can go in the repository", minSecretLen)
	case len(value) > maxSecretBytes:
		return fmt.Errorf("the value is larger than %d KB", maxSecretBytes>>10)
	case !utf8.ValidString(value) || strings.ContainsRune(value, 0):
		return errors.New("the value has to be text")
	}
	return nil
}

// ProjectSecrets returns the secrets of a project with their values, or nil.
func (c *Config) ProjectSecrets(project string) *ProjectSecrets {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.Projects[project].Secrets.clone()
}

// SetProjectSecret is SetProjectSecretBy without a name.
func (c *Config) SetProjectSecret(project, name, value string) error {
	return c.SetProjectSecretBy(project, name, value, "")
}

// SetProjectSecretBy adds or replaces one, in the name of by. The line break that a paste or an editor leaves
// at the end of a value with one line is taken off.
func (c *Config) SetProjectSecretBy(project, name, value, by string) error {
	name = strings.TrimSpace(name)
	if err := ValidateSecretName(name); err != nil {
		return err
	}
	if trimmed := strings.TrimRight(value, "\r\n"); !strings.Contains(trimmed, "\n") {
		value = trimmed
	}
	if strings.TrimSpace(value) == "" {
		return errors.New("the value is empty")
	}
	if err := validateSecretValue(value); err != nil {
		return err
	}
	return c.changeProjectSecrets(project, func(s *ProjectSecrets) error {
		if _, ok := s.Items[name]; !ok && len(s.Items) >= maxSecrets {
			return fmt.Errorf("a project can have %d secrets", maxSecrets)
		}
		if s.Items == nil {
			s.Items = map[string]ProjectSecret{}
		}
		s.Items[name] = ProjectSecret{Value: value, ChangedAt: time.Now().UTC().Truncate(time.Second), ChangedBy: strings.TrimSpace(by)}
		return nil
	})
}

// RemoveProjectSecret removes one.
func (c *Config) RemoveProjectSecret(project, name string) error {
	return c.changeProjectSecrets(project, func(s *ProjectSecrets) error {
		if _, ok := s.Items[name]; !ok {
			return errors.New("there is no secret with this name")
		}
		delete(s.Items, name)
		return nil
	})
}

func (c *Config) changeProjectSecrets(project string, fn func(*ProjectSecrets) error) error {
	project = strings.TrimSpace(project)
	c.mu.Lock()
	defer c.mu.Unlock()
	pc, ok := c.Projects[project]
	if !ok {
		return fmt.Errorf("project %q not found", project)
	}
	s := pc.Secrets.clone()
	if s == nil {
		s = &ProjectSecrets{}
	}
	if err := fn(s); err != nil {
		return err
	}
	s.Rev++
	pc.Secrets = s
	c.Projects[project] = pc
	return c.saveLocked()
}
