package bot

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/gitworktree"
	"github.com/acoshift/grokwork/internal/sessionstore"
	"github.com/acoshift/grokwork/internal/timeline"
)

// DefaultRiskyPathGlobs is the completion-card risk list (alias of config defaults).
var DefaultRiskyPathGlobs = config.DefaultRiskyPathGlobs

const (
	maxCompletionNameLines = 12
	maxCompletionMsgRunes  = 1800
	maxEmbedFieldValue     = 1024

	// Discord embed colors for completion summary.
	completionColorDone      = 0x57F287 // green
	completionColorFailed    = 0xED4245 // red
	completionColorCancelled = 0x95A5A6 // grey
	completionColorDefault   = 0x5865F2 // blurple
)

// DiffSummary is a deterministic git snapshot for the completion card.
type DiffSummary struct {
	Branch     string
	HeadShort  string
	BaseRef    string // e.g. origin/main
	Stat       string // --stat body (may be empty)
	NameStatus []string
	Insertions int
	Deletions  int
	FileCount  int
	// Dirty is true when tracked files have staged or unstaged changes.
	// Untracked leftovers (reports/, notes) do not set this; they appear as
	// "?" entries in NameStatus. Older timeline records set Dirty for any
	// porcelain including untracked — ShowUncommitted distinguishes those.
	Dirty      bool
	DirtyStat  string
	Risky      []string
	HasCommits bool // HEAD is ahead of merge-base
}

// CollectDiffSummary runs git in cwd against a detected base branch.
// preferredPrimary is an optional short branch name (project primary); empty
// keeps closest-base only. riskyGlobs nil or omitted by caller should pass
// DefaultRiskyPathGlobs; an explicit empty slice disables risk highlighting.
func CollectDiffSummary(ctx context.Context, cwd string, riskyGlobs []string, preferredPrimary string) (DiffSummary, error) {
	if cwd == "" || !gitworktree.IsRepo(cwd) {
		return DiffSummary{}, fmt.Errorf("not a git repo")
	}
	if riskyGlobs == nil {
		riskyGlobs = DefaultRiskyPathGlobs
	}

	var out DiffSummary
	out.Branch, _ = gitOutput(ctx, cwd, "rev-parse", "--abbrev-ref", "HEAD")
	if out.Branch == "HEAD" {
		out.Branch = ""
	}
	if head, err := gitOutput(ctx, cwd, "rev-parse", "--short", "HEAD"); err == nil {
		out.HeadShort = head
	}

	base, err := detectBaseRef(ctx, cwd, preferredPrimary)
	if err != nil {
		// Still report dirty working tree if any.
		base = ""
	}
	out.BaseRef = base

	if base != "" {
		rangeSpec := base + "...HEAD"
		if stat, sErr := gitOutput(ctx, cwd, "diff", "--stat", rangeSpec); sErr == nil {
			out.Stat = strings.TrimSpace(stat)
			out.Insertions, out.Deletions, out.FileCount = parseDiffStatSummary(out.Stat)
		}
		if names, nErr := gitOutput(ctx, cwd, "diff", "--name-status", rangeSpec); nErr == nil {
			out.NameStatus = parseNameStatus(names)
			if out.FileCount == 0 {
				out.FileCount = len(out.NameStatus)
			}
		}
		// Commits on branch vs base?
		if n, cErr := gitOutput(ctx, cwd, "rev-list", "--count", base+"..HEAD"); cErr == nil {
			out.HasCommits = strings.TrimSpace(n) != "0" && strings.TrimSpace(n) != ""
		}
	}

	if porcelain, pErr := gitOutput(ctx, cwd, "status", "--porcelain"); pErr == nil {
		for line := range strings.SplitSeq(porcelain, "\n") {
			line = strings.TrimRight(line, "\r")
			if line == "" {
				continue
			}
			path := porcelainPath(line)
			if path == "" || isAgentMetaPath(path) {
				continue
			}
			if strings.HasPrefix(line, "??") {
				out.NameStatus = appendUniqueStatus(out.NameStatus, "?", path)
				continue
			}
			out.Dirty = true
			out.NameStatus = appendUniqueStatus(out.NameStatus, porcelainXYStatus(line), path)
		}
		if out.Dirty {
			if ds, dErr := gitOutput(ctx, cwd, "diff", "--stat", "HEAD"); dErr == nil {
				out.DirtyStat = strings.TrimSpace(ds)
			}
		}
	}

	out.Risky = filterRiskyPaths(pathsFromNameStatus(out.NameStatus), riskyGlobs)
	return out, nil
}

