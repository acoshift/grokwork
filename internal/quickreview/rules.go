package quickreview

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// How closely a person has to read a change before it is merged. Nothing acts on it:
// a person merges.
const (
	NeedNone = "none"
	NeedLook = "look"
	NeedFull = "review"
	// NeedWait is NeedNone with checks still to come.
	NeedWait = "wait"
)

const (
	// lookLines and fullLines are how many changed lines are too many for no review,
	// and for a quick look. Generated files and plain documents do not count.
	lookLines = 200
	fullLines = 600

	// rulesVersion goes up when older results have to be worked out again.
	rulesVersion = 2

	maxReasonFiles = 20
)

// Reason is one thing that asks for a person.
type Reason struct {
	// Need is NeedLook or NeedFull.
	Need  string   `json:"need"`
	Text  string   `json:"text"`
	Files []string `json:"files,omitempty"`
}

// Rules is what the fixed rules say about a commit. They come first, and the model can
// only add to them: whoever wrote the change could talk a model into "safe".
type Rules struct {
	V       int      `json:"v,omitzero"`
	Reasons []Reason `json:"reasons,omitempty"`
	// Tests says which checks have to pass: one of each list. The files of a list have
	// no other check that tests them.
	Tests []Tested `json:"tests,omitempty"`
}

// Tested are changed files and the checks that run tests for them.
type Tested struct {
	Files []string `json:"files"`
	By    []string `json:"by"`
}

// Rated reports whether the rules of this version have looked at the commit.
func (r Rules) Rated() bool { return r.V == rulesVersion }

func (r Rules) clone() Rules {
	r.Reasons = slices.Clone(r.Reasons)
	for i := range r.Reasons {
		r.Reasons[i].Files = slices.Clone(r.Reasons[i].Files)
	}
	r.Tests = slices.Clone(r.Tests)
	for i := range r.Tests {
		r.Tests[i].Files = slices.Clone(r.Tests[i].Files)
		r.Tests[i].By = slices.Clone(r.Tests[i].By)
	}
	return r
}

// Worst is the strictest of a list of reasons.
func Worst(reasons []Reason) string {
	need := NeedNone
	for _, r := range reasons {
		if r.Need == NeedFull {
			return NeedFull
		}
		need = NeedLook
	}
	return need
}

// RuleInput is what the rules know besides the change itself.
type RuleInput struct {
	// Main is the main branch, or empty when it is not known.
	Main string
	Fork bool
	// Sensitive are the changed files under the project's sensitive paths.
	Sensitive []string
	// Unread are the files that the model did not see in full.
	Unread []string
	Jobs   []TestJob
}

