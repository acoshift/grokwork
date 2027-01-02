package web

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/history"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// Search — one box over everything the instance has accumulated.
//
// A case key is minted to be quotable: WEBAPP-14 goes into a commit message, a
// PR title, another team's chat. Until this page there was nowhere to paste it
// back into, and the same was true of a PR number, a goal half-remembered from
// last month, or a short sha. Every record was addressable and none of it was
// findable.
//
// Two rules shape the implementation and neither is negotiable.
//
// Visibility is applied BEFORE ranking, never to the ranked list. Ranking first
// and dropping hidden rows afterwards leaks in two ways that no amount of
// careful rendering fixes: the count is drawn from rows the viewer may not see,
// and a hidden project's better match silently evicts one of the viewer's own
// from a capped list. A search box that can be made to disclose another
// project's case titles — even as an absence — is a read primitive over the
// whole store, which is exactly the containment rule that keeps related-case
// links inside a single project (see bot.RelatedCaseLinks).
//
// Work per query is bounded and the bound is stated on the page. sessions.json
// is already resident, so cases, sessions, tracked PRs and tracked issues cost
// one pass over it; each kind then returns at most searchKindCap rows and says
// how many matched. Commits are the one kind that needs the disk, and they are
// read as a fixed window of the newest searchCommitScan commits from one
// repository — deliberately not `git log --grep`, whose walk is bounded by the
// number of *matches* asked for and therefore unbounded for a rare term.

const (
	// searchKindCap is how many rows one kind may return. The page prints the
	// number and the pre-cap total, because a silently truncated list reads as
	// "that is all there is" and sends people back to grepping the data dir.
	searchKindCap = 20
	// searchCommitScan is the window of most-recent commits one query reads per
	// repository — the same range the commits browser paginates over, so the
	// scope of the answer is one the user can already navigate.
	searchCommitScan = 300
	// searchCommitTimeout bounds every git call one query makes — the log, and
	// the repo discovery that has to happen before it. A repository being
	// re-packed must not hold an HTTP worker open.
	searchCommitTimeout = 8 * time.Second
	// searchNoProjectNote explains an empty Commits section. Phrased as a reason
	// rather than an instruction, because the template reads "not searched — ".
	searchNoProjectNote = "no project selected (commits live in per-project checkouts, so a scan needs one)"
	// searchMaxQuery clamps the needle, in runes. Nothing useful is 200
	// characters long, and every field comparison below is O(len(query)).
	searchMaxQuery = 200
)

// Result kinds. Also the group key and the row badge.
const (
	searchKindCase    = "case"
	searchKindSession = "session"
	searchKindPR      = "pr"
	searchKindIssue   = "issue"
	searchKindCommit  = "commit"
)

// Match strength. Ranking is deliberately crude — an identity match (a case
// key, a thread id, a full sha, "#42") beats a title prefix beats a substring
// anywhere — because the alternative is a relevance model nobody can predict,
// over a corpus small enough that recency breaks most ties correctly.
const (
	scoreExact  = 100
	scorePrefix = 60
	scoreSub    = 25
	scoreWeak   = 10
)

// searchHit is one row on the results page.
type searchHit struct {
	Kind    string
	Title   string
	Detail  string // one muted line under the title
	Mono    string // the quotable id, rendered monospace (key, #N, sha, thread)
	Project string
	Badge   string
	Href    string
	// External is true when Href leaves the app — a tracked PR whose owner and
	// repo were never learned has only its github.com URL to offer.
	External bool

	// prs are the pull requests of the row, for what it shows of their state.
	prs []history.SummaryPR

	score int
	when  string // recency tiebreak (RFC3339); empty sorts last
	id    string // final tiebreak, so equal rows keep one order between renders
}

// searchGroup is one kind's rows plus what the cap hid.
type searchGroup struct {
	Kind   string
	Label  string
	Hits   []searchHit
	Total  int // matches before searchKindCap
	Capped bool
}