func detectBaseRef(ctx context.Context, cwd, preferredPrimary string) (string, error) {
	// Soft-prefer project primary when set; fall through to closest-base
	// (backports → prod must not hard-fail).
	run := func(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
		if name != "git" {
			return nil, fmt.Errorf("unexpected %s", name)
		}
		out, err := gitOutput(ctx, dir, args...)
		if err != nil {
			return nil, err
		}
		return []byte(out + "\n"), nil
	}
	if base := ghpr.ResolveDiffBaseRef(ctx, run, cwd, preferredPrimary); base != "" && base != "HEAD" {
		return base, nil
	}
	if base := ghpr.DetectClosestBaseRef(ctx, run, cwd); base != "" {
		return base, nil
	}
	return "", fmt.Errorf("no base branch found")
}

func gitOutput(ctx context.Context, cwd string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", cwd}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return strings.TrimSpace(stdout.String()), nil
}

// parseDiffStatSummary reads the last line of git diff --stat ("N files changed, X insertions(+), Y deletions(-)").
func parseDiffStatSummary(stat string) (ins, del, files int) {
	stat = strings.TrimSpace(stat)
	if stat == "" {
		return 0, 0, 0
	}
	lines := strings.Split(stat, "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	// "3 files changed, 10 insertions(+), 2 deletions(-)"
	// "1 file changed, 1 insertion(+)"
	re := regexp.MustCompile(`(\d+)\s+files?\s+changed(?:.*?(\d+)\s+insertions?\(\+\))?(?:.*?(\d+)\s+deletions?\(-\))?`)
	m := re.FindStringSubmatch(last)
	if m == nil {
		return 0, 0, 0
	}
	fmt.Sscanf(m[1], "%d", &files)
	if m[2] != "" {
		fmt.Sscanf(m[2], "%d", &ins)
	}
	if m[3] != "" {
		fmt.Sscanf(m[3], "%d", &del)
	}
	return ins, del, files
}

func parseNameStatus(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var out []string
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// M\tpath  or  R100\told\tnew
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		status := parts[0]
		if len(status) > 0 {
			status = string(status[0]) // M, A, D, R, C, …
		}
		path := parts[len(parts)-1]
		out = append(out, status+"\t"+path)
	}
	return out
}

func porcelainPath(line string) string {
	if len(line) < 3 {
		return ""
	}
	// Format: XY PATH or XY ORIG -> PATH
	rest := strings.TrimSpace(line[2:])
	if i := strings.Index(rest, " -> "); i >= 0 {
		return strings.TrimSpace(rest[i+4:])
	}
	return rest
}

func porcelainXYStatus(line string) string {
	if len(line) < 2 {
		return "M"
	}
	for _, c := range line[:2] {
		if c != ' ' && c != '?' && c != '!' {
			return string(c)
		}
	}
	return "M"
}

func isAgentMetaPath(p string) bool {
	p = filepath.ToSlash(strings.TrimSpace(p))
	if after, ok := strings.CutPrefix(p, "./"); ok {
		p = after
	}
	switch {
	case p == ".grok" || strings.HasPrefix(p, ".grok/"):
		return true
	case p == ".claude" || strings.HasPrefix(p, ".claude/"):
		return true
	case p == ".agents" || strings.HasPrefix(p, ".agents/"):
		return true
	case p == ".cursor" || strings.HasPrefix(p, ".cursor/"):
		return true
	default:
		return false
	}
}

