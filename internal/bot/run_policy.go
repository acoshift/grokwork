package bot

import (
	"strings"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/grokrun"
	"github.com/acoshift/grokwork/internal/identity"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// Session mode values (Wave 1).
const (
	ModeInvestigate = "investigate"
	ModeExplain     = "explain"
	ModeFix         = "fix"
	ModePlan        = "plan"
	// ModeOperate is an explicit start choice (deploy, Actions, cherry-pick, fast-forward, revert).
	// It is never a project default: ValidDefaultModes does not include it.
	ModeOperate = "operate"
	// ModeCase is Wave 3; recognized for freeform inherit if set later.
	ModeCase = "case"
)

// RunKind values recorded on history turns and journal snapshots.
const (
	RunKindFix         = "fix"
	RunKindInvestigate = "investigate"
	RunKindExplain     = "explain"
	RunKindPlan        = "plan"
	RunKindOperate     = "operate"
)

// RunPolicy is the bot-enforced gate set for one Grok child run (K2).
type RunPolicy struct {
	Mode                 string
	Phase                string
	RunKind              string
	AllowPR              bool
	AllowDirectShip      bool
	Yolo                 bool
	Tools                *string // nil unrestricted; non-nil → allowlist / tools-off
	DisallowedTools      string  // grok built-ins to remove from Tools
	NoSubagents          bool
	NoPlan               bool
	NoMemory             bool // never on claude: see grokrun.Options.NoMemory
	IncludeGHToken       bool
	PrefixKind           string // "remote" | "investigate" | "explain" | "plan" | "operate" | "review" | "chat" | "none"
	RefreshPR            bool
	PostCompletion       string // "eng" | "dossier" | "none"
	RefreshBrief         bool
	AllowUpload          bool
	AllowDirectIntegrate bool
	DirtyTreeWarn        bool
	Coerced              bool // StartSessions without GithubWrites coerced to investigate
	// InvestigateShell is true when the investigate allowlist includes host shell
	// (role-gated: FileEscalation, SafeOps, or CanShip — not operator). Used for
	// prompt contract, not CLI flags.
	InvestigateShell bool
	// Unattended is a run that no person asked for, such as one of a schedule.
	Unattended bool
	// FilesOnly runs also never get the tool servers of the operator's own settings.
	FilesOnly bool
}

// reviewRunPolicy is p for a session that reviews a pull request. It keeps the tools that
// the person's role has, and nothing that changes something: the run reads what other
// people wrote.
func reviewRunPolicy(p RunPolicy) RunPolicy {
	if p.PrefixKind == "none" {
		return p
	}
	p.PrefixKind = "review"
	p.AllowPR, p.AllowDirectShip, p.AllowDirectIntegrate, p.RefreshPR = false, false, false, false
	p.IncludeGHToken = false
	p.PostCompletion, p.RefreshBrief, p.AllowUpload = "none", false, false
	p.Coerced = false
	return p
}

// PolicyInput is the pure decision input for BuildRunPolicy.
type PolicyInput struct {
	SessionMode  string // Entry.Mode or empty
	SessionPhase string // Wave 3; empty in Wave 1
	ShipMode     string // sessionstore.ShipModePR | ShipModeDirect | ""
	Caps         config.Capabilities
	ConfigYolo   bool
	// RequestedMode from /start or freeform inherit; empty → session or fix default.
	RequestedMode string
	// RequestedRunKind optional explicit kind; empty derives from mode.
	RequestedRunKind string
	// ForceInvestigate forces investigate policy (e.g. /start investigate).
	ForceInvestigate bool
	// SafeTeamMode on project (affects nothing here; caps already resolved).
	InvestigateTools string // project override; empty → default read allowlist
	// FilesOnly takes the shell and the write tool from an investigation, whatever
	// Caps and InvestigateTools say (Entry.FilesOnly).
	FilesOnly bool
	// Agent is the coding CLI this run will use. Tool names are agent-specific
	// vocabulary, so the investigate allowlist depends on it.
	Agent grokrun.Agent
}

// DefaultInvestigateTools is the file-only Wave 1 allowlist (K21) for grok.
// Prefer grokrun.Agent.InvestigateTools; this constant is kept for older call sites.
const DefaultInvestigateTools = "read_file,grep,write_file"

// investigateTools picks the allowlist for an investigate run.
//
// Shell is role-gated (CanInvestigateShell): investigator+ (fileEscalation),
// builder-class (CanShip), or explicit SafeOps. Builtin operator stays file-only.
//
// The project override is written in one agent's tool vocabulary and only
// applies when shell is allowed (otherwise an override that listed Bash would
// re-open host shell for operators). Handing grok names to claude (or the reverse)
// would resolve to an allowlist of zero real tools, so an override only applies
// to the agent whose names it is written in; other agents get their own default.
func investigateTools(agent grokrun.Agent, override string, caps config.Capabilities) string {
	shell := caps.CanInvestigateShell()
	if !shell {
		return agent.InvestigateTools(false)
	}
	override = strings.TrimSpace(override)
	if override != "" && agent.Resolve() == grokrun.AgentGrok {
		return override
	}
	return agent.InvestigateTools(true)
}

// BuildRunPolicy is a pure function: mode × caps × ship → gates (testable without Discord).
func BuildRunPolicy(in PolicyInput) RunPolicy {
	mode := strings.TrimSpace(strings.ToLower(in.RequestedMode))
	if mode == "" {
		mode = strings.TrimSpace(strings.ToLower(in.SessionMode))
	}
	if in.ForceInvestigate {
		mode = ModeInvestigate
	}

	// D2: without GithubWrites cannot ship (never half-fix).
	// Keep Mode=case when already a case (K17); only drop to ModeInvestigate for non-case.
	coerced := false
	// An operate session that was asked to fix or plan stays operate. The
	// start path refuses that pair; this is the choke point a missed caller
	// cannot ship through.
	sessionMode := strings.TrimSpace(strings.ToLower(in.SessionMode))
	operateBelt := false
	if sessionMode == ModeOperate && (mode == ModeFix || mode == ModePlan) {
		mode = ModeOperate
		operateBelt = true
	}

	if !in.ForceInvestigate && mode != ModeInvestigate && mode != ModeExplain && mode != ModePlan && mode != ModeOperate && !in.Caps.GithubWrites {
		wantShip := mode == "" || mode == ModeFix || mode == ModeCase
		if wantShip {
			if mode == ModeCase {
				// Stay case; force non-ship phase for this policy decision.
				if !isCaseNonShipPhase(strings.TrimSpace(strings.ToLower(in.SessionPhase))) {
					in.SessionPhase = sessionstore.PhaseInvestigate
				}
				coerced = true
			} else {
				mode = ModeInvestigate
				coerced = true
			}
		}
	}

	rk := strings.TrimSpace(strings.ToLower(in.RequestedRunKind))
	if rk == "" {
		switch mode {
		case ModeInvestigate:
			rk = RunKindInvestigate
		case ModeExplain:
			rk = RunKindExplain
		case ModePlan:
			rk = RunKindPlan
		case ModeOperate:
			rk = RunKindOperate
		default:
			rk = RunKindFix
		}
	}
	if operateBelt && (rk == RunKindFix || rk == RunKindPlan || rk == "") {
		rk = RunKindOperate
	}

	phase := strings.TrimSpace(strings.ToLower(in.SessionPhase))

	// Case closed: PrefixKind none + investigate-grade gates (defense if a run still starts).
	if mode == ModeCase && phase == sessionstore.PhaseClosed {
		empty := ""
		return RunPolicy{
			Mode: ModeCase, Phase: phase, RunKind: rk,
			AllowPR: false, AllowDirectShip: false, AllowDirectIntegrate: false,
			Yolo: false, Tools: &empty, NoSubagents: true, IncludeGHToken: false,
			PrefixKind: "none", PostCompletion: "none",
			RefreshPR: false, RefreshBrief: false, AllowUpload: false,
			DirtyTreeWarn: false, Coerced: coerced,
		}
	}

	if mode == ModePlan {
		toolsCopy := in.Agent.InvestigateTools(false)
		return RunPolicy{
			Mode:                 ModePlan,
			Phase:                phase,
			RunKind:              RunKindPlan,
			AllowPR:              false,
			AllowDirectShip:      false,
			Yolo:                 false,
			Tools:                &toolsCopy,
			NoSubagents:          true,
			IncludeGHToken:       false,
			PrefixKind:           "plan",
			RefreshPR:            false,
			PostCompletion:       "none",
			RefreshBrief:         false,
			AllowUpload:          true,
			AllowDirectIntegrate: false,
			DirtyTreeWarn:        true,
			Coerced:              coerced,
		}
	}

	if mode == ModeOperate {
		// ExplainTools is file-only. A project investigateTools override is
		// grok vocabulary and can list a shell; operate must not apply it.
		toolsCopy := in.Agent.ExplainTools()
		return RunPolicy{
			Mode:                 ModeOperate,
			Phase:                phase,
			RunKind:              RunKindOperate,
			AllowPR:              false,
			AllowDirectShip:      false,
			Yolo:                 false,
			Tools:                &toolsCopy,
			NoSubagents:          true,
			IncludeGHToken:       false,
			PrefixKind:           "operate",
			RefreshPR:            false,
			PostCompletion:       "none",
			RefreshBrief:         false,
			AllowUpload:          true,
			AllowDirectIntegrate: false,
			DirtyTreeWarn:        true,
			Coerced:              coerced,
		}
	}

	// Explicit investigate/explain run kinds stay non-ship even on fixing/shipping cases.
	// Case non-ship phases + investigate/explain modes: non-shipping (K27).
	caseNonShip := mode == ModeCase && (isCaseNonShipPhase(phase) || rk == RunKindInvestigate || rk == RunKindExplain)
	if mode == ModeInvestigate || mode == ModeExplain || caseNonShip {
		if mode == ModeCase {
			// Keep Mode=case; phase stays; run kind investigate unless explicit explain
			if rk == RunKindFix || rk == "" {
				rk = RunKindInvestigate
			}
		}
		toolsCopy := investigateTools(in.Agent, in.InvestigateTools, in.Caps)
		if in.FilesOnly {
			toolsCopy = in.Agent.ExplainTools()
		}
		pol := RunPolicy{
			Mode:                 mode,
			Phase:                phase,
			RunKind:              rk,
			AllowPR:              false,
			AllowDirectShip:      false,
			Yolo:                 false,
			Tools:                &toolsCopy,
			NoSubagents:          true,
			IncludeGHToken:       false,
			PrefixKind:           "investigate",
			RefreshPR:            false,
			PostCompletion:       "dossier",
			RefreshBrief:         false,
			AllowUpload:          true,
			AllowDirectIntegrate: false,
			DirtyTreeWarn:        true,
			Coerced:              coerced,
			InvestigateShell:     toolsListHasShell(in.Agent, toolsCopy),
			FilesOnly:            in.FilesOnly,
		}
		if mode == ModeExplain || phase == sessionstore.PhaseAnswered {
			pol.PrefixKind = "explain"
			pol.PostCompletion = "none"
			explainTools := in.Agent.ExplainTools()
			pol.Tools = &explainTools
			pol.InvestigateShell = false
		}
		return pol
	}

	// Fix / empty mode / case fixing|shipping: ship-capable when GithubWrites.
	canWrite := in.Caps.GithubWrites
	// When SafeTeamMode off, ResolveCapabilities returns builder — CanShip true.
	// Explicit zero caps (denied) → treat as investigate fail-closed.
	if !canWrite && !in.Caps.StartSessions {
		return BuildRunPolicy(PolicyInput{
			SessionMode:      ModeInvestigate,
			ForceInvestigate: true,
			ConfigYolo:       in.ConfigYolo,
			Caps:             in.Caps,
			InvestigateTools: in.InvestigateTools,
			FilesOnly:        in.FilesOnly,
			ShipMode:         in.ShipMode,
			Agent:            in.Agent,
		})
	}

	// Case ship phases: Mode stays case (K17).
	shipMode := strings.TrimSpace(in.ShipMode)
	direct := shipMode == sessionstore.ShipModeDirect
	pol := RunPolicy{
		Mode:                 mode,
		Phase:                phase,
		RunKind:              rk,
		AllowPR:              canWrite && !direct,
		AllowDirectShip:      canWrite && direct,
		Yolo:                 in.ConfigYolo,
		Tools:                nil, // unrestricted
		NoSubagents:          false,
		IncludeGHToken:       canWrite,
		PrefixKind:           "remote",
		RefreshPR:            canWrite && !direct,
		PostCompletion:       "eng",
		RefreshBrief:         true,
		AllowUpload:          true,
		AllowDirectIntegrate: canWrite && direct,
		DirtyTreeWarn:        false,
		Coerced:              coerced,
	}
	// PR mode with writes: AllowPR true even if shipMode empty (legacy PR default).
	if canWrite && !direct {
		pol.AllowPR = true
		pol.AllowDirectShip = false
		pol.RefreshPR = true
		pol.AllowDirectIntegrate = false
		pol.IncludeGHToken = true
	}
	if canWrite && direct {
		pol.AllowPR = false
		pol.AllowDirectShip = true
		pol.RefreshPR = false
		pol.AllowDirectIntegrate = true
		pol.IncludeGHToken = true
	}
	return pol
}

func isCaseNonShipPhase(phase string) bool {
	switch strings.TrimSpace(strings.ToLower(phase)) {
	case "", sessionstore.PhaseIntake, sessionstore.PhaseInvestigate, sessionstore.PhaseAnswered, sessionstore.PhaseClosed:
		return true
	default:
		return false
	}
}

// EscalationPackage builds the fix-run preamble for escalated cases.
func EscalationPackage(e sessionstore.Entry) string {
	var b strings.Builder
	b.WriteString("ESCALATION PACKAGE (case → eng fix on the same branch/worktree):\n")
	if e.CustomerTitle != "" {
		b.WriteString("- Customer title: ")
		b.WriteString(e.CustomerTitle)
		b.WriteString("\n")
	}
	if e.Severity != "" {
		b.WriteString("- Severity: ")
		b.WriteString(e.Severity)
		b.WriteString("\n")
	}
	if e.CustomerRef != "" {
		b.WriteString("- Customer ref: ")
		b.WriteString(e.CustomerRef)
		b.WriteString("\n")
	}
	if e.Dossier != nil && e.Dossier.Summary != "" {
		b.WriteString("- Investigation summary: ")
		b.WriteString(e.Dossier.Summary)
		b.WriteString("\n")
	}
	if e.Dossier != nil && len(e.Dossier.NextActions) > 0 {
		b.WriteString("- Suggested next actions: ")
		b.WriteString(strings.Join(e.Dossier.NextActions, "; "))
		b.WriteString("\n")
	}
	if e.ReporterName != "" {
		b.WriteString("- Reporter: ")
		b.WriteString(e.ReporterName)
		b.WriteString("\n")
	}
	if e.DiscordURL != "" {
		b.WriteString("- Discord: ")
		b.WriteString(e.DiscordURL)
		b.WriteString("\n")
	}
	b.WriteString("- Convert this case to a code fix on the SAME branch/worktree; do not create a parallel investigation.\n")
	b.WriteString("- Mode stays case; do not abandon support context.\n\n")
	return b.String()
}

// toolsListHasShell reports whether the comma allowlist includes this agent's shell tool.
func toolsListHasShell(agent grokrun.Agent, tools string) bool {
	sh := agent.ShellInvestigateTool()
	if sh == "" || strings.TrimSpace(tools) == "" {
		return false
	}
	for part := range strings.SplitSeq(tools, ",") {
		if strings.TrimSpace(part) == sh {
			return true
		}
	}
	return false
}

// investigatePromptPrefix is the non-shipping contract (no PR, no direct ship).
// shell is true when the actor's role granted diagnostic host shell tools.
func investigatePromptPrefix(branch string, shell bool) string {
	lines := []string{
		"You are investigating code on a shared workflow unit (Discord thread and/or web session).",
		"Mode: INVESTIGATE — diagnosis only. Do NOT commit, push, open a pull request, or modify the remote.",
		"Do NOT run `gh pr create`, do NOT push to main/master, and do NOT merge or close a pull request.",
	}
	if shell {
		lines = append(lines,
			"Shell access is for INVESTIGATION ONLY (read/diagnose), not for fixing or changing systems.",
			"Allowed examples: read logs, status commands, psql/SQL SELECT (and other read-only queries), curl health endpoints, inspect processes, dig/nslookup.",
			"Forbidden with shell: INSERT/UPDATE/DELETE/DDL, migrations, restarting services, editing app source or config as a \"fix\", rm/mv of product data, anything that changes production state.",
			"If a write or mutate would help, describe it and stop — a human starts a fix run. Do not apply the change yourself.",
			"`gh` reads GitHub here and refuses everything that changes it. `git fetch` works and `git push` does not. That is on purpose: do not look for another login or a way around it.",
		)
	} else {
		lines = append(lines,
			"You have file tools (read, plus write for session deliverables only — do not edit application source as a fix). Prefer reading code and summarizing root cause.",
		)
	}
	lines = append(lines,
		"Explain findings in plain language.",
		"If you need a code change, say so and stop — a human will start a fix run.",
		"Do not claim the issue is fixed unless you only confirmed existing behavior.",
		"",
		"Filesystem scope: stay inside this unit's cwd/worktree and the project repo for code inspection.",
		"Do NOT scan the user's home directory or protected folders for secrets.",
	)
	lines = append(lines, artifactPromptLines(branch != "")...)
	if branch != "" {
		lines = append([]string{
			"Isolated git worktree for this workflow unit / thread.",
			"Branch: " + branch + " (do not push).",
			"",
		}, lines...)
	}
	return strings.Join(lines, "\n")
}

// explainPromptPrefix is customer-safe draft mode.
func explainPromptPrefix() string {
	return strings.Join([]string{
		"Mode: EXPLAIN — draft a customer-safe explanation only.",
		"You have file tools (read, grep, list). Use them to inspect the repo. Do not invent files you have not seen.",
		"No code changes, no commits, no PRs, no shell.",
		"End with a CUSTOMER_UPDATE: block of plain language (no file paths, no SHAs, no secrets).",
		"",
		"Filesystem scope: stay inside this unit's cwd/worktree and the project repo for code inspection.",
		"Do NOT scan the user's home directory or protected folders for secrets.",
	}, "\n")
}

// planPromptPrefix is the plan-mode contract: read the repo, write a plan, stop.
// The host files the GitHub issue; the agent must not run gh or edit files.
func planPromptPrefix(branch string) string {
	lines := []string{
		"You are planning work on a shared workflow unit (Discord thread and/or web session).",
		"Mode: PLAN — produce an implementation plan only. Do NOT implement, commit, push, open a pull request, or modify the remote.",
		"Do NOT create or edit GitHub issues yourself. The host files the issue from your PLAN_ISSUE block.",
		"Do NOT merge. Do NOT edit application source or config.",
		"You have file tools (read, plus write for a plan deliverable). Do not invent files you have not seen.",
		"",
		"If you are unsure about a product or design choice, emit a DECISION block and stop. Do not invent a choice. Do not emit PLAN_ISSUE or SESSION_DONE while questions are open.",
		"Format (examples indented so quoting this contract does not trigger the host):",
		"  DECISION:",
		"  id: q1",
		"  prompt: <one question>",
		"  options: A|B|Need more data",
		"",
		"Before you finish, load the `scrutinize` skill (`/scrutinize`) when available and review the plan against the real seams in this repo (packages, entry points, existing tests). If the skill is unavailable, still: (1) intent — is there a simpler approach; (2) trace the proposed flow against code you read; (3) verify claims and edge cases; (4) report findings with evidence.",
		"Only treat the plan as ready when the verdict is ship (or after you revised to reach ship).",
		"In your final reply include exactly one unindented line of the form SCRUTINIZE_VERDICT: followed by ship, fix-then-ship, rework, or reject — plus 2–5 lines of evidence. A bare LGTM does not count.",
		"",
		"Only after a ship verdict, emit an unindented PLAN_ISSUE block (the host files it; do not run gh):",
		"  PLAN_ISSUE:",
		"  title: <short title, no leading #>",
		"",
		"  <plan markdown: context, approach, risks>",
		"",
		"  ## Breakdown",
		"  <!-- grokwork:tasklist -->",
		"  - [ ] first implementable sub-task",
		"  - [ ] second sub-task",
		"",
		"Keep each Breakdown item one line, self-contained, implementable by one agent session. Typical size: 3–8 items.",
		"End with an unindented SESSION_DONE: only when the verdict is ship, PLAN_ISSUE is present, and you asked no DECISION questions.",
		"",
		"Filesystem scope: stay inside this unit's cwd/worktree and the project repo for code inspection.",
		"Do NOT scan the user's home directory or protected folders for secrets.",
	}
	lines = append(lines, artifactPromptLines(branch != "")...)
	if branch != "" {
		lines = append([]string{
			"Isolated git worktree for this workflow unit / thread.",
			"Branch: " + branch + " (do not push).",
			"",
		}, lines...)
	}
	return strings.Join(lines, "\n")
}

// operatePromptPrefix is the operations contract: no source edits, no PR.
// Mutations go through grokwork MCP. A CLI that cannot see those tools stops.
func operatePromptPrefix(branch string) string {
	lines := []string{
		"You are running an operation on a shared workflow unit (Discord thread and/or web session).",
		"Mode: OPERATE — do not edit source, commit, push, open a pull request, or merge.",
		"No shell. Do not improvise with git or gh.",
		"Operations go only through the grokwork MCP tools ops_catalog, ops_workflows, ops_log, ops_deploy, ops_dispatch, ops_cherry_pick, ops_fast_forward, and ops_revert.",
		"To move a branch to an exact commit, use ops_fast_forward even if the request spells out git commands. Pass expectFrom when the request names the current SHA.",
		"To revert a commit, use ops_revert once per commit, newest first. Take the sha from ops_log when the request names a subject. It may open a pull request itself: report the link and say a person must merge it.",
		"If those tools are not in your tool list, stop and say this CLI cannot run operations.",
		"Each tool uses the same gates as the web UI. A refusal is final.",
		"On a cherry-pick conflict, stop and report the conflict page. Do not resolve it by editing files.",
		"Before a production deploy or a cherry-pick, fast-forward, or revert onto a release branch, restate the exact target, then call the tool once.",
		"ops_deploy and ops_dispatch only start the work. Check the result with ops_deploy_get, or with ci_runs and ci_run_get, and use waitSeconds instead of asking again and again. If it is still going after about ten minutes, report that and give the link.",
		"Do not claim success unless the tool result says the operation completed.",
		"For a gated environment, pass expectSha from ops_catalog or ops_log. If the tool says the ref moved, stop and ask again. Do not deploy the new SHA.",
		"After a confirmed operation you may end with SESSION_DONE. Do not abandon unless asked.",
		"",
		"Filesystem scope: stay inside this unit's cwd/worktree and the project repo for code inspection.",
		"Do NOT scan the user's home directory or protected folders for secrets.",
	}
	lines = append(lines, artifactPromptLines(branch != "")...)
	if branch != "" {
		lines = append([]string{
			"Isolated git worktree for this workflow unit / thread.",
			"Branch: " + branch + " (do not push).",
			"",
		}, lines...)
	}
	return strings.Join(lines, "\n")
}

// AttributionInput is pure input for ship attribution (no I/O).
type AttributionInput struct {
	PrompterName string // Discord display / Actor.String()
	SessionID    string // optional Grok/session id

	// GitHubLogin and GitHubNumericID come from the actor's LINKED GitHub login
	// (identity.Store.GitHubFor) — a login that person proved by signing in with
	// it, never an admin's guess. Both empty means not linked, which produces no
	// trailer and no @login at all rather than a half-filled one.
	//
	// The numeric id is GitHub's immutable subject and is what makes the noreply
	// address survive a rename; the login is a cache, re-proved on every GITHUB
	// sign-in and expiring after identity.MaxHandleAge — signing in with Discord
	// says nothing about a GitHub name, and a renamed-then-re-registered name
	// would otherwise keep being mentioned in public history.
	GitHubLogin     string
	GitHubNumericID string

	// PrompterID and ThreadURL are accepted and DELIBERATELY never emitted.
	// Callers have both to hand, and ship text is public git history: a Discord
	// snowflake or a thread jump link in a commit trailer leaks the internal
	// workspace forever. Keeping them in the input type is what lets the tests
	// pass real values in and assert they never come out the other side.
	PrompterID string
	ThreadURL  string
}

// BuildAttributionBlock is the ship contract block: PR/commit footer + trailers.
// Host remains the pusher; this only instructs the model what text to include.
// Human-visible attribution uses display name + optional GitHub @login only —
// never Discord snowflakes or Discord thread jump links.
func BuildAttributionBlock(in AttributionInput) string {
	var b strings.Builder
	b.WriteString("\nAttribution (required when you ship — PR body footer and commit message trailers):\n")
	b.WriteString("The host bot still pushes and opens the PR; you must still record who asked.\n")
	b.WriteString("Do not put Discord user IDs or Discord thread URLs in the PR body or commit trailers.\n")

	// Human-readable summary for the model (no Discord id / thread link).
	if name := strings.TrimSpace(in.PrompterName); name != "" {
		b.WriteString("- Prompter: ")
		b.WriteString(name)
		b.WriteString("\n")
	}
	login := strings.TrimPrefix(strings.TrimSpace(in.GitHubLogin), "@")
	if login != "" {
		b.WriteString("- GitHub: @")
		b.WriteString(login)
		b.WriteString("\n")
	}
	if in.SessionID != "" {
		b.WriteString("- Session: ")
		b.WriteString(in.SessionID)
		b.WriteString("\n")
	}

	// Required copy-paste footer for PR body (and direct-ship commit messages).
	b.WriteString("\nAppend this exact footer block to the PR body (and to the commit message body for direct-to-primary ship):\n")
	b.WriteString("```\n")
	b.WriteString(AttributionPRFooterText(in))
	b.WriteString("```\n")

	// Commit trailers.
	trailers := AttributionCommitTrailers(in)
	if trailers != "" {
		b.WriteString("\nOn every commit that ships this work, include these git trailers (blank line before trailers):\n")
		b.WriteString("```\n")
		b.WriteString(trailers)
		b.WriteString("```\n")
	}
	if login != "" {
		name, email := AttributionAuthorFields(in)
		if name != "" && email != "" {
			b.WriteString("Optional: if you set git author for this commit, use name \"")
			b.WriteString(name)
			b.WriteString("\" and email \"")
			b.WriteString(email)
			b.WriteString("\" (committer may remain the host bot).\n")
		}
	}
	return b.String()
}

// AttributionPRFooterText is the durable PR-body / direct-ship message footer (no fences).
// Omits Discord snowflakes and Discord thread URLs.
func AttributionPRFooterText(in AttributionInput) string {
	var lines []string
	lines = append(lines, "---")
	lines = append(lines, "Requested via Grok Work")
	if name := strings.TrimSpace(in.PrompterName); name != "" {
		lines = append(lines, "Prompter: "+name)
	}
	login := strings.TrimPrefix(strings.TrimSpace(in.GitHubLogin), "@")
	if login != "" {
		lines = append(lines, "GitHub: @"+login)
	}
	if in.SessionID != "" {
		lines = append(lines, "Session: "+in.SessionID)
	}
	return strings.Join(lines, "\n") + "\n"
}

// AttributionCommitTrailers returns Co-authored-by (when linked) + Prompter name.
// No Discord id and no Discord thread URL.
func AttributionCommitTrailers(in AttributionInput) string {
	var lines []string
	login := strings.TrimPrefix(strings.TrimSpace(in.GitHubLogin), "@")
	if login != "" {
		name, email := AttributionAuthorFields(in)
		if name != "" && email != "" {
			lines = append(lines, "Co-authored-by: "+name+" <"+email+">")
		}
	}
	if name := strings.TrimSpace(in.PrompterName); name != "" {
		lines = append(lines, "Prompter: "+name)
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// AttributionAuthorFields returns the suggested GIT_AUTHOR name/email for a
// linked GitHub identity. Not linked, or linked without one of the two halves →
// empty strings, and every caller drops the trailer entirely.
//
// The name is the GitHub login rather than the Discord display name: GitHub
// matches the co-author on the email, so the name is just the label rendered
// next to it, and the login is the one spelling that is unambiguous on the
// platform the commit lands on. A display name is whatever Discord says today.
func AttributionAuthorFields(in AttributionInput) (name, email string) {
	login := strings.TrimPrefix(strings.TrimSpace(in.GitHubLogin), "@")
	email = identity.NoreplyEmail(login, in.GitHubNumericID)
	if login == "" || email == "" {
		return "", ""
	}
	return login, email
}

// OnBehalfOfCommentBody prefixes a host-bot GitHub comment when the acting
// account has a linked GitHub login. No link and empty/whitespace-only bodies
// are returned unchanged — no invented @login. Takes no actor id at all: the
// comment is public, and there is nothing an internal id could add to it.
//
// Example (linked):
//
//	On behalf of @alice (Alice):
//
//	please merge when green
func OnBehalfOfCommentBody(displayName, githubLogin, body string) string {
	if strings.TrimSpace(body) == "" {
		return body
	}
	login := strings.TrimPrefix(strings.TrimSpace(githubLogin), "@")
	if login == "" {
		return body
	}
	displayName = strings.TrimSpace(displayName)
	var who strings.Builder
	who.WriteString("On behalf of @")
	who.WriteString(login)
	if displayName != "" {
		who.WriteString(" (")
		who.WriteString(displayName)
		who.WriteString(")")
	}
	who.WriteString(":\n\n")
	who.WriteString(body)
	return who.String()
}

// intentPreview truncates a prompt for queue display (~80 runes).
func intentPreview(prompt string, maxRunes int) string {
	prompt = strings.TrimSpace(prompt)
	if maxRunes <= 0 {
		maxRunes = 80
	}
	r := []rune(prompt)
	if len(r) <= maxRunes {
		return prompt
	}
	return string(r[:maxRunes-1]) + "…"
}