// searchResults is the whole answer, including what was *not* searched: a
// commit scan needs a project, and an empty Commits group would otherwise read
// as "no commit says that" when the truth is "no commit was read".
type searchResults struct {
	Query    string
	Project  string
	Projects []string // project filter options, already visibility-filtered

	Groups []searchGroup
	Shown  int // rows rendered
	Total  int // rows matched, before per-kind caps

	KindCap    int
	CommitScan int
	// CommitsSearched records that a log was actually read; CommitRepo/CommitRef
	// name what was read, and CommitNote says why nothing was when it was not.
	CommitsSearched bool
	CommitRepo      string
	CommitRef       string
	CommitNote      string
}

// normalizeSearchQuery trims and clamps the needle.
func normalizeSearchQuery(raw string) string {
	q := strings.TrimSpace(raw)
	// Runes, not bytes: slicing mid-rune would put invalid UTF-8 into every
	// comparison below and into the query echoed back on the page.
	if utf8.RuneCountInString(q) > searchMaxQuery {
		q = strings.TrimSpace(string([]rune(q)[:searchMaxQuery]))
	}
	return q
}

// searchVisible reports whether a record's project is one this viewer may open.
// A nil set is the unrestricted admin (or auth-off) case. A record with no
// project at all is admin-only, matching filterThreadsVisible — a session whose
// project cannot be determined cannot be authorized either.
func searchVisible(allowed map[string]struct{}, project string) bool {
	if allowed == nil {
		return true
	}
	project = strings.TrimSpace(project)
	if project == "" {
		return false
	}
	_, ok := allowed[project]
	return ok
}

// newSearchGroup ranks one kind and applies the cap, remembering the pre-cap
// total so the page can say what it is not showing.
func newSearchGroup(kind, label string, hits []searchHit) searchGroup {
	sortSearchHits(hits)
	g := searchGroup{Kind: kind, Label: label, Total: len(hits), Hits: hits}
	if len(hits) > searchKindCap {
		g.Hits = hits[:searchKindCap]
		g.Capped = true
	}
	return g
}

// dedupeSearchHits folds rows that name the same thing, keeping the strongest
// match and, at equal strength, the one whose unit was touched most recently.
// Input order is otherwise preserved so ranking stays the sorter's job.
// A hit with no id is never folded — an unidentified row is not a duplicate of
// anything, and dropping it would hide it.
func dedupeSearchHits(hits []searchHit) []searchHit {
	if len(hits) < 2 {
		return hits
	}
	at := make(map[string]int, len(hits))
	out := make([]searchHit, 0, len(hits))
	for _, h := range hits {
		if h.id == "" {
			out = append(out, h)
			continue
		}
		i, seen := at[h.id]
		if !seen {
			at[h.id] = len(out)
			out = append(out, h)
			continue
		}
		if h.score > out[i].score || (h.score == out[i].score && h.when > out[i].when) {
			out[i] = h
		}
	}
	return out
}

// sortSearchHits orders by match strength, then recency, then id.
func sortSearchHits(hits []searchHit) {
	slices.SortStableFunc(hits, func(a, b searchHit) int {
		if a.score != b.score {
			return b.score - a.score
		}
		switch {
		case a.when == b.when:
		case a.when == "":
			return 1
		case b.when == "":
			return -1
		case a.when > b.when:
			return -1
		default:
			return 1
		}
		return strings.Compare(a.id, b.id)
	})
}

// fieldScore scores one field against an already-lowercased needle.
func fieldScore(field, needle string) int {
	f := strings.ToLower(strings.TrimSpace(field))
	if f == "" || needle == "" {
		return 0
	}
	switch {
	case f == needle:
		return scoreExact
	case strings.HasPrefix(f, needle):
		return scorePrefix
	case strings.Contains(f, needle):
		return scoreSub
	}
	return 0
}

// bestFieldScore is the strongest match across fields of one weight class.
func bestFieldScore(needle string, fields ...string) int {
	best := 0
	for _, f := range fields {
		if sc := fieldScore(f, needle); sc > best {
			best = sc
		}
	}
	return best
}

