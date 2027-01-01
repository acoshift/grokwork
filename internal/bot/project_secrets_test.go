package bot

import (
	"bytes"
	"encoding/base64"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/inbox"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

const testSecret = "db-super-secret-value"

// secretBot runs a claude that does what script says. Each run writes its prompt and
// whether it has the secret to dir.
func secretBot(t *testing.T, script string) (b *Bot, dir string) {
	t.Helper()
	setGitIdentity(t)
	t.Setenv("TEST_DB_URL", "") // whoever runs this test can have one
	b, _ = mergeSessionBot(t)
	dir = t.TempDir()
	bin := filepath.Join(dir, "claude")
	body := `#!/bin/sh
cat >> "` + dir + `/prompts"
echo "got=${TEST_DB_URL:-none}" >> "` + dir + `/env"
echo '{"type":"system","subtype":"init","session_id":"s1"}'
` + script + `
echo '{"type":"result","subtype":"success","session_id":"s1","result":"done","num_turns":1}'
`
	if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	b.cfg.ClaudeBin, b.cfg.Model = bin, "claude-opus-5-high"
	if err := b.cfg.SetProjectSecret("app", "TEST_DB_URL", testSecret); err != nil {
		t.Fatal(err)
	}
	return b, dir
}

func webTask(t *testing.T, b *Bot, mode string) string {
	t.Helper()
	res, err := b.StartWebTask(StartWebTaskOpts{Project: "app", Prompt: "run the tests", Mode: mode, Actor: Actor{ID: "u1", DisplayName: "Alice"}})
	if err != nil {
		t.Fatal(err)
	}
	WaitIdleForTest(b, 15*time.Second)
	return res.ThreadID
}

// The agent prints the secret in its text, its thoughts, a command, its errors, and a
// file it hands out. It may be in no file that grokwork writes, and not in its log.
func TestSecretOfAnAgentStaysWithTheAgent(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	b, dir := secretBot(t, `
echo "dsn $TEST_DB_URL" > report.txt
echo "fine" > clean.txt
echo "stderr $TEST_DB_URL" >&2
printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"db-super-secret-value?"}}}'
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"psql db-super-secret-value"}}]}}'
printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"The DSN is db-super-sec"}}}'
printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"ret-value.\n\nARTIFACT:\nreport.txt\nclean.txt\n"}}}'`)
	id := webTask(t, b, ModeFix)
	if got := readChatFile(t, dir, "env"); got != "got="+testSecret+"\n" {
		t.Fatalf("the agent has %q", got)
	}
	prompt := readChatFile(t, dir, "prompts")
	if !strings.Contains(prompt, "environment variables: TEST_DB_URL.") || strings.Contains(prompt, testSecret) {
		t.Fatalf("prompt:\n%s", prompt)
	}
	th, err := b.history.Get(id)
	if err != nil || len(th.Turns) != 1 || !strings.Contains(th.Turns[0].Response, "The DSN is ••••.") {
		t.Fatalf("turns=%+v err=%v", th.Turns, err)
	}
	if arts := th.Turns[0].Artifacts; len(arts) != 1 || arts[0].Name != "clean.txt" {
		t.Fatalf("files=%+v", arts)
	}
	if strings.Contains(logged.String(), testSecret) {
		t.Fatalf("log:\n%s", logged.String())
	}
	if err := filepath.WalkDir(b.cfg.DataDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if d != nil && d.Name() == "worktrees" {
				return filepath.SkipDir // the agent's own files
			}
			return err
		}
		raw, err := os.ReadFile(p)
		if bytes.Contains(raw, []byte(testSecret)) {
			t.Errorf("%s has the secret", p)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// Every kind of run is here. One that is missing fails below.
func TestWhoGetsSecrets(t *testing.T) {
	b, _ := secretBot(t, "")
	proj := projectRef{Name: "app"}
	proj.Cwd, _ = b.cfg.ProjectPath("app")
	all := config.Capabilities{StartSessions: true, GithubWrites: true, FileEscalation: true, SafeOps: true}
	gets := map[string]bool{
		ModeFix: true, ModeInvestigate: false, ModeExplain: false, ModePlan: false, ModeOperate: false, ModeCase: true, ModeChat: false,
	}
	for _, mode := range modesInSource(t) {
		want, ok := gets[mode]
		if !ok {
			t.Errorf("mode %q is new: say here whether it gets the secrets", mode)
		}
		if mode == ModeChat {
			continue // it has a policy of its own, and a session kind that is below
		}
		for _, ship := range []string{sessionstore.ShipModePR, sessionstore.ShipModeDirect} {
			pol := BuildRunPolicy(PolicyInput{SessionMode: mode, RequestedMode: mode, SessionPhase: sessionstore.PhaseFixing, ShipMode: ship, Caps: all, ConfigYolo: true})
			if got := len(b.secretsForRun(t.Context(), proj, "w_x", pol).names) > 0; got != want {
				t.Errorf("mode %q, %s: %v, want %v", mode, ship, got, want)
			}
		}
	}
	fix := BuildRunPolicy(PolicyInput{RequestedMode: ModeFix, ShipMode: sessionstore.ShipModePR, Caps: all})
	operator := BuildRunPolicy(PolicyInput{RequestedMode: ModeFix, ShipMode: sessionstore.ShipModePR, Caps: config.Capabilities{StartSessions: true}})
	for name, tc := range map[string]struct {
		entry sessionstore.Entry
		pol   RunPolicy
		want  bool
	}{
		"a session":                           {sessionstore.Entry{}, fix, true},
		"of a schedule":                       {sessionstore.Entry{ScheduleID: "s"}, fix, true},
		"somebody who may not ship":           {sessionstore.Entry{}, operator, false},
		"a review of a pull request":          {sessionstore.Entry{SessionKind: sessionstore.SessionKindPRReview}, fix, false},
		"a question on a pull request":        {sessionstore.Entry{SessionKind: sessionstore.SessionKindPRAsk, AskPRKey: "o/r#1"}, fix, false},
		"a chat with the project agent":       {sessionstore.Entry{SessionKind: sessionstore.SessionKindProjectAgent}, fix, false},
		"a review of a commit":                {sessionstore.Entry{NoSecrets: true}, fix, false},
		"an imported pull request, no branch": {sessionstore.Entry{SessionKind: sessionstore.SessionKindImportedPR, PRs: []sessionstore.TrackedPR{{Number: 1, State: "OPEN"}}}, fix, false},
	} {
		tc.entry.Project = "app"
		if err := b.sessions.Set("w_y", sessionstore.Entry{Project: "app"}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := b.sessions.Patch("w_y", func(e *sessionstore.Entry) { *e = tc.entry }); err != nil {
			t.Fatal(err)
		}
		if got := len(b.secretsForRun(t.Context(), proj, "w_y", tc.pol).names) > 0; got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
	if names := b.secretsForRun(t.Context(), projectRef{Name: "else"}, "w_x", fix).names; len(names) != 0 {
		t.Errorf("another project gets %q", names)
	}
}

// modesInSource reads the constants Mode… of this package.
func modesInSource(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, name := range files {
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, spec := range g.Specs {
				v := spec.(*ast.ValueSpec)
				if !strings.HasPrefix(v.Names[0].Name, "Mode") || len(v.Values) != 1 {
					continue
				}
				if lit, ok := v.Values[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					out = append(out, strings.Trim(lit.Value, `"`))
				}
			}
		}
	}
	if len(out) < 7 {
		t.Fatalf("found only %q", out)
	}
	return out
}

// An agent without the secrets can still find a value in a file.
func TestSecretIsMaskedInRunsThatDoNotGetIt(t *testing.T) {
	b, dir := secretBot(t, `printf '%s\n' '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"found db-super-secret-value"}}}'`)
	id := webTask(t, b, ModeInvestigate)
	th, err := b.history.Get(id)
	if err != nil || len(th.Turns) != 1 || th.Turns[0].Response != "found ••••" || readChatFile(t, dir, "env") != "got=none\n" {
		t.Fatalf("turns=%+v err=%v", th.Turns, err)
	}
	if p := readChatFile(t, dir, "prompts"); strings.Contains(p, "TEST_DB_URL") {
		t.Fatal("it was told of a secret that it does not have")
	}
}

func TestReviewOfACommitGetsNoSecrets(t *testing.T) {
	b, dir := secretBot(t, "")
	res, err := b.StartCommitReview(CommitReviewOpts{Project: "app", Owner: "o", Repo: "r", SHA: strings.Repeat("a", 40), Actor: Actor{ID: "u1"}})
	if err != nil {
		t.Fatal(err)
	}
	WaitIdleForTest(b, 15*time.Second)
	if _, err := b.StartContinue(ContinueOpts{ThreadID: res.ThreadID, Prompt: "go on", Actor: Actor{ID: "u1"}}); err != nil {
		t.Fatal(err)
	}
	WaitIdleForTest(b, 15*time.Second)
	if got := readChatFile(t, dir, "env"); got != "got=none\ngot=none\n" {
		t.Fatalf("env=%q", got)
	}
}

func TestSessionWithCodeFromAForkGetsNoSecrets(t *testing.T) {
	b, push, track := checksBot(t)
	if err := b.cfg.SetProjectSecret("app", "TEST_DB_URL", testSecret); err != nil {
		t.Fatal(err)
	}
	proj := projectRef{Name: "app"}
	proj.Cwd, _ = b.cfg.ProjectPath("app")
	sha := push("ours", map[string]string{"a": "1"})
	if err := gitworktree.FetchOrigin(t.Context(), proj.Cwd); err != nil {
		t.Fatal(err)
	}
	track(1, "ours", sha)
	track(2, "theirs", sha)
	fix := RunPolicy{AllowPR: true}
	gets := func(id string) bool { return len(b.secretsForRun(t.Context(), proj, id, fix).names) > 0 }
	if !gets("w_ours") || gets("w_theirs") {
		t.Fatalf("ours=%v theirs=%v", gets("w_ours"), gets("w_theirs"))
	}
	state := func(id, state, branch string) {
		t.Helper()
		if _, _, err := b.sessions.Patch(id, func(e *sessionstore.Entry) { e.PRs[0].State, e.PRs[0].HeadRef = state, branch }); err != nil {
			t.Fatal(err)
		}
	}
	state("w_theirs", "CLOSED", "theirs")
	if gets("w_theirs") {
		t.Fatal("a closed pull request from a fork: its code is still in the worktree")
	}
	state("w_ours", "CLOSED", gitworktree.BranchNameForUnit("w_ours")) // GitHub deleted the branch
	if !gets("w_ours") {
		t.Fatal("its own closed pull request counts as a fork")
	}
	state("w_theirs", "MERGED", "theirs")
	if !gets("w_theirs") {
		t.Fatal("merged code is the project's own")
	}
}

func TestSecretInACommitIsToldOnce(t *testing.T) {
	b, dir := secretBot(t, `
if [ ! -e "$PWD/a_test.go" ]; then
  echo "dsn := \"$TEST_DB_URL\"" > a_test.go; git add .; git commit -qm "tests"
  git rm -q a_test.go; git commit -qm "take it out"; echo ok > a_test.go; git add .; git commit -qm "again"
fi >/dev/null`)
	id := webTask(t, b, ModeFix)
	e, _ := b.sessions.Get(id)
	if len(e.SecretFinds) != 1 || e.SecretFinds[0].Name != "TEST_DB_URL" || e.SecretFinds[0].File != "a_test.go" || len(b.SecretFindsNow(e)) != 1 {
		t.Fatalf("finds=%+v", e.SecretFinds)
	}
	notices := func() (n int) {
		items, err := b.Inbox().List("u1")
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range items {
			if x.Kind == inbox.KindSecretFound {
				n++
				if strings.Contains(x.Subject+x.Body, testSecret) || !strings.Contains(x.Body, "TEST_DB_URL in a_test.go") {
					t.Fatalf("notice=%+v", x)
				}
			}
		}
		return n
	}
	if n := notices(); n != 1 {
		t.Fatalf("%d notices", n)
	}
	first := e.SecretFinds[0].At
	if _, err := b.StartContinue(ContinueOpts{ThreadID: id, Prompt: "go on", Actor: Actor{ID: "u1"}}); err != nil {
		t.Fatal(err)
	}
	WaitIdleForTest(b, 15*time.Second)
	if e, _ = b.sessions.Get(id); notices() != 1 || len(e.SecretFinds) != 1 || !e.SecretFinds[0].At.Equal(first) {
		t.Fatalf("told again, or forgotten: %d %+v", notices(), e.SecretFinds)
	}
	// With a new value the old one is worth nothing.
	s := b.cfg.ProjectSecrets("app")
	if err := b.cfg.SetProjectSecret("app", "TEST_DB_URL", "another-value-now"); err != nil {
		t.Fatal(err)
	}
	pc := b.cfg.Projects["app"]
	x := pc.Secrets.Items["TEST_DB_URL"]
	x.ChangedAt = s.Items["TEST_DB_URL"].ChangedAt.Add(time.Hour)
	pc.Secrets.Items["TEST_DB_URL"] = x
	if got := b.SecretFindsNow(e); len(got) != 0 {
		t.Fatalf("finds=%+v", got)
	}
	if raw := readChatFile(t, dir, "env"); strings.Count(raw, testSecret) != 2 {
		t.Fatalf("env=%q", raw)
	}
}

func TestDirectShipHoldsASecretBack(t *testing.T) {
	b, _, _ := checksBot(t)
	setGitIdentity(t)
	if err := b.cfg.SetProjectSecret("app", "TEST_DB_URL", testSecret); err != nil {
		t.Fatal(err)
	}
	cwd, ship := directSession(t, b, map[string]string{"db_test.go": "dsn := `" + testSecret + "`\n"})
	head := strings.TrimSpace(gitOut(t, cwd, "rev-parse", "HEAD"))
	if ship(false) || onMain(t, b, head) {
		t.Fatal("it was pushed")
	}
	e, _ := b.sessions.Get("w_d")
	if !strings.Contains(e.ShipBlocked, "TEST_DB_URL in db_test.go") || strings.Contains(e.ShipBlocked, testSecret) {
		t.Fatalf("reason=%q", e.ShipBlocked)
	}
	// Taken out in a later commit, it is still in the older one.
	commitAll(t, cwd, map[string]string{"db_test.go": "dsn := os.Getenv(`TEST_DB_URL`)\n"})
	if ship(false) {
		t.Fatal("the older commit was pushed")
	}
	runGit(t, cwd, "reset", "-q", "--soft", "HEAD~2")
	runGit(t, cwd, "commit", "-qm", "tests")
	if !ship(false) {
		e, _ := b.sessions.Get("w_d")
		t.Fatalf("not shipped: %q", e.ShipBlocked)
	}
}

func TestChecksGetTheSecretsOfTheProject(t *testing.T) {
	b, push, track := checksBot(t)
	if err := b.cfg.SetProjectSecret("app", "TEST_DB_URL", testSecret); err != nil {
		t.Fatal(err)
	}
	push("main", map[string]string{checks.Path: "version: 1\nchecks:\n  db: {run: 'test \"$TEST_DB_URL\" = " + testSecret + "; echo \"$TEST_DB_URL\"'}\n"})
	track(1, "feature", push("feature", map[string]string{"a": "1"}))
	b.startPRChecks(time.Now())
	r := checksOf(t, b, 1)
	if r.Status != checks.Passed || r.SecretsRev != 1 {
		t.Fatalf("run=%+v", r)
	}
	if text, _, err := b.prChecks.Store().ReadLog(r.ID, "db", 1000); err != nil || string(text) != "••••\n" {
		t.Fatalf("log=%q %v", text, err)
	}
}

// What an agent writes through grokwork's tools is read by others.
func TestToolsOfAnAgentMaskSecrets(t *testing.T) {
	b, _ := secretBot(t, "")
	if err := b.ensureAgentPlaneForTest(); err != nil {
		t.Fatal(err)
	}
	id := webTask(t, b, ModeFix)
	tok, _, err := b.agent.Auth.Mint(id, "app", "u1", "", agentauth.Caps{SessionFiles: true, StorageWrite: true, StorageRead: true}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	args := b.agent.API.MaskArgs(tok, map[string]any{"body": "the DSN: " + testSecret, "list": []any{testSecret}, "n": 1.0})
	if args["body"] != "the DSN: ••••" || args["list"].([]any)[0] != "••••" || args["n"] != 1.0 {
		t.Fatalf("args=%v", args)
	}
	encoded := base64.StdEncoding.EncodeToString([]byte("dsn=" + testSecret))
	if _, err := b.agent.API.StoragePut(tok, "k", encoded, "", "base64"); err == nil || strings.Contains(err.Error(), testSecret) {
		t.Fatalf("storage: %v", err)
	}
	if _, err := b.agent.API.SessionSendFile(tok, "", "r.txt", encoded, "", "base64"); err == nil || !strings.Contains(err.Error(), "TEST_DB_URL") || strings.Contains(err.Error(), testSecret) {
		t.Fatalf("file: %v", err)
	}
	if _, err := b.agent.API.SessionSendFile(tok, "", "r.txt", "nothing here", "", ""); err != nil {
		t.Fatal(err)
	}
}

func TestNamesThatTheShellOfTheHostSets(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ENV", "")
	profile := "echo a greeting\nexport TEST_DB_URL=from-the-host\nexport SAME=grokwork-probe\n"
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	set, ok := namesSetByShell(t.Context(), "/bin/sh", []string{"OTHER", "SAME", "TEST_DB_URL"})
	if !ok || !slices.Equal(set, []string{"TEST_DB_URL"}) {
		t.Fatalf("set=%q ok=%v", set, ok)
	}
	if _, ok := namesSetByShell(t.Context(), filepath.Join(home, "missing"), []string{"A"}); ok {
		t.Fatal("no shell, and still an answer")
	}
}
