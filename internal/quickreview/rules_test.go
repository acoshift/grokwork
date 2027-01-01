package quickreview

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func patch(path string, lines ...string) File {
	return File{Path: path, Patch: "diff --git a/" + path + " b/" + path + "\n--- a/" + path + "\n+++ b/" + path + "\n@@ -1 +1 @@\n" + strings.Join(lines, "\n") + "\n"}
}

var allTests = []TestJob{{Name: "Test", Dir: "."}}

func TestRate(t *testing.T) {
	many := func(n int) []string { return slices.Repeat([]string{"+x := 1"}, n) }
	for name, tc := range map[string]struct {
		change Change
		in     RuleInput
		need   string
		text   string
	}{
		"small and tested":      {change: Change{Files: []File{patch("ui/list.go", "-a", "+b")}}, need: NeedNone},
		"words need no tests":   {change: Change{Files: []File{patch("README.md", many(900)...)}}, in: RuleInput{Jobs: []TestJob{}}, need: NeedNone},
		"no check tests it":     {change: Change{Files: []File{patch("ui/list.go", "+b")}}, in: RuleInput{Jobs: []TestJob{{Name: "Web", Dir: "web"}}}, need: NeedLook, text: "No check runs tests"},
		"fork":                  {change: Change{Files: []File{patch("ui/list.go", "+b")}}, in: RuleInput{Fork: true}, need: NeedFull, text: "fork"},
		"sign-in":               {change: Change{Files: []File{patch("web/SignInForm.svelte", "+b")}}, need: NeedFull, text: "sign-in"},
		"author is not auth":    {change: Change{Files: []File{patch("ui/author.go", "+b")}}, need: NeedNone},
		"route group":           {change: Change{Files: []File{patch("src/routes/(auth)/agent/[currency]/+page.svelte", "+b")}}, need: NeedNone},
		"page behind a group":   {change: Change{Files: []File{patch("src/routes/(app)/login/+page.svelte", "+b")}}, need: NeedFull, text: "sign-in"},
		"translation":           {change: Change{Files: []File{patch("src/translation/en.json", "+\"wallet\": \"Wallet password\"")}}, need: NeedNone},
		"money path":            {change: Change{Files: []File{patch("api/userCredits/x.go", "+b")}}, need: NeedFull, text: "money"},
		"currency in the code":  {change: Change{Files: []File{patch("api/launch.go", "+	cur := play.ProviderCurrency")}}, need: NeedLook, text: "deal with money"},
		"migration":             {change: Change{Files: []File{patch("db/0001.sql", "+select 1")}}, need: NeedFull, text: "database"},
		"deletes rows":          {change: Change{Files: []File{patch("db/clean.go", "+	db.Exec(`delete from users`)")}}, need: NeedLook, text: "delete data"},
		"workflow":              {change: Change{Files: []File{patch(".github/workflows/test.yaml", "+b")}}, need: NeedFull, text: "checked, built, or deployed"},
		"instructions":          {change: Change{Files: []File{patch("AGENTS.md", "+b")}}, need: NeedLook, text: "agents are told"},
		"mock in production":    {change: Change{Files: []File{patch("api/launch.go", "+	s := mockLoginSession(sid)")}}, need: NeedLook, text: "temporary or mock"},
		"mock removed":          {change: Change{Files: []File{patch("api/launch.go", "-	s := mockLoginSession(sid)")}}, need: NeedNone},
		"mock in a test":        {change: Change{Files: []File{patch("api/launch_test.go", "+	s := mockSession(sid)")}}, need: NeedNone},
		"test lines removed":    {change: Change{Files: []File{patch("api/launch_test.go", "-a", "-b", "+c")}}, need: NeedFull, text: "removes or skips tests"},
		"test skipped":          {change: Change{Files: []File{patch("api/launch_test.go", "+	t.Skip(\"later\")")}}, need: NeedFull, text: "removes or skips tests"},
		"only test left":        {change: Change{Files: []File{patch("web/a.spec.ts", "+test.only('x', f)")}}, need: NeedFull, text: "removes or skips tests"},
		"long":                  {change: Change{Files: []File{patch("ui/list.go", many(201)...)}}, need: NeedLook, text: "201 changed lines"},
		"large":                 {change: Change{Files: []File{patch("ui/list.go", many(601)...)}}, need: NeedFull, text: "large"},
		"generated lines":       {change: Change{Files: []File{{Path: "go.sum", Patch: patch("go.sum", many(900)...).Patch, Skip: true}}}, need: NeedNone},
		"not read":              {change: Change{Files: []File{patch("ui/list.go", "+b")}}, in: RuleInput{Unread: []string{"bun.lock"}}, need: NeedLook, text: "did not read"},
		"binary":                {change: Change{Files: []File{{Path: "tool.bin"}}}, need: NeedLook, text: "cannot be read"},
		"picture":               {change: Change{Files: []File{{Path: "static/logo.png"}}}, need: NeedNone},
		"a list of packages":    {change: Change{Files: []File{patch("requirements.txt", "+left-pad")}}, need: NeedLook, text: "depends on"},
		"package.json":          {change: Change{Files: []File{patch("web/package.json", "+left-pad")}}, need: NeedLook, text: "depends on"},
		"a form's schema":       {change: Change{Files: []File{patch("web/config/schema.ts", "+b")}}, need: NeedNone},
		"another branch":        {change: Change{Base: "prod", Files: []File{patch("ui/list.go", "+b")}}, in: RuleInput{Main: "main"}, need: NeedLook, text: "into prod, not into main"},
		"the main branch":       {change: Change{Base: "main", Files: []File{patch("ui/list.go", "+b")}}, in: RuleInput{Main: "main"}, need: NeedNone},
		"the project's own":     {change: Change{Files: []File{patch("ui/list.go", "+b")}}, in: RuleInput{Sensitive: []string{"ui/list.go"}}, need: NeedFull, text: "sensitive"},
		"header is not a line":  {change: Change{Files: []File{{Path: "ui/a.go", Patch: "--- a/wallet\n+++ b/wallet\n@@ -1 +1 @@\n+b\n"}}}, need: NeedNone},
		"context is not change": {change: Change{Files: []File{patch("ui/a.go", " wallet := 1", "+b")}}, need: NeedNone},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.in.Jobs == nil {
				tc.in.Jobs = allTests
			}
			r := Rate(tc.change, tc.in)
			if got := Worst(r.Reasons); got != tc.need || !r.Rated() {
				t.Fatalf("need %q, want %q: %+v", got, tc.need, r.Reasons)
			}
			if tc.text != "" && !slices.ContainsFunc(r.Reasons, func(x Reason) bool { return strings.Contains(x.Text, tc.text) }) {
				t.Errorf("no reason with %q: %+v", tc.text, r.Reasons)
			}
		})
	}
}

