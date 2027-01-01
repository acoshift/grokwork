package bot

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/clickup"
	"github.com/acoshift/grokwork/internal/linear"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// preserveIssueFields copies bound issues when session Set overwrites the entry.
func preserveIssueFields(next *sessionstore.Entry, prev sessionstore.Entry) {
	if next == nil {
		return
	}
	if len(next.Issues) == 0 && len(prev.Issues) > 0 {
		next.Issues = append([]sessionstore.TrackedIssue(nil), prev.Issues...)
	}
}

// issueBindingPrompt injects linked-ticket contract for Grok (PR body + title).
func issueBindingPrompt(issues []sessionstore.TrackedIssue) string {
	return issueBindingPromptMode(issues, false)
}

// issueBindingPromptMode is like issueBindingPrompt; direct=true puts Fixes/Refs
// in commit messages instead of PR body (No-PR ship mode).
func issueBindingPromptMode(issues []sessionstore.TrackedIssue, direct bool) string {
	if len(issues) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Linked tickets for this Discord thread:\n")
	for _, iss := range issues {
		ref := iss.DisplayRef()
		b.WriteString(fmt.Sprintf("- %s (%s)", ref, iss.EffectiveKeyword()))
		if iss.IsLinear() || iss.IsClickUp() {
			if st := strings.TrimSpace(iss.State); st != "" {
				b.WriteString(" · " + st)
			}
			if t := strings.TrimSpace(iss.Title); t != "" {
				b.WriteString("\n  Title: " + truncateRunes(t, 200))
			}
			if iss.IsClickUp() {
				if d := strings.TrimSpace(iss.Description); d != "" {
					b.WriteString("\n  Description: " + truncateRunes(d, 800))
				}
			}
		}
		if u := strings.TrimSpace(iss.URL); u != "" {
			b.WriteString(" · " + u)
		}
		b.WriteString("\n")
	}
	ids := trackerTitleIDs(issues)
	if direct {
		b.WriteString("This thread ships direct-to-primary (no PR). When you commit you MUST:\n")
		b.WriteString("1. Include these exact lines in the commit message body:\n")
		for _, iss := range issues {
			if line := iss.PRBodyLine(); line != "" {
				b.WriteString("   " + line + "\n")
			}
		}
		if ids != "" {
			fmt.Fprintf(&b, "2. Start the first line of the commit message with %s, which its tracker looks for.\n", ids)
		}
		b.WriteString("Do not invent other issue numbers. Do not open a PR for this project's repository.\n\n")
		return b.String()
	}
	b.WriteString("When you open or update a pull request you MUST:\n")
	b.WriteString("1. Include these exact lines in the PR body:\n")
	for _, iss := range issues {
		if line := iss.PRBodyLine(); line != "" {
			b.WriteString("   " + line + "\n")
		}
	}
	n := 2
	if ids != "" {
		fmt.Fprintf(&b, "%d. Start the PR title with %s, which its tracker looks for.\n", n, ids)
		n++
	}
	hasLinear := false
	hasClickUp := false
	for _, iss := range issues {
		if iss.IsLinear() {
			hasLinear = true
		}
		if iss.IsClickUp() {
			hasClickUp = true
		}
	}
	if hasLinear {
		b.WriteString(fmt.Sprintf("%d. Prefer branch names containing the Linear identifier (lowercase, e.g. eng-123-…) when you choose a new branch name.\n", n))
		b.WriteString("Fetch extra Linear detail with grokwork MCP linear_get_issue. Do not call Linear's HTTP API or invent keys. Linear state is driven by its GitHub integration via the identifier in title/body — do not invent other ticket ids.\n")
		n++
	}
	if hasClickUp {
		b.WriteString(fmt.Sprintf("%d. Prefer branch names containing the ClickUp display id when you choose a new branch name.\n", n))
		b.WriteString("Fetch extra ClickUp detail with grokwork MCP clickup_get_task. Do not call ClickUp's HTTP API or invent keys. Do not invent other ticket ids.\n")
	}
	b.WriteString("Do not invent other issue numbers. Do not merge the PR.\n\n")
	return b.String()
}