func (d DiffSummary) hasUntracked() bool {
	for _, e := range d.NameStatus {
		if strings.HasPrefix(e, "?\t") {
			return true
		}
	}
	return false
}

func appendUniqueStatus(list []string, status, path string) []string {
	entry := status + "\t" + path
	for _, e := range list {
		if strings.HasSuffix(e, "\t"+path) || e == entry {
			return list
		}
	}
	return append(list, entry)
}

func pathsFromNameStatus(entries []string) []string {
	out := make([]string, 0, len(entries))
	seen := map[string]struct{}{}
	for _, e := range entries {
		parts := strings.SplitN(e, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		p := parts[1]
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func filterRiskyPaths(paths []string, globs []string) []string {
	if len(paths) == 0 || len(globs) == 0 {
		return nil
	}
	compiled := make([]*regexp.Regexp, 0, len(globs))
	for _, g := range globs {
		if re, err := pathGlobRegexp(g); err == nil {
			compiled = append(compiled, re)
		}
	}
	var risky []string
	for _, p := range paths {
		slash := filepath.ToSlash(p)
		for _, re := range compiled {
			if re.MatchString(slash) {
				risky = append(risky, p)
				break
			}
		}
	}
	return risky
}

// pathGlobRegexp compiles a simple ** / * path glob to a case-insensitive regexp.
func pathGlobRegexp(glob string) (*regexp.Regexp, error) {
	glob = filepath.ToSlash(strings.TrimSpace(glob))
	if glob == "" {
		return nil, fmt.Errorf("empty glob")
	}
	var b strings.Builder
	b.WriteString("(?i)^")
	for i := 0; i < len(glob); {
		if strings.HasPrefix(glob[i:], "**/") {
			b.WriteString("(.*/)?")
			i += 3
			continue
		}
		if strings.HasPrefix(glob[i:], "**") {
			b.WriteString(".*")
			i += 2
			continue
		}
		if glob[i] == '*' {
			b.WriteString("[^/]*")
			i++
			continue
		}
		if glob[i] == '?' {
			b.WriteString("[^/]")
			i++
			continue
		}
		b.WriteString(regexp.QuoteMeta(string(glob[i])))
		i++
	}
	b.WriteString("$")
	return regexp.MustCompile(b.String()), nil
}

// CompletionCardInput is everything needed to format the post-run summary.
type CompletionCardInput struct {
	Status   string // Done / Cancelled / Finished with exit N
	Project  string
	Elapsed  time.Duration
	Branch   string
	PRURL    string
	PRNumber int
	// ExtraPRs lists all tracked PRs when more than one (full labels).
	ExtraPRs []string
	// SessionURL is the admin web UI session page (continue / inspect on web).
	SessionURL string
	Diff       DiffSummary
	// ProjectFiles are changed files of the project folder that are in no repository.
	ProjectFiles []string `json:",omitempty"`
	// ProjectFilesShared: another session ran at the same time and may have made some.
	ProjectFilesShared bool `json:",omitempty"`
	Queued             int
}

// completionHasContent reports whether the completion card has anything useful.
// Untracked leftovers on a unit that already has a PR are not a completion —
// recording them would replace the real diff summary with a red "uncommitted" badge.
func completionHasContent(in CompletionCardInput) bool {
	d := in.Diff
	if d.HasCommits || d.Dirty || d.FileCount > 0 || len(in.ProjectFiles) > 0 {
		return true
	}
	if in.PRNumber > 0 || strings.TrimSpace(in.PRURL) != "" {
		return false
	}
	return d.hasUntracked()
}

// ShowUncommitted is the session-page / Discord "uncommitted" signal.
// Tracked dirt always counts. Untracked leftovers (reports/, notes) on a
// branch that already has commits or a PR do not — including older timeline
// records that set Dirty for any porcelain (those have empty DirtyStat).
func (in CompletionCardInput) ShowUncommitted() bool {
	d := in.Diff
	shipped := in.PRNumber > 0 || strings.TrimSpace(in.PRURL) != "" || d.HasCommits || d.FileCount > 0
	if d.Dirty {
		if shipped && strings.TrimSpace(d.DirtyStat) == "" && d.hasUntracked() {
			return false
		}
		return true
	}
	return !shipped && d.hasUntracked()
}

func completionStatus(in CompletionCardInput) string {
	status := strings.TrimSpace(in.Status)
	if status == "" {
		return "Done"
	}
	return status
}

func completionEmbedColor(status string) int {
	s := strings.ToLower(strings.TrimSpace(status))
	switch {
	case s == "done":
		return completionColorDone
	case s == "cancelled":
		return completionColorCancelled
	case strings.HasPrefix(s, "exit "):
		return completionColorFailed
	default:
		return completionColorDefault
	}
}

func completionBranchLabel(in CompletionCardInput) string {
	branch := in.Branch
	if branch == "" {
		branch = in.Diff.Branch
	}
	if branch == "" && in.Diff.HeadShort == "" {
		return ""
	}
	if branch == "" {
		branch = "(detached)"
	}
	if in.Diff.HeadShort != "" {
		return fmt.Sprintf("`%s` @ `%s`", branch, in.Diff.HeadShort)
	}
	return "`" + branch + "`"
}

func completionDiffLabel(in CompletionCardInput) string {
	d := in.Diff
	switch {
	case d.FileCount > 0 || d.Insertions > 0 || d.Deletions > 0:
		return fmt.Sprintf("%d file%s · +%d −%d",
			d.FileCount, plural(d.FileCount), d.Insertions, d.Deletions)
	case in.ShowUncommitted():
		return "uncommitted changes"
	case d.HasCommits:
		return "commits present (stat unavailable)"
	default:
		return ""
	}
}

func completionRiskLabel(risky []string) string {
	if len(risky) == 0 {
		return ""
	}
	shown := risky
	extra := 0
	if len(shown) > 6 {
		extra = len(shown) - 6
		shown = shown[:6]
	}
	risk := strings.Join(shown, ", ")
	if extra > 0 {
		risk += fmt.Sprintf(" (+%d more)", extra)
	}
	return risk
}

func completionFilesLabel(in CompletionCardInput) string {
	label := completionRiskLabel(in.ProjectFiles)
	if label != "" && in.ProjectFilesShared {
		label += " (another session was running too)"
	}
	return label
}

func completionPRField(in CompletionCardInput) (name, value string) {
	if len(in.ExtraPRs) > 1 {
		var b strings.Builder
		for i, p := range in.ExtraPRs {
			if i > 0 {
				b.WriteByte('\n')
			}
			b.WriteString("• ")
			b.WriteString(p)
		}
		return fmt.Sprintf("PRs (%d)", len(in.ExtraPRs)), truncateRunes(b.String(), maxEmbedFieldValue)
	}
	if in.PRURL == "" {
		return "", ""
	}
	if in.PRNumber > 0 {
		return "PR", fmt.Sprintf("[#%d](%s)", in.PRNumber, in.PRURL)
	}
	return "PR", in.PRURL
}

// FormatCompletionEmbed builds a Discord rich-embed completion summary.
// ok is false when there is nothing useful to show (no git changes).
func FormatCompletionEmbed(in CompletionCardInput) (*discordgo.MessageEmbed, bool) {
	d := in.Diff
	if !completionHasContent(in) {
		return nil, false
	}

	status := completionStatus(in)
	emb := &discordgo.MessageEmbed{
		Title: "Summary · " + status,
		Color: completionEmbedColor(status),
	}

	var descParts []string
	if p := strings.TrimSpace(in.Project); p != "" {
		descParts = append(descParts, "**"+p+"**")
	}
	if el := formatElapsed(in.Elapsed); el != "" && el != "0s" {
		descParts = append(descParts, el)
	}
	if len(descParts) > 0 {
		emb.Description = strings.Join(descParts, " · ")
	}

	if branch := completionBranchLabel(in); branch != "" {
		emb.Fields = append(emb.Fields, &discordgo.MessageEmbedField{
			Name: "Branch", Value: branch, Inline: true,
		})
	}
	if d.BaseRef != "" {
		emb.Fields = append(emb.Fields, &discordgo.MessageEmbedField{
			Name: "Base", Value: "`" + d.BaseRef + "`", Inline: true,
		})
	}
	if diff := completionDiffLabel(in); diff != "" {
		emb.Fields = append(emb.Fields, &discordgo.MessageEmbedField{
			Name: "Diff", Value: diff, Inline: true,
		})
	}
	if names := formatNameStatusLines(d.NameStatus, maxCompletionNameLines); names != "" {
		emb.Fields = append(emb.Fields, &discordgo.MessageEmbedField{
			Name: "Files", Value: codeBlockField(names), Inline: false,
		})
	}
	if d.Dirty && d.DirtyStat != "" && d.Stat == "" {
		// Only show dirty stat when committed stat was empty.
		emb.Fields = append(emb.Fields, &discordgo.MessageEmbedField{
			Name: "Working tree", Value: codeBlockField(truncateRunes(d.DirtyStat, 400)), Inline: false,
		})
	}
	if files := completionFilesLabel(in); files != "" {
		emb.Fields = append(emb.Fields, &discordgo.MessageEmbedField{
			Name: "Project files", Value: truncateRunes(files, maxEmbedFieldValue), Inline: false,
		})
	}
	if risk := completionRiskLabel(d.Risky); risk != "" {
		emb.Fields = append(emb.Fields, &discordgo.MessageEmbedField{
			Name: "Risk", Value: truncateRunes(risk, maxEmbedFieldValue), Inline: false,
		})
	}
	if name, value := completionPRField(in); name != "" {
		emb.Fields = append(emb.Fields, &discordgo.MessageEmbedField{
			Name: name, Value: value, Inline: false,
		})
	}
	if u := strings.TrimSpace(in.SessionURL); u != "" {
		emb.Fields = append(emb.Fields, &discordgo.MessageEmbedField{
			Name: "Web", Value: u, Inline: false,
		})
	}
	if in.Queued > 0 {
		emb.Fields = append(emb.Fields, &discordgo.MessageEmbedField{
			Name:   "Queue",
			Value:  fmt.Sprintf("%d follow-up%s", in.Queued, plural(in.Queued)),
			Inline: true,
		})
	}
	return emb, true
}

// FormatCompletionCard builds a plain-text completion summary (fallback when embeds fail).
// Returns empty string when there is nothing useful to show (no git changes).
func FormatCompletionCard(in CompletionCardInput) string {
	d := in.Diff
	if !completionHasContent(in) {
		return ""
	}

	status := completionStatus(in)

	var lines []string
	head := fmt.Sprintf("**Summary** · %s · **%s** · %s", status, in.Project, formatElapsed(in.Elapsed))
	lines = append(lines, head)

	if branch := completionBranchLabel(in); branch != "" {
		lines = append(lines, "**branch:** "+branch)
	}
	if d.BaseRef != "" {
		lines = append(lines, "**base:** `"+d.BaseRef+"`")
	}

	if diff := completionDiffLabel(in); diff != "" {
		lines = append(lines, "**diff:** "+diff)
	}

	if names := formatNameStatusLines(d.NameStatus, maxCompletionNameLines); names != "" {
		lines = append(lines, "```")
		lines = append(lines, names)
		lines = append(lines, "```")
	}
	if d.Dirty && d.DirtyStat != "" && d.Stat == "" {
		// Only show dirty stat when committed stat was empty.
		trimmed := truncateRunes(d.DirtyStat, 400)
		lines = append(lines, "**working tree:**")
		lines = append(lines, "```")
		lines = append(lines, trimmed)
		lines = append(lines, "```")
	}
	if files := completionFilesLabel(in); files != "" {
		lines = append(lines, "**project files:** "+files)
	}
	if risk := completionRiskLabel(d.Risky); risk != "" {
		lines = append(lines, "**risk:** "+risk)
	}
	if name, value := completionPRField(in); name != "" {
		// Plain fallback: drop markdown link syntax for readability.
		if strings.HasPrefix(value, "[#") && strings.Contains(value, "](") {
			// [#9](url) → #9 · url
			if end := strings.Index(value, "]("); end > 0 {
				label := value[1:end]
				url := strings.TrimSuffix(value[end+2:], ")")
				lines = append(lines, fmt.Sprintf("**pr:** %s · %s", label, url))
			} else {
				lines = append(lines, "**pr:** "+value)
			}
		} else if name == "PR" {
			lines = append(lines, "**pr:** "+value)
		} else {
			lines = append(lines, fmt.Sprintf("**prs:** %d", len(in.ExtraPRs)))
			for _, p := range in.ExtraPRs {
				lines = append(lines, "• "+p)
			}
		}
	}
	if u := strings.TrimSpace(in.SessionURL); u != "" {
		lines = append(lines, "**web:** "+u)
	}
	if in.Queued > 0 {
		lines = append(lines, fmt.Sprintf("**queue:** %d follow-up%s", in.Queued, plural(in.Queued)))
	}

	text := strings.Join(lines, "\n")
	return truncateRunes(text, maxCompletionMsgRunes)
}

// codeBlockField wraps body in a Discord code fence, keeping the value under
// the embed field limit without truncating mid-fence.
func codeBlockField(body string) string {
	const overhead = len("```\n") + len("\n```")
	maxBody := maxEmbedFieldValue - overhead
	if maxBody < 1 {
		return truncateRunes(body, maxEmbedFieldValue)
	}
	return "```\n" + truncateRunes(body, maxBody) + "\n```"
}

func formatNameStatusLines(entries []string, maxLines int) string {
	if len(entries) == 0 || maxLines <= 0 {
		return ""
	}
	var b strings.Builder
	n := len(entries)
	limit := maxLines
	if n < limit {
		limit = n
	}
	for i := range limit {
		parts := strings.SplitN(entries[i], "\t", 2)
		if len(parts) != 2 {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%s %s", parts[0], parts[1])
	}
	if n > limit {
		fmt.Fprintf(&b, "\n… +%d more", n-limit)
	}
	return b.String()
}

func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// postCompletionSummary collects git diff info and posts a summary card.
// postCompletionSummary collects the completion data, records it durably, and
// renders a Discord card when there is a thread to render into.
//
// The collection half must not depend on Discord. It used to return early on a
// nil session, which is why a web-native unit — every commit review, every PR
// dispatch — never got a completion summary anywhere: the diff stats and risky
// paths were computed only as a side effect of posting a message.
func (b *Bot) postCompletionSummary(s *discordgo.Session, threadID, project, cwd, branch string, elapsed time.Duration, resultCode int, cancelled bool, files changedFiles) {
	if threadID == "" || cancelled {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	diff, err := b.sessionDiffSummary(ctx, threadID, project, cwd)
	if err != nil {
		if len(files.Paths) == 0 {
			log.Printf("completion: diff thread=%s: %v", threadID, err)
			return
		}
		diff = DiffSummary{} // only project files changed
	}

	status := "Done"
	switch {
	case cancelled:
		status = "Cancelled"
	case resultCode != 0:
		status = fmt.Sprintf("Exit %d", resultCode)
	}

	var prURL string
	var prNum int
	var extraPRs []string
	if e, ok := b.sessions.Get(threadID); ok {
		e.NormalizePRs()
		if branch == "" {
			branch = e.WorktreeBranch
		}
		if p, ok := e.PrimaryPR(); ok {
			prURL = b.discordPRURL(p.Owner, p.Repo, p.Number, p.URL)
			prNum = p.Number
		}
		if len(e.PRs) > 1 {
			for _, p := range e.PRs {
				label := fmt.Sprintf("#%d", p.Number)
				if p.Owner != "" && p.Repo != "" {
					label = fmt.Sprintf("%s/%s#%d", p.Owner, p.Repo, p.Number)
				}
				if u := b.discordPRURL(p.Owner, p.Repo, p.Number, p.URL); u != "" {
					extraPRs = append(extraPRs, label+" · "+u)
				} else {
					extraPRs = append(extraPRs, label)
				}
			}
		}
	}

	in := CompletionCardInput{
		Status:       status,
		Project:      project,
		Elapsed:      elapsed,
		Branch:       branch,
		PRURL:        prURL,
		PRNumber:     prNum,
		ExtraPRs:     extraPRs,
		SessionURL:   b.sessionWebURL(threadID),
		Diff:         diff,
		ProjectFiles: files.Paths, ProjectFilesShared: files.Shared,
		Queued: b.queueLen(threadID),
	}
	// Durable first, render second: the record is the same for both surfaces, and
	// a Discord failure below must not lose it.
	if completionHasContent(in) {
		b.appendTimeline(threadID, timeline.KindCompletion, in)
	}

	if s == nil {
		return // web-native unit: recorded above, nothing to post
	}
	emb, ok := FormatCompletionEmbed(in)
	if !ok {
		log.Printf("completion: no code changes thread=%s", threadID)
		return
	}
	if _, err := discordSendEmbed(s, threadID, emb); err != nil {
		// Embed Links may be missing; fall back to plain text.
		log.Printf("completion: embed thread=%s: %v — text fallback", threadID, err)
		card := FormatCompletionCard(in)
		if card == "" {
			return
		}
		if _, textErr := discordSend(s, threadID, card); textErr != nil {
			log.Printf("completion: send thread=%s: %v", threadID, textErr)
			return
		}
	}
	log.Printf("completion: posted thread=%s files=%d risk=%d", threadID, diff.FileCount, len(diff.Risky))
}

// sessionDiffSummary is the diff of everything the session changed. With several
// repositories, each file starts with the name of its own.
func (b *Bot) sessionDiffSummary(ctx context.Context, threadID, project, cwd string) (DiffSummary, error) {
	pref := ""
	if b.cfg != nil && project != "" {
		pref = b.cfg.ProjectPrimaryBranch(project)
	}
	var repos []sessionstore.SessionRepo
	if b.sessions != nil {
		if e, ok := b.sessions.Get(threadID); ok && len(e.Repos) > 0 {
			repos = liveRepos(e)
		}
	}
	if len(repos) == 0 {
		return CollectDiffSummary(ctx, cwd, b.riskyPathGlobs(), pref)
	}
	var out DiffSummary
	var stats, dirt []string
	for i, r := range repos {
		d, err := CollectDiffSummary(ctx, r.Cwd, b.riskyPathGlobs(), pref)
		if err != nil {
			return DiffSummary{}, fmt.Errorf("%s: %w", r.Name, err)
		}
		if i == 0 {
			out.Branch, out.BaseRef = d.Branch, d.BaseRef
		} else if out.BaseRef != d.BaseRef {
			out.BaseRef = ""
		}
		out.Insertions += d.Insertions
		out.Deletions += d.Deletions
		out.FileCount += d.FileCount
		out.Dirty = out.Dirty || d.Dirty
		out.HasCommits = out.HasCommits || d.HasCommits
		if d.Stat != "" {
			stats = append(stats, r.Name+"\n"+d.Stat)
		}
		if d.DirtyStat != "" {
			dirt = append(dirt, r.Name+"\n"+d.DirtyStat)
		}
		for _, n := range d.NameStatus {
			status, path, _ := strings.Cut(n, "\t")
			out.NameStatus = append(out.NameStatus, status+"\t"+r.Name+"/"+path)
		}
		for _, p := range d.Risky {
			out.Risky = append(out.Risky, r.Name+"/"+p)
		}
	}
	out.Stat, out.DirtyStat = strings.Join(stats, "\n"), strings.Join(dirt, "\n")
	return out, nil
}

func (b *Bot) riskyPathGlobs() []string {
	if b == nil || b.cfg == nil {
		return DefaultRiskyPathGlobs
	}
	if !b.cfg.RiskyPathGlobsConfigured() {
		return DefaultRiskyPathGlobs
	}
	// Explicit list (possibly empty = disable risk flags).
	return b.cfg.RiskyPathGlobsEffective()
}