// The model may only make the answer stricter.
func TestModelCannotClearTheRules(t *testing.T) {
	fork := Rate(Change{Files: []File{patch("ui/a.go", "+b")}}, RuleInput{Fork: true, Jobs: allTests})
	safe := Rate(Change{Files: []File{patch("ui/a.go", "+b")}}, RuleInput{Jobs: allTests})
	for name, tc := range map[string]struct {
		rules  Rules
		review Review
		want   string
	}{
		"all clear":              {safe, Review{Person: NeedNone}, NeedNone},
		"rules win":              {fork, Review{Person: NeedNone}, NeedFull},
		"the model did not say":  {safe, Review{}, NeedLook},
		"the model wants a look": {safe, Review{Person: NeedLook}, NeedLook},
		"a small finding":        {safe, Review{Person: NeedNone, Findings: []Finding{{Severity: Low, Title: "x"}}}, NeedLook},
		"a serious finding":      {safe, Review{Person: NeedNone, Findings: []Finding{{Severity: High, Title: "x"}}}, NeedFull},
		"deep review":            {safe, Review{Person: NeedNone, DeepReview: true}, NeedFull},
	} {
		rec := Record{Rules: tc.rules, Review: tc.review}
		if got := Worst(rec.Reasons()); got != tc.want {
			t.Errorf("%s: %q, want %q: %+v", name, got, tc.want, rec.Reasons())
		}
	}
	rec := Record{Rules: safe, Review: Review{Findings: []Finding{{Severity: Medium}, {Severity: High}}}}
	if got := rec.Reasons(); got[0].Need != NeedFull {
		t.Errorf("the strictest is not first: %+v", got)
	}
	for answer, want := range map[string]string{
		`{"summary":"x","person":"none","personReason":"trust me"}`:   "none/",
		`{"summary":"x","person":" Look ","personReason":"the rule"}`: "look/the rule",
		`{"summary":"x","person":"safe to merge"}`:                    "/",
		`{"summary":"x"}`: "/",
	} {
		r, err := Parse(answer, nil)
		if err != nil || r.Person+"/"+r.PersonReason != want {
			t.Errorf("%s: %q/%q %v", answer, r.Person, r.PersonReason, err)
		}
	}
}