// noNumbersInTitles is for every run that commits. Agents copy the style of older
// titles, so leaving the numbers out of an example is not enough.
const noNumbersInTitles = "PR titles and the first line of commit messages say what changes, in plain words. Never put a GitHub issue or pull request number (#42) in them, even when older titles have one or the task names one: GitHub shows the number of the PR itself, and two numbers get mixed up. Numbers go in the PR body or the rest of the commit message."

// linkMentions is for every run whose reply a person here reads, and not for explain,
// whose text goes to customers. The web app shows the current status beside such a
// link. It can also turn a plain #42 into one, but only when it can tell which
// repository is meant.
const linkMentions = "When you name a pull request or an issue in a reply, link it the first time, for example [#42](https://github.com/owner/repo/pull/42). If the project has several repositories, put the repository's name in the text: [web#42](https://github.com/owner/web/pull/42). Link a session or a case only with an address that a tool or the task gave you. Link only what you have looked up, and never make up a number or an address."

// trackerTitleIDs are the ids that belong in a title: those of Linear and ClickUp,
// which find a pull request by them. GitHub reads its own numbers from the body.
func trackerTitleIDs(issues []sessionstore.TrackedIssue) string {
	var outside []sessionstore.TrackedIssue
	for _, iss := range issues {
		if iss.IsLinear() || iss.IsClickUp() {
			outside = append(outside, iss)
		}
	}
	return strings.TrimSpace(sessionstore.IssueTitlePrefix(outside))
}

// bindIssuesFromText parses GitHub issue refs from text and upserts them onto the session.
// Returns bound issues after upsert (may be empty). defaultOwner/Repo fill bare #N.
func (b *Bot) bindIssuesFromText(threadID, text, defaultOwner, defaultRepo string) []sessionstore.TrackedIssue {
	if b == nil || b.sessions == nil || threadID == "" {
		return nil
	}
	parsed := sessionstore.ParseIssueRefs(text)
	if len(parsed) == 0 {
		return nil
	}
	if parsed = b.withoutPRs(threadID, parsed, defaultOwner, defaultRepo); len(parsed) == 0 {
		return nil
	}
	sessionstore.FillIssueOwnerRepo(parsed, defaultOwner, defaultRepo)
	return b.upsertIssues(threadID, parsed)
}

// withoutPRs leaves out the numbers of pull requests. "#42" reads the same for both,
// and a session told that it is about issue 42 writes that into its pull request.
func (b *Bot) withoutPRs(threadID string, issues []sessionstore.TrackedIssue, owner, repo string) []sessionstore.TrackedIssue {
	e, ok := b.sessions.Get(threadID)
	if !ok || e.Project == "" {
		return issues
	}
	prs, _ := b.KnownGitHubRefs([]string{e.Project})
	return slices.DeleteFunc(issues, func(iss sessionstore.TrackedIssue) bool {
		if in := cmp.Or(iss.Owner, owner); in != "" {
			_, ok := prs[GitHubKey(in, cmp.Or(iss.Repo, repo), iss.Number)]
			return ok
		}
		for _, pr := range prs {
			if pr.Number == iss.Number {
				return true
			}
		}
		return false
	})
}

// bindLinearIssuesFromText parses Linear refs when the project has Linear enabled.
// Optionally resolves via API when a project API key is set.
func (b *Bot) bindLinearIssuesFromText(threadID, project, text string) []sessionstore.TrackedIssue {
	if b == nil || b.sessions == nil || threadID == "" || text == "" {
		return nil
	}
	if b.cfg == nil || !b.cfg.ProjectLinearEnabled(project) {
		return nil
	}
	parsed := sessionstore.ParseLinearIssueRefs(text)
	parsed = b.filterLinearClaimedByClickUp(project, parsed, text)
	if len(parsed) == 0 {
		return nil
	}
	b.resolveLinearIssues(project, parsed)
	return b.upsertIssues(threadID, parsed)
}

