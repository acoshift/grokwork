package web

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/acoshift/grokwork/internal/agentauth"
	"github.com/acoshift/grokwork/internal/agentmcp"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/usermcp"
)

// projectAgentFixture turns every feature on, adds a second project member-1 can
// also open, and maps capabilities so each actor's grants are explicit:
// member-1 is an approver (no merge), allow-user an admin, viewer-1 an operator.
func projectAgentFixture(t *testing.T) *authFixture {
	t.Helper()
	f := newAuthFixture(t, func(cfg *config.Config) {
		cfg.WebAuth.Features = config.WebAuthFeatures{
			GitHubWrites: true, Merge: true, StartSessions: true, PRReviews: true, Deploy: true, Storage: true, ProjectAgent: true,
		}
		cfg.WebAuth.MemberDiscordIDs = []string{"member-1", "allow-user"}
		pc := cfg.Projects["proj"]
		pc.GitHub = &config.ProjectGitHubConfig{Repos: []config.GitHubRepoRef{{Owner: "acme", Repo: "app"}}}
		pc.CapabilityByUser = map[string]string{"member-1": "approver", "allow-user": "admin", "viewer-1": "operator"}
		cfg.Projects["proj"] = pc
		cfg.Projects["other"] = config.ProjectConfig{Path: pc.Path, AllowedUserIDs: []string{"member-1"}}
	})
	var ran []string
	f.srv.ghRunner = func(_ context.Context, _, name string, args ...string) ([]byte, error) {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return []byte("{}"), nil
	}
	t.Cleanup(func() {
		for _, cmd := range ran {
			if strings.Contains(cmd, "merge") || strings.Contains(cmd, "close") || strings.Contains(cmd, "comment") {
				t.Errorf("a refused call still reached gh: %s", cmd)
			}
		}
	})
	for id, e := range map[string]sessionstore.Entry{
		"w_here":   {Project: "proj", OwnerID: "member-1", Goal: "Fix login", Mode: "case", Phase: sessionstore.PhaseIntake, CaseKey: "PROJ-1"},
		"w_other":  {Project: "other", OwnerID: "member-1", Goal: "Fix upload", Mode: "case", Phase: sessionstore.PhaseIntake, CaseKey: "OTHER-1"},
		"w_mine":   {Project: "proj", OwnerID: "member-1", SessionKind: sessionstore.SessionKindProjectAgent},
		"w_theirs": {Project: "proj", OwnerID: "allow-user", SessionKind: sessionstore.SessionKindProjectAgent},
	} {
		if err := f.srv.sessions.Set(id, e); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func chatCred(actor string) agentauth.Cred {
	return agentauth.Cred{ThreadID: "w_mine", Project: "proj", ActorID: actor, Caps: agentauth.Caps{ProjectAgent: true}}
}

func toolNames(t *testing.T, srv *Server, cred agentauth.Cred) []string {
	t.Helper()
	defs, err := srv.ProjectAgentTools(cred)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range defs {
		names = append(names, d.Name)
		props, _ := d.InputSchema["properties"].(map[string]any)
		req, _ := d.InputSchema["required"].([]string)
		if _, ok := props["project"]; ok || slices.Contains(req, "project") {
			t.Errorf("%s still offers a project argument", d.Name)
		}
	}
	return names
}

func TestProjectAgentCatalogFollowsRoleAndCapability(t *testing.T) {
	f := projectAgentFixture(t)
	for name := range projectAgentTools {
		if _, ok := userMCPKnownTool(name); !ok {
			t.Errorf("%s is not a user MCP tool", name)
		}
	}
	never := []string{
		usermcp.ToolPRGitHubReview, usermcp.ToolPRTeamReview, usermcp.ToolCommitsCherryPick, usermcp.ToolCommitRevert, usermcp.ToolActionsDispatch,
		usermcp.ToolSessionReset, usermcp.ToolSessionClaim, usermcp.ToolPRAsk, usermcp.ToolFilesUpload, usermcp.ToolFilesDelete,
		usermcp.ToolConfigGet, usermcp.ToolConfigProjectMembersAdd, usermcp.ToolAPITokensMint, usermcp.ToolWorktreesPrune,
		usermcp.ToolProjectAgentSend,
	}
	for _, tt := range []struct {
		actor     string
		has, lack []string
	}{
		{"allow-user", []string{usermcp.ToolPRMerge, usermcp.ToolPRClose, usermcp.ToolSessionStart, usermcp.ToolDeployTrigger}, nil},
		{"member-1", []string{usermcp.ToolPRClose, usermcp.ToolSessionStart}, []string{usermcp.ToolPRMerge}},
		{"viewer-1", []string{usermcp.ToolSessionsList, usermcp.ToolPRGet}, []string{usermcp.ToolPRMerge, usermcp.ToolPRClose, usermcp.ToolSessionStart, usermcp.ToolDeployTrigger}},
		{"admin-1", nil, nil},
	} {
		names := toolNames(t, f.srv, chatCred(tt.actor))
		for _, n := range tt.has {
			if !slices.Contains(names, n) {
				t.Errorf("%s: missing %s", tt.actor, n)
			}
		}
		for _, n := range slices.Concat(tt.lack, never) {
			if slices.Contains(names, n) {
				t.Errorf("%s: offered %s", tt.actor, n)
			}
		}
	}
}

func TestProjectAgentCallBoundary(t *testing.T) {
	f := projectAgentFixture(t)
	call := func(actor, name string, args map[string]any) error {
		_, err := f.srv.ProjectAgentCall(t.Context(), chatCred(actor), name, args)
		return err
	}
	pr := map[string]any{"owner": "acme", "repo": "app", "number": float64(9)}
	for _, tt := range []struct {
		name, actor, tool string
		args              map[string]any
		want              string // "" means allowed
	}{
		{"own session", "member-1", usermcp.ToolSessionGet, map[string]any{"sessionId": "w_here"}, ""},
		{"case by key", "member-1", usermcp.ToolCaseGet, map[string]any{"key": "PROJ-1"}, ""},
		{"list", "member-1", usermcp.ToolSessionsList, nil, ""},

		{"session in another project the person can open", "member-1", usermcp.ToolSessionGet, map[string]any{"sessionId": "w_other"}, "not found"},
		{"continue in another project", "member-1", usermcp.ToolSessionContinue, map[string]any{"sessionId": "w_other", "prompt": "x"}, "not found"},
		{"thread in another project", "member-1", usermcp.ToolPRAddressCI, map[string]any{"owner": "acme", "repo": "app", "number": float64(9), "threadId": "w_other"}, "not found"},
		{"case key of another project", "member-1", usermcp.ToolCaseGet, map[string]any{"key": "other-1"}, "not found"},
		{"search opening another project's case", "member-1", usermcp.ToolSearch, map[string]any{"q": "OTHER-1"}, "not found"},
		{"another project by name", "member-1", usermcp.ToolIssuesList, map[string]any{"project": "other"}, `works on project "proj" only`},

		{"another person's chat", "member-1", usermcp.ToolSessionGet, map[string]any{"sessionId": "w_theirs"}, "not found"},
		{"its own chat", "member-1", usermcp.ToolSessionContinue, map[string]any{"sessionId": "w_mine", "prompt": "x"}, "not found"},

		{"tool the agent never has", "allow-user", usermcp.ToolPRGitHubReview, map[string]any{"owner": "acme", "repo": "app", "number": float64(9), "verdict": "approve"}, "has no tool"},
		{"config even for a web admin", "admin-1", usermcp.ToolConfigGet, nil, "has no tool"},
		{"tool that does not exist", "member-1", "run_shell", nil, "has no tool"},

		{"merge without the capability", "member-1", usermcp.ToolPRMerge, pr, "merge capability"},
		{"close with a role for questions", "viewer-1", usermcp.ToolPRClose, pr, "is for questions"},
		{"start with a role for questions", "viewer-1", usermcp.ToolSessionStart, map[string]any{"prompt": "x"}, "is for questions"},
		{"nobody", "", usermcp.ToolSessionsList, nil, "forbidden"},
		{"someone with no access", "stranger", usermcp.ToolSessionsList, nil, "forbidden"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := call(tt.actor, tt.tool, tt.args)
			switch {
			case tt.want == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
				t.Fatalf("err=%v, want %q", err, tt.want)
			}
		})
	}
	for _, want := range []string{`"source":"project-agent"`, `"reason":"capability"`, `"reason":"scope"`, `"reason":"other_project"`, `"reason":"not_offered"`} {
		if !auditContains(t, f.srv, want) {
			t.Errorf("no audit row with %s", want)
		}
	}
}

// Access is read on every call, so taking it away stops a turn already running.
func TestProjectAgentLosesAccessMidTurn(t *testing.T) {
	f := projectAgentFixture(t)
	list := func() error {
		_, err := f.srv.ProjectAgentCall(t.Context(), chatCred("member-1"), usermcp.ToolSessionsList, nil)
		return err
	}
	if err := list(); err != nil {
		t.Fatal(err)
	}
	pc := f.cfg.Projects["proj"]
	members := pc.AllowedUserIDs
	pc.AllowedUserIDs = []string{"allow-user"}
	f.cfg.Projects["proj"] = pc
	if err := list(); err == nil {
		t.Fatal("a removed member kept the agent's tools")
	}
	pc.AllowedUserIDs = members
	f.cfg.Projects["proj"] = pc
	f.cfg.WebAuth.Features.ProjectAgent = false
	if err := list(); err == nil {
		t.Fatal("the tools outlived the feature flag")
	}
}

// The whole way a chat reaches a tool: token, socket, host. An ordinary run's
// token must keep its own catalog and never get the person's tools.
func TestProjectAgentToolsOverTheBridge(t *testing.T) {
	f := projectAgentFixture(t)
	svc := f.srv.bot.AgentAPI()
	if svc == nil {
		t.Fatal("no agent plane")
	}
	mint := func(caps agentauth.Caps) string {
		t.Helper()
		tok, _, err := svc.Auth.Mint("w_mine", "proj", "member-1", "", caps, 0)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	chat, run := mint(agentauth.Caps{ProjectAgent: true}), mint(agentauth.DefaultInvestigateCaps())
	serve := func(host agentmcp.ProjectAgentHost) string {
		t.Helper()
		br := &agentmcp.Bridge{Service: svc, ProjectAgent: host}
		sock := agentmcp.ShortUnixPath(filepath.Join(t.TempDir(), "a.sock"))
		if err := br.ListenUnix(sock); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = br.Shutdown(context.Background()) })
		return sock
	}
	has := func(sock, tok, tool string) bool {
		t.Helper()
		defs, err := agentmcp.ClientListTools(t.Context(), sock, tok)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(defs, func(d agentmcp.ToolDef) bool { return d.Name == tool })
	}

	sock := serve(f.srv)
	if !has(sock, chat, usermcp.ToolSessionStart) || has(sock, chat, agentmcp.ToolSessionDone) {
		t.Fatal("the chat got the wrong catalog")
	}
	if has(sock, run, usermcp.ToolSessionStart) || !has(sock, run, agentmcp.ToolPRsList) {
		t.Fatal("an ordinary run got the wrong catalog")
	}
	out, err := agentmcp.ClientCall(t.Context(), sock, chat, usermcp.ToolSessionGet, map[string]any{"sessionId": "w_here"})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := out.(map[string]any); got["goal"] != "Fix login" {
		t.Fatalf("session_get=%v", out)
	}
	if _, err := agentmcp.ClientCall(t.Context(), sock, run, usermcp.ToolSessionsList, nil); err == nil {
		t.Fatal("an ordinary run called one of the person's tools")
	}
	if _, err := agentmcp.ClientCall(t.Context(), serve(nil), chat, usermcp.ToolSessionsList, nil); err == nil {
		t.Fatal("a chat with no host must be refused")
	}
}