// refScore matches the name of a pull request or an issue, with its owner or
// without: "webapp#128", and also "webapp 128" and "webapp #128".
func refScore(owner, repo, num, needle string) int {
	if owner == "" || repo == "" || num == "" {
		return 0
	}
	best := 0
	for _, sep := range []string{"#", " ", " #"} {
		name := repo + sep + num
		best = max(best, bestFieldScore(needle, name, owner+"/"+name))
	}
	return best
}

// weakContains is the fallback class: the needle appears somewhere in a field
// nobody searches *for* (an author email, a branch name). Enough to surface the
// row, never enough to outrank an identity match.
func weakContains(needle string, fields ...string) bool {
	for _, f := range fields {
		if f == "" {
			continue
		}
		if strings.Contains(strings.ToLower(f), needle) {
			return true
		}
	}
	return false
}

// ── Session store hits ───────────────────────────────────────────────────

// caseSearchHit matches a case on its two quotable ids and its title.
//
// CaseKey and CustomerRef are deliberately both searched and deliberately not
// the same thing: the key is ours to mint, the customer ref is theirs (ZD-4821)
// and is what support has in front of them when they come looking.
func caseSearchHit(threadID string, e sessionstore.Entry, needle, back string) (searchHit, bool) {
	title := caseSearchTitle(e)
	score := bestFieldScore(needle, e.CaseKey, e.CustomerRef, threadID)
	if sc := bestFieldScore(needle, title, e.Goal); sc > score {
		score = sc
	}
	if score == 0 && weakContains(needle, e.CustomerUpdate, e.ReporterName, e.EngineerName, e.OwnerName) {
		score = scoreWeak
	}
	if score == 0 {
		return searchHit{}, false
	}
	detail := []string{}
	if p := e.CasePhase(); p != "" {
		detail = append(detail, p)
	}
	if sev := strings.TrimSpace(e.Severity); sev != "" {
		detail = append(detail, sev)
	}
	if ref := strings.TrimSpace(e.CustomerRef); ref != "" {
		detail = append(detail, "ref "+ref)
	}
	mono := strings.TrimSpace(e.CaseKey)
	if mono == "" {
		mono = threadID
	}
	return searchHit{
		Kind:    searchKindCase,
		Title:   title,
		Detail:  strings.Join(detail, ", "),
		Mono:    mono,
		Project: e.Project,
		Badge:   "case",
		Href:    sessionSearchHref(threadID, e.Project, back),
		score:   score,
		when:    e.UpdatedAt,
		id:      threadID,
	}, true
}

// caseSearchTitle mirrors the board's title rule: the external-safe title, else
// the goal, else a placeholder — a case with no title still has to be clickable.
func caseSearchTitle(e sessionstore.Entry) string {
	if t := strings.TrimSpace(e.CustomerTitle); t != "" {
		return t
	}
	if g := strings.TrimSpace(e.Goal); g != "" {
		return g
	}
	return "(untitled case)"
}

// sessionSearchHit matches a non-case work unit on goal, label and thread id.
func sessionSearchHit(threadID string, e sessionstore.Entry, needle, back string) (searchHit, bool) {
	score := bestFieldScore(needle, threadID, e.Label)
	if sc := fieldScore(e.Goal, needle); sc > score {
		score = sc
	}
	if score == 0 && weakContains(needle, e.OwnerName, e.LastUser, e.WorktreeBranch, e.Mode) {
		score = scoreWeak
	}
	if score == 0 {
		return searchHit{}, false
	}
	title := strings.TrimSpace(e.Goal)
	if title == "" {
		title = threadID
	}
	detail := []string{}
	if lab := strings.TrimSpace(e.Label); lab != "" {
		detail = append(detail, lab)
	}
	if owner := strings.TrimSpace(e.OwnerName); owner != "" {
		detail = append(detail, owner)
	}
	return searchHit{
		Kind:    searchKindSession,
		Title:   title,
		Detail:  strings.Join(detail, ", "),
		Mono:    threadID,
		Project: e.Project,
		Badge:   "session",
		Href:    sessionSearchHref(threadID, e.Project, back),
		score:   score,
		when:    e.UpdatedAt,
		id:      threadID,
	}, true
}