// filterLinearClaimedByClickUp drops bare Linear refs that ClickUp owns for this
// project. Explicit linear.app URLs are never dropped.
//
// text is the same free-text the binders saw; when non-empty, bare Linear ids
// that also appear as custom ids inside ClickUp URLs are dropped even when
// customIdPrefix is empty (URL-only ClickUp mode) so pasting a ClickUp custom
// URL does not dual-bind as Linear.
func (b *Bot) filterLinearClaimedByClickUp(project string, issues []sessionstore.TrackedIssue, text string) []sessionstore.TrackedIssue {
	if b == nil || b.cfg == nil || len(issues) == 0 {
		return issues
	}
	if !b.cfg.ProjectClickUpEnabled(project) {
		return issues
	}
	// Custom ids claimed by ClickUp URLs in this text (prefix-independent).
	fromURL := map[string]struct{}{}
	if strings.TrimSpace(text) != "" {
		for _, cu := range sessionstore.ParseClickUpIssueRefs(text, "") {
			if cid := sessionstore.NormalizeClickUpCustomID(cu.CustomID); cid != "" {
				fromURL[strings.ToLower(cid)] = struct{}{}
			}
		}
	}
	prefix := ""
	if b.cfg.ProjectClickUpPrefixParseEnabled(project) {
		prefix = b.cfg.ProjectClickUpCustomIdPrefix(project)
	}
	out := issues[:0]
	for _, iss := range issues {
		// Explicit Linear URL always wins.
		if strings.TrimSpace(iss.URL) != "" {
			out = append(out, iss)
			continue
		}
		id := sessionstore.NormalizeLinearIdentifier(iss.Identifier)
		if id != "" {
			if _, ok := fromURL[strings.ToLower(id)]; ok {
				continue
			}
		}
		if prefix != "" {
			team := strings.ToUpper(strings.TrimSpace(iss.TeamKey))
			if team == "" {
				if t, _, ok := splitLinearTeam(iss.Identifier); ok {
					team = t
				}
			}
			if team == prefix {
				continue
			}
		}
		out = append(out, iss)
	}
	return out
}