// A report turn is one nobody asked for. It must not be able to start work, which
// would end and wake it again.
func TestProjectAgentReportTurnOnlyReads(t *testing.T) {
	f := projectAgentFixture(t)
	cred := chatCred("allow-user")
	cred.Caps.ProjectAgentReadOnly = true
	names := toolNames(t, f.srv, cred)
	if !slices.Contains(names, usermcp.ToolSessionGet) || !slices.Contains(names, usermcp.ToolPRGet) {
		t.Errorf("a report cannot read: %v", names)
	}
	for name, need := range projectAgentTools {
		if need == readsOnly {
			if projectAgentStarts[name] {
				t.Errorf("%s starts work but is marked read-only", name)
			}
			continue
		}
		if slices.Contains(names, name) {
			t.Errorf("offered %s", name)
		}
		if _, err := f.srv.ProjectAgentCall(t.Context(), cred, name, nil); err == nil || !strings.Contains(err.Error(), "only reports") {
			t.Errorf("%s: err=%v", name, err)
		}
	}
}

// A tool that starts sessions for a chat has to be one the chat is offered.
func TestProjectAgentStartsAreOffered(t *testing.T) {
	for name := range projectAgentStarts {
		if _, ok := projectAgentTools[name]; !ok {
			t.Errorf("%s starts tasks but is not offered", name)
		}
	}
}
