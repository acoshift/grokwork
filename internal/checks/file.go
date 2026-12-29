// Package checks runs the checks of pull requests on this machine. A repository names
// them in .grokwork/checks.yaml, and internal/bot says which commit to check.
package checks

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/acoshift/grokwork/internal/deploy"
)

// Path is where a repository names its checks.
const Path = ".grokwork/checks.yaml"

const (
	maxChecks      = 20
	maxScriptBytes = 8000
	maxPaths       = 50
	DefaultTimeout = 20 * time.Minute
	MaxTimeout     = time.Hour
)

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// Spec is one check, as the file has it.
type Spec struct {
	Name string `yaml:"-"`
	// Dir is where it runs, from the top of the repository.
	Dir string `yaml:"dir,omitempty"`
	// Paths are globs. The check runs only when a changed file matches one. Without
	// any it always runs.
	Paths []string `yaml:"paths,omitempty"`
	// Run is a shell script. It stops at the first command that fails.
	Run string `yaml:"run"`
	// Timeout is a duration such as 10m.
	Timeout string `yaml:"timeout,omitempty"`

	timeout time.Duration
	globs   []*regexp.Regexp
}

// Parse reads a checks file. An unknown key is an error: a typo that dropped a check
// without a word would look like a check that passes.
func Parse(raw []byte) ([]Spec, error) {
	var f struct {
		Version int             `yaml:"version"`
		Checks  map[string]Spec `yaml:"checks"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %s", Path, strings.TrimPrefix(err.Error(), "yaml: "))
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: only one document is allowed", Path)
	}
	switch {
	case f.Version != 1:
		return nil, fmt.Errorf("%s: version must be 1", Path)
	case len(f.Checks) == 0:
		return nil, fmt.Errorf("%s: it has no checks", Path)
	case len(f.Checks) > maxChecks:
		return nil, fmt.Errorf("%s: %d checks, and the limit is %d", Path, len(f.Checks), maxChecks)
	}
	var out []Spec
	for _, name := range slices.Sorted(maps.Keys(f.Checks)) {
		s := f.Checks[name]
		s.Name = name
		if err := s.clean(); err != nil {
			return nil, fmt.Errorf("%s: check %q: %w", Path, name, err)
		}
		out = append(out, s)
	}
	return out, nil
}

func (s *Spec) clean() error {
	s.Run = strings.TrimSpace(s.Run)
	switch {
	case !nameRe.MatchString(s.Name):
		return errors.New("a name has lowercase letters, digits, - and _, up to 40")
	case s.Run == "":
		return errors.New("run is empty")
	case len(s.Run) > maxScriptBytes:
		return fmt.Errorf("run is longer than %d bytes: put it in a script", maxScriptBytes)
	case strings.ContainsRune(s.Run, 0):
		return errors.New("run has a NUL byte")
	case len(s.Paths) > maxPaths:
		return fmt.Errorf("more than %d paths", maxPaths)
	}
	if err := deploy.ValidateDir(s.Dir); err != nil {
		return fmt.Errorf("dir: %w", err)
	}
	s.timeout = DefaultTimeout
	if s.Timeout != "" {
		d, err := time.ParseDuration(s.Timeout)
		if err != nil || d < time.Second || d > MaxTimeout {
			return fmt.Errorf("timeout must be between 1s and %s, such as 10m", MaxTimeout)
		}
		s.timeout = d
	}
	for _, p := range s.Paths {
		p = strings.TrimPrefix(strings.TrimSpace(p), "/")
		if p == "" {
			return errors.New("a path is empty")
		}
		s.globs = append(s.globs, globRegexp(p))
	}
	return nil
}

// Wants reports whether the check has to run for these changed files. A change of the
// checks file itself runs all of them.
func (s Spec) Wants(changed []string) bool {
	if len(s.globs) == 0 {
		return true
	}
	return slices.ContainsFunc(changed, func(f string) bool {
		return f == Path || slices.ContainsFunc(s.globs, func(re *regexp.Regexp) bool { return re.MatchString(f) })
	})
}

// globRegexp knows ** for any folders, * within one name, and ? for one character. A
// path that ends with / means all that is in the folder.
func globRegexp(glob string) *regexp.Regexp {
	if strings.HasSuffix(glob, "/") {
		glob += "**"
	}
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(glob); {
		switch {
		case strings.HasPrefix(glob[i:], "**/"):
			b.WriteString("(.*/)?")
			i += 3
		case strings.HasPrefix(glob[i:], "**"):
			b.WriteString(".*")
			i += 2
		case glob[i] == '*':
			b.WriteString("[^/]*")
			i++
		case glob[i] == '?':
			b.WriteString("[^/]")
			i++
		default:
			b.WriteString(regexp.QuoteMeta(glob[i : i+1]))
			i++
		}
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String())
}