func splitLinearTeam(ident string) (string, string, bool) {
	ident = sessionstore.NormalizeLinearIdentifier(ident)
	parts := strings.SplitN(ident, "-", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// bindClickUpIssuesFromText parses ClickUp refs when the project has ClickUp enabled.
func (b *Bot) bindClickUpIssuesFromText(threadID, project, text string) []sessionstore.TrackedIssue {
	if b == nil || b.sessions == nil || threadID == "" || text == "" {
		return nil
	}
	if b.cfg == nil || !b.cfg.ProjectClickUpEnabled(project) {
		return nil
	}
	prefix := ""
	if b.cfg.ProjectClickUpPrefixParseEnabled(project) {
		prefix = b.cfg.ProjectClickUpCustomIdPrefix(project)
	}
	parsed := sessionstore.ParseClickUpIssueRefs(text, prefix)
	if len(parsed) == 0 {
		return nil
	}
	b.resolveClickUpIssues(project, parsed)
	return b.upsertIssues(threadID, parsed)
}

func (b *Bot) upsertIssues(threadID string, issues []sessionstore.TrackedIssue) []sessionstore.TrackedIssue {
	if len(issues) == 0 {
		return nil
	}
	var bound []sessionstore.TrackedIssue
	_, ok, err := b.sessions.Patch(threadID, func(ent *sessionstore.Entry) {
		for _, iss := range issues {
			ent.UpsertIssue(iss)
		}
		bound = append([]sessionstore.TrackedIssue(nil), ent.Issues...)
	})
	if err != nil {
		log.Printf("warn: bind issues thread=%s: %v", threadID, err)
		return nil
	}
	if ok {
		return bound
	}
	e := sessionstore.Entry{Issues: issues}
	if err := b.sessions.Set(threadID, e); err != nil {
		log.Printf("warn: bind issues create thread=%s: %v", threadID, err)
		return nil
	}
	return issues
}

// resolveLinearIssues fills title/state/url/id when the project has an API key.
func (b *Bot) resolveLinearIssues(project string, issues []sessionstore.TrackedIssue) {
	if b == nil || b.cfg == nil || !b.cfg.ProjectLinearCanResolve(project) {
		return
	}
	key := b.cfg.ProjectLinearAPIKey(project)
	client := linear.New(key)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	for i := range issues {
		if !issues[i].IsLinear() || issues[i].Identifier == "" {
			continue
		}
		got, err := client.GetByIdentifier(ctx, issues[i].Identifier)
		if err != nil {
			log.Printf("warn: linear resolve %s project=%s: %v", issues[i].Identifier, project, err)
			continue
		}
		issues[i].LinearID = got.ID
		issues[i].Identifier = sessionstore.NormalizeLinearIdentifier(got.Identifier)
		if got.Title != "" {
			issues[i].Title = got.Title
		}
		if got.State != "" {
			issues[i].State = got.State
		}
		if got.URL != "" {
			issues[i].URL = got.URL
		}
		if got.TeamKey != "" {
			issues[i].TeamKey = got.TeamKey
		}
	}
}

// resolveClickUpIssues fills title/state/url/ids when the project has an API key.
func (b *Bot) resolveClickUpIssues(project string, issues []sessionstore.TrackedIssue) {
	if b == nil || b.cfg == nil || !b.cfg.ProjectClickUpCanResolve(project) {
		return
	}
	key := b.cfg.ProjectClickUpAPIKey(project)
	client := clickup.New(key)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	ws := b.cfg.ProjectClickUpWorkspaceID(project)
	for i := range issues {
		if !issues[i].IsClickUp() {
			continue
		}
		var got clickup.Task
		var err error
		if cid := sessionstore.NormalizeClickUpCustomID(issues[i].CustomID); cid != "" {
			team := strings.TrimSpace(issues[i].WorkspaceID)
			if team == "" {
				team = ws
			}
			if team == "" {
				log.Printf("warn: clickup resolve %s project=%s: workspaceId required for custom id", cid, project)
				continue
			}
			got, err = client.GetTask(ctx, cid, clickup.GetOpts{CustomTaskIDs: true, WorkspaceID: team, Markdown: true})
		} else if nid := strings.TrimSpace(issues[i].ClickUpID); nid != "" {
			got, err = client.GetTask(ctx, nid, clickup.GetOpts{Markdown: true})
		} else {
			continue
		}
		if err != nil {
			ref := issues[i].DisplayRef()
			log.Printf("warn: clickup resolve %s project=%s: %v", ref, project, err)
			continue
		}
		if got.ID != "" {
			issues[i].ClickUpID = got.ID
		}
		if got.CustomID != "" {
			issues[i].CustomID = sessionstore.NormalizeClickUpCustomID(got.CustomID)
		}
		if got.Name != "" {
			issues[i].Title = got.Name
		}
		if got.Status != "" {
			issues[i].State = got.Status
		}
		if got.URL != "" {
			issues[i].URL = got.URL
		}
		if got.ListID != "" {
			issues[i].ListID = got.ListID
		}
		if got.WorkspaceID != "" {
			issues[i].WorkspaceID = got.WorkspaceID
		}
		if got.Description != "" {
			issues[i].Description = truncateRunes(got.Description, 800)
		}
	}
}

// defaultIssueRepo returns owner, repo for bare issue numbers from session PRs.
func defaultIssueRepo(e sessionstore.Entry) (owner, repo string) {
	e.NormalizePRs()
	if p, ok := e.PrimaryPR(); ok && p.Owner != "" && p.Repo != "" {
		return p.Owner, p.Repo
	}
	for _, p := range e.PRs {
		if p.Owner != "" && p.Repo != "" {
			return p.Owner, p.Repo
		}
	}
	for _, iss := range e.Issues {
		if iss.Owner != "" && iss.Repo != "" {
			return iss.Owner, iss.Repo
		}
	}
	return "", ""
}

func (b *Bot) handleLink(s *discordgo.Session, m *discordgo.MessageCreate, parsed Parsed) {
	if !isThread(s, m.ChannelID) {
		if _, err := discordReply(s, m.ChannelID, "Use `@Grok /link` inside a Grok thread.", ref(m)); err != nil {
			log.Printf("error: reply link-not-thread: %v", err)
		}
		return
	}
	threadID := m.ChannelID
	arg := parseLinkArg(parsed.Prompt)

	e, ok := b.sessions.Get(threadID)
	if !ok {
		parentID := parentChannelID(s, threadID)
		projName := ""
		if p, err := b.resolveProject(parentID); err == nil {
			projName = p.Name
		}
		e = sessionstore.Entry{Project: projName}
		if m.Author != nil {
			ensureSessionOwner(&e, b.authorActorID(m), m.Author.String())
		}
	}

	switch {
	case arg == "" || arg == "list" || arg == "show":
		msg := formatLinkStatus(e)
		if _, err := discordReply(s, threadID, msg, ref(m)); err != nil {
			log.Printf("error: reply link-status: %v", err)
		}
		return
	case arg == "help" || arg == "?":
		if _, err := discordReply(s, threadID, linkHelpText(), ref(m)); err != nil {
			log.Printf("error: reply link-help: %v", err)
		}
		return
	case arg == "clear" || arg == "none" || arg == "reset":
		cleared := len(e.Issues)
		e.ClearIssues()
		if m.Author != nil {
			ensureSessionOwner(&e, b.authorActorID(m), m.Author.String())
		}
		if e.Project == "" {
			parentID := parentChannelID(s, threadID)
			if p, err := b.resolveProject(parentID); err == nil {
				e.Project = p.Name
			}
		}
		err := b.sessions.Set(threadID, e)
		b.auditCmdMsg(audit.ActionSessionIssueUnlink, m, e.Project, err, map[string]any{
			"scope": "all",
			"count": cleared,
		})
		if err != nil {
			if _, sendErr := discordReply(s, threadID, "Could not clear issues: "+err.Error(), ref(m)); sendErr != nil {
				log.Printf("error: reply link-clear: %v", sendErr)
			}
			return
		}
		if _, err := discordReply(s, threadID, "Cleared linked issues for this thread.", ref(m)); err != nil {
			log.Printf("error: reply link-cleared: %v", err)
		}
		b.maybeRefreshBriefIssues(s, threadID)
		return
	}

	// /link unlink #42  or  /unlink #42 (handled as KindLink with unlink prefix)
	unlinkArg, isUnlink := parseUnlinkArg(arg)
	if isUnlink {
		if unlinkArg == "" {
			if _, err := discordReply(s, threadID, "Usage: `@Grok /unlink #42` or `@Grok /link unlink #42`", ref(m)); err != nil {
				log.Printf("error: reply unlink-usage: %v", err)
			}
			return
		}
		// Resolve the stored ref before removing it, so the audit record names the
		// ticket that was actually unbound rather than echoing back whatever the
		// user typed to select it.
		removedRef := ""
		if match, found := e.FindIssue(unlinkArg); found {
			removedRef = match.DisplayRef()
		}
		if !e.RemoveIssue(unlinkArg) {
			if _, err := discordReply(s, threadID, fmt.Sprintf("No linked issue matching `%s`.", unlinkArg), ref(m)); err != nil {
				log.Printf("error: reply unlink-miss: %v", err)
			}
			return
		}
		err := b.sessions.Set(threadID, e)
		b.auditCmdMsg(audit.ActionSessionIssueUnlink, m, e.Project, err, map[string]any{"ref": removedRef})
		if err != nil {
			if _, sendErr := discordReply(s, threadID, "Could not save: "+err.Error(), ref(m)); sendErr != nil {
				log.Printf("error: reply unlink-save: %v", sendErr)
			}
			return
		}
		if _, err := discordReply(s, threadID, fmt.Sprintf("Unlinked `%s`.", unlinkArg), ref(m)); err != nil {
			log.Printf("error: reply unlink-ok: %v", err)
		}
		b.maybeRefreshBriefIssues(s, threadID)
		return
	}

	// Resolve project for Linear opt-in.
	parentID := parentChannelID(s, threadID)
	projName := e.Project
	if projName == "" {
		if p, err := b.resolveProject(parentID); err == nil {
			projName = p.Name
		}
	}

	// Optional leading keyword: fix|fixes|closes|refs …
	keyword, rest := splitLinkKeyword(arg)
	refs, err := b.parseLinkRefs(projName, e, rest)
	if err != nil {
		if _, sendErr := discordReply(s, threadID, err.Error(), ref(m)); sendErr != nil {
			log.Printf("error: reply link-refs: %v", sendErr)
		}
		return
	}
	if len(refs) == 0 {
		if _, err := discordReply(s, threadID,
			fmt.Sprintf("Could not parse issue from `%s`. %s", arg, linkHelpText()), ref(m)); err != nil {
			log.Printf("error: reply link-parse: %v", err)
		}
		return
	}
	if keyword != "" {
		for i := range refs {
			refs[i].Keyword = keyword
		}
	}

	for _, iss := range refs {
		// Explicit /link always applies the chosen keyword (including Refs after Fixes).
		e.UpsertIssueForceKeyword(iss)
	}
	if m.Author != nil {
		ensureSessionOwner(&e, b.authorActorID(m), m.Author.String())
	}
	if e.Project == "" {
		e.Project = projName
	}
	err = b.sessions.Set(threadID, e)
	bound := make([]string, 0, len(refs))
	for _, iss := range refs {
		bound = append(bound, iss.DisplayRef())
	}
	b.auditCmdMsg(audit.ActionSessionIssueLink, m, e.Project, err, map[string]any{
		"refs":    bound,
		"keyword": keyword,
	})
	if err != nil {
		if _, sendErr := discordReply(s, threadID, "Could not save issues: "+err.Error(), ref(m)); sendErr != nil {
			log.Printf("error: reply link-save: %v", sendErr)
		}
		return
	}

	var parts []string
	for _, iss := range refs {
		// Re-read after upsert for merged keyword/url.
		if full, ok := e.FindIssue(iss.DisplayRef()); ok {
			iss = full
		}
		part := fmt.Sprintf("%s (%s)", iss.DisplayRef(), iss.EffectiveKeyword())
		if (iss.IsLinear() || iss.IsClickUp()) && iss.State != "" {
			part += " · " + iss.State
		}
		if iss.IsLinear() && iss.LinearID == "" && b.cfg != nil && b.cfg.ProjectLinearEnabled(projName) && !b.cfg.ProjectLinearCanResolve(projName) {
			part += " · unresolved (no API key)"
		}
		if iss.IsClickUp() && iss.ClickUpID == "" && iss.Title == "" && b.cfg != nil && b.cfg.ProjectClickUpEnabled(projName) && !b.cfg.ProjectClickUpCanResolve(projName) {
			part += " · unresolved (no API key)"
		}
		parts = append(parts, part)
	}
	msg := "Linked " + strings.Join(parts, ", ") + "."
	if _, err := discordReply(s, threadID, msg, ref(m)); err != nil {
		log.Printf("error: reply link-ok: %v", err)
	}
	b.maybeRefreshBriefIssues(s, threadID)
}

// parseLinkRefs reads the tickets named in rest and looks up their details. An
// empty result without an error means rest names none.
func (b *Bot) parseLinkRefs(projName string, e sessionstore.Entry, rest string) ([]sessionstore.TrackedIssue, error) {
	var refs []sessionstore.TrackedIssue

	// Prefer ClickUp when enabled (before Linear-disabled refusal).
	if b.cfg != nil && b.cfg.ProjectClickUpEnabled(projName) {
		prefix := ""
		if b.cfg.ProjectClickUpPrefixParseEnabled(projName) {
			prefix = b.cfg.ProjectClickUpCustomIdPrefix(projName)
		}
		if cu := sessionstore.ParseClickUpIssueRefs(rest, prefix); len(cu) > 0 {
			refs = cu
			b.resolveClickUpIssues(projName, refs)
		} else if looksLikeClickUpNativeLink(rest) {
			// Bare native id: resolve-or-refuse.
			native := strings.TrimSpace(rest)
			candidate := []sessionstore.TrackedIssue{{
				Provider:  sessionstore.ProviderClickUp,
				ClickUpID: native,
			}}
			if b.cfg.ProjectClickUpCanResolve(projName) {
				b.resolveClickUpIssues(projName, candidate)
				if candidate[0].Title != "" || candidate[0].URL != "" || candidate[0].CustomID != "" {
					refs = candidate
				} else {
					return nil, fmt.Errorf("Could not resolve ClickUp task `%s`.", native)
				}
			} else {
				return nil, fmt.Errorf("ClickUp is enabled but has no API key for project **%s**; cannot verify bare task id `%s`. Paste a task URL or configure a key.",
					displayProjectName(projName), native)
			}
		}
	}

	// Linear when enabled (filter ClickUp-claimed prefixes).
	if len(refs) == 0 && b.cfg != nil && b.cfg.ProjectLinearEnabled(projName) {
		if lin := sessionstore.ParseLinearIssueRefs(rest); len(lin) > 0 {
			lin = b.filterLinearClaimedByClickUp(projName, lin, rest)
			if len(lin) > 0 {
				refs = lin
				b.resolveLinearIssues(projName, refs)
			}
		}
	} else if len(refs) == 0 && looksLikeLinearRef(rest) {
		// Only refuse Linear-disabled when it does not look like ClickUp either.
		if b.cfg == nil || !b.cfg.ProjectClickUpEnabled(projName) {
			return nil, fmt.Errorf("Linear is not enabled for project **%s**. Enable it in config (`projects.*.linear.enabled`) with a per-project API key.",
				displayProjectName(projName))
		}
	}

	if len(refs) == 0 {
		refs = sessionstore.ParseIssueRefs(rest)
		if len(refs) == 0 {
			// Allow bare number without #.
			refs = sessionstore.ParseIssueRefs("#" + strings.TrimSpace(rest))
		}
		owner, repo := defaultIssueRepo(e)
		sessionstore.FillIssueOwnerRepo(refs, owner, repo)
	}
	return refs, nil
}

func looksLikeLinearRef(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	return len(sessionstore.ParseLinearIssueRefs(s)) > 0
}

// looksLikeClickUpNativeLink is a bare native task id (not PREFIX-N, not pure digits).
func looksLikeClickUpNativeLink(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, "/") || strings.Contains(s, "#") {
		return false
	}
	if looksLikeLinearRef(s) {
		return false
	}
	allDigit := true
	for _, r := range s {
		if r < '0' || r > '9' {
			allDigit = false
			break
		}
	}
	if allDigit {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return len(s) >= 4
}

func displayProjectName(name string) string {
	if strings.TrimSpace(name) == "" {
		return "(unknown)"
	}
	return name
}

func parseLinkArg(prompt string) string {
	text := strings.TrimSpace(prompt)
	if text == "" {
		return ""
	}
	lower := strings.ToLower(text)
	for _, prefix := range []string{"/link", "link", "/unlink", "unlink"} {
		if lower == prefix {
			return ""
		}
		if strings.HasPrefix(lower, prefix+" ") {
			rest := strings.TrimSpace(text[len(prefix):])
			// Preserve unlink as a subcommand token for /link unlink …
			if prefix == "/unlink" || prefix == "unlink" {
				return "unlink " + rest
			}
			return rest
		}
	}
	return strings.TrimSpace(text)
}

// parseUnlinkArg returns (query, true) for "unlink …" args.
func parseUnlinkArg(arg string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(arg))
	if lower == "unlink" {
		return "", true
	}
	if strings.HasPrefix(lower, "unlink ") {
		return strings.TrimSpace(arg[len("unlink "):]), true
	}
	return "", false
}

// splitLinkKeyword peels optional Fixes/Refs keyword from the start of /link args.
func splitLinkKeyword(arg string) (keyword, rest string) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return "", ""
	}
	fields := strings.Fields(arg)
	if len(fields) == 0 {
		return "", arg
	}
	kw := sessionstore.NormalizeIssueKeyword(fields[0])
	// Only treat as keyword when the token is a known alias (not a random word).
	switch strings.ToLower(fields[0]) {
	case "fix", "fixes", "close", "closes", "closed", "resolve", "resolves", "resolved",
		"ref", "refs", "reference", "references":
		if len(fields) == 1 {
			return kw, ""
		}
		return kw, strings.TrimSpace(arg[len(fields[0]):])
	default:
		return "", arg
	}
}