// prSearchHits matches the PRs tracked on one unit. "#42", "42", the title, and
// owner/repo all resolve, because all four are how a PR gets referred to.
func prSearchHits(e sessionstore.Entry, needle string) []searchHit {
	var out []searchHit
	for _, pr := range e.PRs {
		num := ""
		if pr.Number > 0 {
			num = strconv.Itoa(pr.Number)
		}
		score := bestFieldScore(needle, num, "#"+num, pr.RepoSlug())
		score = max(score, refScore(pr.Owner, pr.Repo, num, needle), fieldScore(pr.Title, needle))
		if score == 0 && weakContains(needle, pr.URL, pr.HeadRef, pr.HeadSHA) {
			score = scoreWeak
		}
		if score == 0 {
			continue
		}
		title := strings.TrimSpace(pr.Title)
		if title == "" {
			title = "PR #" + num
		}
		detail := []string{}
		if slug := pr.RepoSlug(); slug != "" {
			detail = append(detail, slug)
		}
		if st := strings.TrimSpace(pr.State); st != "" {
			detail = append(detail, st)
		}
		hit := searchHit{
			Kind:    searchKindPR,
			Title:   title,
			Detail:  strings.Join(detail, ", "),
			Mono:    "#" + num,
			Project: e.Project,
			Badge:   "PR",
			score:   score,
			when:    e.UpdatedAt,
			id:      pr.PRKey(),
			prs:     summaryPRs([]sessionstore.TrackedPR{pr}),
		}
		switch {
		case pr.Owner != "" && pr.Repo != "" && pr.Number > 0:
			hit.Href = prSearchHref(pr.Owner, pr.Repo, pr.Number, e.Project)
		case strings.TrimSpace(pr.URL) != "":
			hit.Href, hit.External = pr.URL, true
		default:
			// Nothing to open: a number with no repo and no URL is not a link.
			continue
		}
		out = append(out, hit)
	}
	return out
}

// issueSearchHits matches tracked GitHub issues, Linear tickets, and ClickUp
// tasks. Linear/ClickUp display ids are quotable the way case keys are.
func issueSearchHits(e sessionstore.Entry, needle string) []searchHit {
	var out []searchHit
	for _, iss := range e.Issues {
		num := ""
		if iss.Number > 0 {
			num = strconv.Itoa(iss.Number)
		}
		slug := ""
		if iss.Owner != "" && iss.Repo != "" {
			slug = iss.Owner + "/" + iss.Repo
		}
		cuCustom := sessionstore.NormalizeClickUpCustomID(iss.CustomID)
		cuNative := strings.TrimSpace(iss.ClickUpID)
		score := bestFieldScore(needle, iss.Identifier, num, "#"+num, slug, cuCustom, cuNative)
		score = max(score, refScore(iss.Owner, iss.Repo, num, needle), fieldScore(iss.Title, needle))
		if score == 0 && weakContains(needle, iss.URL, iss.TeamKey, iss.State, iss.ListID) {
			score = scoreWeak
		}
		if score == 0 {
			continue
		}
		title := strings.TrimSpace(iss.Title)
		detail := []string{}
		if slug != "" {
			detail = append(detail, slug)
		}
		if st := strings.TrimSpace(iss.State); st != "" {
			detail = append(detail, st)
		}
		hit := searchHit{
			Kind:    searchKindIssue,
			Project: e.Project,
			Detail:  strings.Join(detail, ", "),
			score:   score,
			when:    e.UpdatedAt,
			id:      iss.IssueKey(),
		}
		switch {
		case iss.IsClickUp():
			hit.Badge = "ClickUp"
			hit.Mono = cuCustom
			if hit.Mono == "" {
				hit.Mono = cuNative
			}
			if title == "" {
				title = hit.Mono
			}
		case iss.IsLinear():
			hit.Badge = "Linear"
			hit.Mono = strings.TrimSpace(iss.Identifier)
			if title == "" {
				title = hit.Mono
			}
		default:
			hit.Badge = "issue"
			hit.Mono = "#" + num
			if title == "" {
				title = "Issue #" + num
			}
		}
		href, ext := trackedIssueWebLink(e.Project, iss)
		if href == "" {
			continue
		}
		hit.Href, hit.External = href, ext
		hit.Title = title
		out = append(out, hit)
	}
	return out
}