func TestWorkflowTests(t *testing.T) {
	for name, tc := range map[string]struct {
		yaml string
		want []TestJob
	}{
		"go in a folder": {`
on: {pull_request: {paths: ["svc/**"]}}
jobs:
  test:
    name: Test
    defaults: {run: {working-directory: svc}}
    steps:
    - run: go test ./... -count=1
`, []TestJob{{"Test", "svc", "go"}}},
		"only builds": {`
on: [pull_request]
jobs:
  api:
    steps:
    - {working-directory: api, run: "go vet ./...\ngo build ./..."}
`, nil},
		"not for pull requests": {`
on: {push: {branches: [main]}}
jobs: {test: {steps: [{run: go test ./...}]}}
`, nil},
		"matrix": {`
on: pull_request
jobs:
  test:
    strategy: {matrix: {packages: [./server/..., ./admin/...]}}
    steps:
    - run: |
        go test -timeout 3600s ${{ matrix.packages }}
`, []TestJob{{"test*", ".", "go"}}},
		"matrix in the name": {`
on: pull_request
jobs:
  test:
    name: Go ${{ matrix.go }} tests
    strategy: {matrix: {go: [1, 2]}}
    steps: [{run: go test -race ./server/...}]
`, []TestJob{{"Go * tests", "server", "go"}}},
		"web": {`
on: {pull_request: null}
jobs:
  web:
    name: admin (build + unit tests)
    steps:
    - run: bun install --frozen-lockfile
    - {working-directory: admin, run: bun run --bun test:unit}
    - run: node_modules/.bin/playwright test functional- --retries=1
`, []TestJob{{"admin (build + unit tests)", ".", "js"}, {"admin (build + unit tests)", "admin", "js"}}},
		"may be skipped or fail": {`
on: pull_request
jobs:
  a: {steps: [{if: "github.actor == 'x'", run: go test ./...}]}
  b: {continue-on-error: true, steps: [{run: go test ./...}]}
  c: {steps: [{run: "go test ./... || true"}]}
  d: {steps: [{continue-on-error: true, run: go test ./...}]}
`, nil},
		"broken": {"on: [", nil},
	} {
		if got := WorkflowTests([]byte(tc.yaml)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}

func TestScriptTests(t *testing.T) {
	for script, want := range map[string][]TestJob{
		"cd api\nexport CGO_ENABLED=0\ngo test \\\n  ./...":   {{"c", "x/api", "go"}},
		"cd api && go test ./pkg/... ./cmd/...\nbun run test": {{"c", "x/api/pkg", "go"}, {"c", "x/api/cmd", "go"}, {"c", "x/api", "js"}},
		"# go test ./...\ngo build ./...":                     nil,
		"go test -run TestOne ./...":                          nil,
		"go test ./one":                                       nil,
		"cd \"$DIR\"\ngo test ./...":                          nil,
		"cd ../..\ngo test ./...":                             nil,
		"make test":                                           {{"c", "x", ""}},
		"npm ci\nnpm run check":                               nil,
		"npx playwright install --with-deps":                  nil,
	} {
		if got := ScriptTests("c", "x", script); !slices.Equal(got, want) {
			t.Errorf("%q: %+v, want %+v", script, got, want)
		}
	}
}

func TestTestsHaveToPassForTheChangedFiles(t *testing.T) {
	jobs := []TestJob{{"Web", "web", "js"}, {"Go (*)", ".", "go"}, {"Old", "web", "js"}}
	r := Rate(Change{Files: []File{patch("web/a.ts", "+b"), patch("web/b.svelte", "+b"), patch("main.go", "+b"), patch("web/gen.py", "+b")}}, RuleInput{Jobs: jobs})
	if i := slices.IndexFunc(r.Reasons, func(x Reason) bool { return slices.Equal(x.Files, []string{"web/gen.py"}) }); i < 0 {
		t.Fatalf("the script without tests is not named: %+v", r.Reasons)
	}
	if len(r.Tests) != 2 || !slices.Equal(r.Tests[0].By, []string{"Old", "Web"}) {
		t.Fatalf("tests=%+v", r.Tests)
	}
	results := []CheckResult{{"Web", true}, {"Go (1.26)", true}, {"Go (1.27)", false}, {"CodeRabbit", true}}
	passed := r.PassedTests(results)
	if !slices.Equal(passed, []string{"Web"}) || !slices.Equal(r.Unproven(passed), []string{"main.go"}) {
		t.Fatalf("passed=%q unproven=%q", passed, r.Unproven(passed))
	}
	results[2].Passed = true
	if left := r.Unproven(r.PassedTests(results)); len(left) != 0 {
		t.Fatalf("left=%q", left)
	}

	s, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, project := range []string{"a", "b"} {
		if err := s.Update(PR{project, "o", "r", 1}, now, func(x *Record) { x.HeadSHA, x.At, x.Rules = "head", now, r }); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		head string
		want bool
	}{{"other", false}, {"HEAD", true}, {"head", false}} {
		if changed, err := s.NoteChecks("O", "R", 1, tc.head, now, results); err != nil || changed != tc.want {
			t.Fatalf("%s: changed=%v %v", tc.head, changed, err)
		}
	}
	for _, project := range []string{"a", "b"} {
		if got, _ := s.Get(PR{project, "o", "r", 1}); len(got.Passed) != 2 {
			t.Fatalf("%s: %q", project, got.Passed)
		}
	}
}
