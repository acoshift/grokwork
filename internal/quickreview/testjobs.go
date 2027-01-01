package quickreview

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// A passed check says little by itself: many only build. TestJob is a check that runs
// tests, and for what. What cannot be told from the files is left out, so that a change
// never counts as tested by mistake.
type TestJob struct {
	// Name is the check as GitHub shows it. A * stands for what only GitHub knows, such
	// as the values of a matrix.
	Name string
	// Dir is the folder whose tests run, from the top of the repository.
	Dir string
	// Lang is go, js, or another language, or empty when any can be meant.
	Lang string
}

var (
	goTest    = regexp.MustCompile(`\bgo\s+test\b([^|;&#]*)`)
	otherTest = []struct {
		lang string
		re   *regexp.Regexp
	}{
		{"js", regexp.MustCompile(`\b(npm|pnpm|yarn|bun)\s+(run\s+)?(-\S+\s+)*test(:\S+)?(\s|$)|\b(vitest|jest)\b(\s+run)?|\bplaywright\s+test\b|\bsvelte-kit\s+test\b`)},
		{"py", regexp.MustCompile(`\bpytest\b|\bpython3?\s+-m\s+unittest\b`)},
		{"rs", regexp.MustCompile(`\bcargo\s+(test|nextest)\b`)},
		{"swift", regexp.MustCompile(`\bxcodebuild\b.*\btest\b|\bswift\s+test\b`)},
		{"java", regexp.MustCompile(`\b(gradlew?|mvnw?)\b.*\b(test|verify|check)\b`)},
		{"", regexp.MustCompile(`\b(make|just|task)\s+(\S+\s+)*test\b`)},
	}
	installs  = regexp.MustCompile(`\b(install|add|npx\s+playwright\s+install)\b`)
	cdOnly    = regexp.MustCompile(`^cd\s+(\S+)$`)
	cdFirst   = regexp.MustCompile(`^cd\s+(\S+)\s*&&\s*`)
	plainDir  = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_./-]*$`)
	goPackage = regexp.MustCompile(`^(\./)?([A-Za-z0-9_./-]*?)/?(\.\.\.)?$`)
	expr      = regexp.MustCompile(`\$\{\{.*?\}\}`)
)

// langs says which tests can cover a file. Any can cover one that is not here, such as
// a template.
var langs = map[string]string{
	".go": "go", ".mod": "go",
	".js": "js", ".mjs": "js", ".cjs": "js", ".jsx": "js", ".ts": "js", ".mts": "js", ".tsx": "js",
	".svelte": "js", ".vue": "js", ".css": "js", ".scss": "js", ".html": "js",
	".py": "py", ".rs": "rs", ".swift": "swift", ".java": "java", ".kt": "java",
}

// ScriptTests returns the tests that a shell script runs, for a check with that name.
func ScriptTests(name, dir, script string) []TestJob {
	var out []TestJob
	known := true
	dir = path.Clean(cmp.Or(dir, "."))
	script = strings.ReplaceAll(script, "\\\n", " ")
	for line := range strings.Lines(script) {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		if m := cdOnly.FindStringSubmatch(line); m != nil {
			if known = known && plainDir.MatchString(m[1]); known {
				dir = path.Join(dir, m[1])
			}
			continue
		}
		at := dir
		if m := cdFirst.FindStringSubmatch(line); m != nil && known && plainDir.MatchString(m[1]) {
			// It also counts for the lines after it.
			at, dir = path.Join(dir, m[1]), path.Join(dir, m[1])
			line = line[len(m[0]):]
		}
		// A test that may fail says nothing, and neither does one in a folder that
		// cannot be told.
		if !known || strings.Contains(line, "||") || strings.Contains(line, "cd ") || strings.HasPrefix(line, "echo ") {
			if strings.Contains(line, "cd ") {
				known = false
			}
			continue
		}
		if m := goTest.FindStringSubmatch(line); m != nil {
			out = append(out, goTests(name, at, m[1])...)
			continue
		}
		for _, t := range otherTest {
			if t.re.MatchString(line) && !installs.MatchString(line) {
				out = append(out, TestJob{Name: name, Dir: at, Lang: t.lang})
				break
			}
		}
	}
	return slices.DeleteFunc(out, func(j TestJob) bool { return j.Dir == ".." || strings.HasPrefix(j.Dir, "../") })
}

// goTests reads the packages of a go test command. One with -run tests only a part.
func goTests(name, dir, args string) []TestJob {
	var out []TestJob
	for arg := range strings.FieldsSeq(args) {
		arg = strings.Trim(arg, `"'`)
		switch {
		case strings.HasPrefix(arg, "-run"), strings.HasPrefix(arg, "-skip"), strings.HasPrefix(arg, "-list"):
			return nil
		case strings.HasPrefix(arg, "$"), strings.HasPrefix(arg, "${{"):
			// A list of packages that the script or a matrix makes. All parts of the
			// matrix have to pass, and they are taken to be the whole.
			return []TestJob{{Name: name, Dir: dir, Lang: "go"}}
		case strings.HasPrefix(arg, "."):
			if m := goPackage.FindStringSubmatch(arg); m != nil && m[3] != "" {
				out = append(out, TestJob{Name: name, Dir: path.Join(dir, m[2]), Lang: "go"})
			}
		}
	}
	return out
}