// ── Commits ──────────────────────────────────────────────────────────────

// commitScore matches a sha (full or a prefix long enough to mean it), the
// subject, or the author.
func commitScore(c ghpr.CommitSummary, needle string) int {
	sha := strings.ToLower(strings.TrimSpace(c.SHA))
	if sha != "" && len(needle) >= 4 && strings.HasPrefix(sha, needle) {
		return scoreExact
	}
	if sc := fieldScore(c.Subject, needle); sc > 0 {
		return sc
	}
	if weakContains(needle, c.AuthorName, c.AuthorEmail) {
		return scoreWeak
	}
	return 0
}

// ── Hrefs ────────────────────────────────────────────────────────────────

// searchBackHref is the provenance this page stamps on the session links it
// renders, so a client can send the reader back to the search.
func searchBackHref(q, project string) string {
	v := url.Values{}
	if q != "" {
		v.Set("q", q)
	}
	if project != "" {
		v.Set("project", project)
	}
	if len(v) == 0 {
		return "/search"
	}
	return "/search?" + v.Encode()
}

func sessionSearchHref(threadID, project, back string) string {
	v := url.Values{}
	if project != "" {
		v.Set("project", project)
	}
	if back != "" {
		v.Set("back", back)
	}
	out := "/sessions/" + url.PathEscape(threadID)
	if len(v) == 0 {
		return out
	}
	return out + "?" + v.Encode()
}

func prSearchHref(owner, repo string, number int, project string) string {
	out := "/prs/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) + "/" + strconv.Itoa(number)
	if project != "" {
		out += "?project=" + url.QueryEscape(project)
	}
	return out
}

func issueSearchHref(project string, number int, owner, repo string) string {
	out := "/projects/" + url.PathEscape(project) + "/issues/" + strconv.Itoa(number)
	v := url.Values{}
	if owner != "" {
		v.Set("owner", owner)
	}
	if repo != "" {
		v.Set("repo", repo)
	}
	if len(v) == 0 {
		return out
	}
	return out + "?" + v.Encode()
}

// trackedIssueHref is the in-app detail URL for a bound issue. Empty when
// there is no local page to open (callers then fall back to the provider URL).
func trackedIssueHref(project string, iss sessionstore.TrackedIssue) string {
	project = strings.TrimSpace(project)
	if project == "" {
		return ""
	}
	switch {
	case iss.IsClickUp():
		ref := sessionstore.NormalizeClickUpCustomID(iss.CustomID)
		if ref == "" {
			ref = strings.TrimSpace(iss.ClickUpID)
		}
		if ref == "" {
			return ""
		}
		return "/projects/" + url.PathEscape(project) + "/clickup/" + url.PathEscape(ref)
	case iss.IsLinear():
		id := strings.TrimSpace(iss.Identifier)
		if id == "" {
			return ""
		}
		return "/projects/" + url.PathEscape(project) + "/linear/" + url.PathEscape(id)
	default:
		if iss.Number <= 0 {
			return ""
		}
		return issueSearchHref(project, iss.Number, iss.Owner, iss.Repo)
	}
}

// trackedIssueWebLink prefers the in-app page and falls back to the provider URL.
func trackedIssueWebLink(project string, iss sessionstore.TrackedIssue) (href string, external bool) {
	if href := trackedIssueHref(project, iss); href != "" {
		return href, false
	}
	if u := strings.TrimSpace(iss.URL); u != "" {
		return u, true
	}
	return "", false
}

func commitSearchHref(project, sha, owner, repo string) string {
	out := "/projects/" + url.PathEscape(project) + "/commits/" + url.PathEscape(sha)
	v := url.Values{}
	if owner != "" {
		v.Set("owner", owner)
	}
	if repo != "" {
		v.Set("repo", repo)
	}
	if len(v) == 0 {
		return out
	}
	return out + "?" + v.Encode()
}