var (
	accessWords = words("auth authn authz authenticate authentication authorize authorization login logout signin signup signout oauth oidc saml sso password passwd permission role rbac acl secret credential crypto encryption otp totp jwt apikey captcha token")
	moneyWords  = words("pay payment payout wallet billing invoice withdraw withdrawal deposit bank credit debit cashback balance money currency currencie price pricing refund settle settlement commission tax checkout fx")
	dataWords   = words("migration migrate")

	moneyInCode  = words("currency currencie wallet balance payout payment refund withdraw withdrawal deposit invoice amount price pricing settle settlement cashback")
	accessInCode = words("password permission secret apikey authorize authorization unauthorized forbidden credential isadmin")
	tempInCode   = words("mock mocked hardcode hardcoded temporary temporarily workaround")

	dropData = regexp.MustCompile(`(?i)\b(drop\s+(table|column|database|index)|truncate\s+table|alter\s+table|delete\s+from)\b`)
	skipTest = regexp.MustCompile(`\bt\.Skip(Now|f)?\(|\b(it|test|describe)\.(skip|only|fixme)\(|\bx(it|describe)\(|@(pytest\.mark\.skip|Disabled|Ignore)\b`)

	testPath  = regexp.MustCompile(`(?i)(_test\.(go|py|rb|dart|exs)$|(^|/)test_[^/]*\.py$|\.(test|spec)\.[cm]?[jt]sx?$|tests?\.(swift|java|kt|cs)$|(^|/)(tests?|__tests__|testdata|testcases|e2e|__snapshots__)/)`)
	mediaPath = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp|avif|ico|svg|woff2?|ttf|otf|eot|mp4|webm|mp3|wav|pdf)$`)
	docPath   = regexp.MustCompile(`(?i)(\.(md|mdx|txt|rst|adoc)$|(^|/)(license|notice|changelog|authors)$)`)
	deployAny = regexp.MustCompile(`(?i)((^|/)\.(github|grokwork|gitlab|circleci|buildkite)/|(^|/)(\.gitlab-ci\.ya?ml|dockerfile[^/]*|[^/]*\.dockerfile|docker-compose[^/]*|compose\.ya?ml|makefile|justfile|cloudbuild[^/]*|\.tool-versions|jenkinsfile|procfile)$|(^|/)(docker|k8s|kubernetes|helm|terraform)/|^(deploy|infra|ops)/|\.tf$)`)
	dataPath  = regexp.MustCompile(`(?i)(\.sql$|(^|/)schema/|\.prisma$)`)
	// What a user reads names money and passwords all the time.
	langPath = regexp.MustCompile(`(?i)(^|/)(translations?|locales?|i18n|lang|languages?|messages)/`)
	// A route group or a parameter in the name of a folder says nothing of the page in it:
	// every page behind a sign-in can be under (auth).
	routePart = regexp.MustCompile(`(^|/)(\([^/]*\)|\[[^/]*\])`)
	// A list of dependencies can look like a document.
	dependsOn = regexp.MustCompile(`(?i)(^|/)(go\.(mod|work)|package\.json|requirements[^/]*\.(txt|in)|pyproject\.toml|pipfile|cargo\.toml|gemfile|pom\.xml|build\.gradle(\.kts)?|package\.swift|podfile)$`)
	agentPath = regexp.MustCompile(`(?i)((^|/)(agents|claude|gemini)\.md$|(^|/)\.(claude|grok|agents|cursor)/)`)
)

func words(list string) map[string]bool {
	set := map[string]bool{}
	for w := range strings.FieldsSeq(list) {
		set[w] = true
	}
	return set
}

// splitWords takes names apart: betLimit_api and BetLimitAPI both have bet, limit, and
// api. Two neighbors also count as one word, so that SignIn is signin.
func splitWords(s string) []string {
	var out []string
	var word []rune
	end := func() {
		if len(word) > 0 {
			out = append(out, strings.ToLower(string(word)))
			word = word[:0]
		}
	}
	rs := []rune(s)
	for i, r := range rs {
		if !unicode.IsLetter(r) {
			end()
			continue
		}
		if unicode.IsUpper(r) && i > 0 &&
			(unicode.IsLower(rs[i-1]) || i+1 < len(rs) && unicode.IsUpper(rs[i-1]) && unicode.IsLower(rs[i+1])) {
			end()
		}
		word = append(word, r)
	}
	end()
	for i, n := 1, len(out); i < n; i++ {
		out = append(out, out[i-1]+out[i])
	}
	return out
}

func hasWord(s string, set map[string]bool) bool {
	return slices.ContainsFunc(splitWords(s), func(w string) bool { return set[w] || set[strings.TrimSuffix(w, "s")] })
}

// Rate applies the fixed rules to a change.
func Rate(c Change, in RuleInput) Rules {
	out := Rules{V: rulesVersion}
	add := func(need, text string, files []string) {
		out.Reasons = append(out.Reasons, Reason{Need: need, Text: text, Files: files[:min(len(files), maxReasonFiles)]})
	}
	byArea := func(need, text string, files []string) {
		if len(files) > 0 {
			add(need, text, files)
		}
	}
	var access, money, data, deploy, agent, depends, dropped, blind, moneyCode, accessCode, temp, drops, code []string
	lines := 0
	for _, f := range c.Files {
		if deployAny.MatchString(f.Path) {
			deploy = append(deploy, f.Path)
		}
		if agentPath.MatchString(f.Path) {
			agent = append(agent, f.Path)
		}
		if dependsOn.MatchString(f.Path) {
			depends = append(depends, f.Path)
		} else if f.Skip || mediaPath.MatchString(f.Path) || docPath.MatchString(f.Path) {
			continue
		}
		if f.Patch == "" {
			blind = append(blind, f.Path)
			continue
		}
		p := scan(f.Patch)
		if langPath.MatchString(f.Path) {
			p.money, p.access, p.drops, p.temp = false, false, false, false
		}
		name := routePart.ReplaceAllString(f.Path, "/")
		lines += p.added + p.removed
		if testPath.MatchString(f.Path) {
			if p.deleted || p.removed > p.added || p.skips {
				dropped = append(dropped, f.Path)
			}
			continue
		}
		if !deployAny.MatchString(f.Path) {
			code = append(code, f.Path)
		}
		if hasWord(name, accessWords) {
			access = append(access, f.Path)
		} else if p.access {
			accessCode = append(accessCode, f.Path)
		}
		if hasWord(name, moneyWords) {
			money = append(money, f.Path)
		} else if p.money {
			moneyCode = append(moneyCode, f.Path)
		}
		if hasWord(name, dataWords) || dataPath.MatchString(f.Path) {
			data = append(data, f.Path)
		} else if p.drops {
			drops = append(drops, f.Path)
		}
		if p.temp {
			temp = append(temp, f.Path)
		}
	}

	if in.Fork {
		add(NeedFull, "It comes from a fork", nil)
	}
	byArea(NeedFull, "It changes one of the project's sensitive paths", in.Sensitive)
	byArea(NeedFull, "It changes sign-in, permissions, or secrets", access)
	byArea(NeedFull, "It changes money or billing code", money)
	byArea(NeedFull, "It changes the database", data)
	byArea(NeedFull, "It changes how the project is checked, built, or deployed", deploy)
	byArea(NeedFull, "It removes or skips tests", dropped)
	switch {
	case lines > fullLines:
		add(NeedFull, fmt.Sprintf("It is large: %d changed lines", lines), nil)
	case lines > lookLines:
		add(NeedLook, fmt.Sprintf("It has %d changed lines", lines), nil)
	}
	byArea(NeedLook, "It changes what the project depends on", depends)
	byArea(NeedLook, "It changes what agents are told", agent)
	byArea(NeedLook, "The changed lines deal with money", moneyCode)
	byArea(NeedLook, "The changed lines deal with access or secrets", accessCode)
	byArea(NeedLook, "The changed lines delete data or change a table", drops)
	byArea(NeedLook, "It looks like temporary or mock code outside the tests", temp)
	byArea(NeedLook, "The quick review did not read all of these files", in.Unread)
	byArea(NeedLook, "These changes cannot be read as text", blind)
	if in.Main != "" && c.Base != "" && c.Base != in.Main {
		add(NeedLook, fmt.Sprintf("It goes into %s, not into %s", clean(c.Base, 100), in.Main), nil)
	}

	var untested []string
	out.Tests, untested = match(code, in.Jobs)
	byArea(NeedLook, "No check runs tests for these files", untested)
	return out
}

type scanned struct {
	added, removed                     int
	deleted, skips                     bool
	money, access, temp, drops, inside bool
}

// scan reads the changed lines of one file's patch.
func scan(patch string) scanned {
	var s scanned
	for line := range strings.SplitSeq(patch, "\n") {
		if strings.HasPrefix(line, "@@") {
			s.inside = true
			continue
		}
		if !s.inside {
			s.deleted = s.deleted || line == "+++ /dev/null"
			continue
		}
		if line == "" || line[0] != '+' && line[0] != '-' {
			continue
		}
		text := line[1:]
		if line[0] == '+' {
			s.added++
			s.skips = s.skips || skipTest.MatchString(text)
			s.temp = s.temp || hasWord(text, tempInCode)
		} else {
			s.removed++
		}
		s.money = s.money || hasWord(text, moneyInCode)
		s.access = s.access || hasWord(text, accessInCode)
		s.drops = s.drops || dropData.MatchString(text)
	}
	return s
}

// Reasons is all that the look at a commit has against merging it unread. What the
// checks say is not in it, because that changes while the commit stays the same.
func (r Record) Reasons() []Reason {
	out := r.Rules.clone().Reasons
	for _, f := range r.Review.Findings {
		need, text := NeedLook, "The quick review found something to check"
		if f.Severity == High {
			need, text = NeedFull, "The quick review found a serious problem"
		}
		if !slices.ContainsFunc(out, func(o Reason) bool { return o.Text == text }) {
			out = append(out, Reason{Need: need, Text: text})
		}
	}
	switch {
	case r.Review.DeepReview:
		out = append(out, Reason{Need: NeedFull, Text: cmp.Or(r.Review.DeepReason, "A mistake here would be costly and hard to see")})
	case r.Review.Person == NeedFull:
		out = append(out, Reason{Need: NeedFull, Text: cmp.Or(r.Review.PersonReason, "The quick review wants a person to read it")})
	case r.Review.Person != NeedNone:
		out = append(out, Reason{Need: NeedLook, Text: cmp.Or(r.Review.PersonReason, "The quick review is not sure that it is safe")})
	}
	return SortReasons(out)
}

// SortReasons puts the strictest first, and returns the same slice.
func SortReasons(list []Reason) []Reason {
	slices.SortStableFunc(list, func(a, b Reason) int {
		switch {
		case a.Need == b.Need:
			return 0
		case a.Need == NeedFull:
			return -1
		default:
			return 1
		}
	})
	return list
}