// WorkflowTests returns the tests that a GitHub Actions workflow runs for pull requests.
// A workflow it cannot read has none.
func WorkflowTests(raw []byte) []TestJob {
	type run struct {
		Dir string `yaml:"working-directory"`
	}
	type defaults struct {
		Run run `yaml:"run"`
	}
	var w struct {
		On       yaml.Node `yaml:"on"`
		Defaults defaults  `yaml:"defaults"`
		Jobs     map[string]struct {
			Name     string    `yaml:"name"`
			Defaults defaults  `yaml:"defaults"`
			Continue yaml.Node `yaml:"continue-on-error"`
			Strategy struct {
				Matrix yaml.Node `yaml:"matrix"`
			} `yaml:"strategy"`
			Steps []struct {
				If       string    `yaml:"if"`
				Run      string    `yaml:"run"`
				Dir      string    `yaml:"working-directory"`
				Continue yaml.Node `yaml:"continue-on-error"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if yaml.Unmarshal(raw, &w) != nil || !onPullRequest(w.On) {
		return nil
	}
	mayFail := func(n yaml.Node) bool { return n.Value != "" && n.Value != "false" }
	var out []TestJob
	for id, job := range w.Jobs {
		if mayFail(job.Continue) {
			continue
		}
		name := expr.ReplaceAllString(cmp.Or(job.Name, id), "*")
		if !job.Strategy.Matrix.IsZero() && !strings.Contains(name, "*") {
			name += "*" // GitHub adds the values: Test (1, linux)
		}
		for _, step := range job.Steps {
			// A step with a condition may not have run although the check passed.
			if step.Run == "" || step.If != "" && !strings.Contains(step.If, "always()") && !strings.Contains(step.If, "cancelled()") || mayFail(step.Continue) {
				continue
			}
			dir := cmp.Or(step.Dir, job.Defaults.Run.Dir, w.Defaults.Run.Dir)
			if strings.Contains(dir, "$") {
				continue
			}
			out = append(out, ScriptTests(name, dir, step.Run)...)
		}
	}
	slices.SortFunc(out, func(a, b TestJob) int { return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.Dir, b.Dir)) })
	return out
}

func onPullRequest(on yaml.Node) bool {
	switch on.Kind {
	case yaml.ScalarNode:
		return on.Value == "pull_request"
	case yaml.SequenceNode:
		return slices.ContainsFunc(on.Content, func(n *yaml.Node) bool { return n.Value == "pull_request" })
	case yaml.MappingNode:
		for i := 0; i < len(on.Content); i += 2 {
			if on.Content[i].Value == "pull_request" {
				return true
			}
		}
	}
	return false
}

func (j TestJob) covers(file string) bool {
	if j.Dir != "." && j.Dir != "" && !strings.HasPrefix(file, j.Dir+"/") {
		return false
	}
	lang := langs[strings.ToLower(path.Ext(file))]
	return lang == "" || j.Lang == "" || lang == j.Lang
}

// match puts the files that the same checks test together, and returns those that none
// does.
func match(files []string, jobs []TestJob) (tested []Tested, untested []string) {
	for _, f := range files {
		var by []string
		for _, j := range jobs {
			if j.covers(f) && !slices.Contains(by, j.Name) {
				by = append(by, j.Name)
			}
		}
		slices.Sort(by)
		i := slices.IndexFunc(tested, func(t Tested) bool { return slices.Equal(t.By, by) })
		switch {
		case len(by) == 0:
			untested = append(untested, f)
		case i < 0:
			tested = append(tested, Tested{Files: []string{f}, By: by})
		case len(tested[i].Files) < maxReasonFiles:
			tested[i].Files = append(tested[i].Files, f)
		}
	}
	return tested, untested
}

// CheckResult is a check of the commit.
type CheckResult struct {
	Name   string
	Passed bool
}

// PassedTests returns the names in r.Tests whose checks have all passed.
func (r Rules) PassedTests(results []CheckResult) []string {
	var out []string
	for _, t := range r.Tests {
		for _, name := range t.By {
			if slices.Contains(out, name) {
				continue
			}
			found, failed := false, false
			for _, c := range results {
				if nameMatches(name, c.Name) {
					found = true
					failed = failed || !c.Passed
				}
			}
			if found && !failed {
				out = append(out, name)
			}
		}
	}
	return out
}

// Unproven returns the files whose tests are not among passed.
func (r Rules) Unproven(passed []string) []string {
	var out []string
	for _, t := range r.Tests {
		if !slices.ContainsFunc(t.By, func(name string) bool { return slices.Contains(passed, name) }) {
			out = append(out, t.Files...)
		}
	}
	return out
}

func nameMatches(pattern, name string) bool {
	parts := strings.Split(pattern, "*")
	rest, ok := strings.CutPrefix(name, parts[0])
	if !ok {
		return false
	}
	if len(parts) == 1 {
		return rest == ""
	}
	for _, p := range parts[1 : len(parts)-1] {
		_, after, found := strings.Cut(rest, p)
		if !found {
			return false
		}
		rest = after
	}
	return strings.HasSuffix(rest, parts[len(parts)-1])
}