func formatLinkStatus(e sessionstore.Entry) string {
	if !e.HasIssues() {
		return "**issue:** (none linked)\n" + linkHelpText()
	}
	lines := sessionstore.FormatIssueStatusLines(e.Issues)
	lines = append(lines, linkHelpText())
	return strings.Join(lines, "\n")
}

func linkHelpText() string {
	return "Link: `@Grok /link #42` · `@Grok /link ENG-123` · `@Grok /link DEV-12` · `@Grok /link fix #42` · `@Grok /unlink #42` · `@Grok /link clear`"
}

func (b *Bot) maybeRefreshBriefIssues(s *discordgo.Session, threadID string) {
	if b == nil || s == nil || threadID == "" {
		return
	}
	e, ok := b.sessions.Get(threadID)
	if !ok || e.BriefMsgID == "" {
		return
	}
	if _, err := b.refreshBriefCard(s, threadID, e.Cwd); err != nil {
		log.Printf("brief: issue link refresh thread=%s: %v", threadID, err)
	}
}

// prefixThreadTitleWithIssues adds "#N " when missing.
func prefixThreadTitleWithIssues(title string, issues []sessionstore.TrackedIssue) string {
	pref := sessionstore.IssueTitlePrefix(issues)
	if pref == "" {
		return title
	}
	title = strings.TrimSpace(title)
	// Already starts with same numbers?
	trimPref := strings.TrimSpace(pref)
	if strings.HasPrefix(title, trimPref) || strings.HasPrefix(strings.ToLower(title), strings.ToLower(trimPref)) {
		return title
	}
	// Avoid double #N if title already begins with #digits.
	combined := pref + title
	if len(combined) > 100 {
		// Discord thread name limit ~100; keep prefix and trim rest.
		rest := title
		maxRest := 100 - len(pref)
		if maxRest < 10 {
			return truncateRunes(pref, 100)
		}
		if len(rest) > maxRest {
			cut := strings.LastIndex(rest[:maxRest], " ")
			if cut < maxRest/3 {
				cut = maxRest
			}
			rest = strings.TrimSpace(rest[:cut])
		}
		return pref + rest
	}
	return combined
}
