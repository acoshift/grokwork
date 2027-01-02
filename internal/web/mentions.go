package web

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/ghpr"
)

// What a message about a project may name, for the list that opens while somebody types.
// The app reads it once and searches in it, so that typing waits for nothing.

const (
	maxMentionPRs      = 300
	maxMentionSessions = 60 // and as many cases
)

type mentionRow struct {
	Kind string `json:"kind"` // pr, case, session, skill, file
	// Insert is what goes into the message, in a form that becomes a link there.
	Insert string `json:"insert"`
	// Ref is what the row shows as its id, and is searched with the title.
	Ref    string `json:"ref,omitempty"`
	Title  string `json:"title"`
	Status string `json:"status,omitempty"`
	Tone   string `json:"tone,omitempty"`
}

func (s *Server) userAPIMentions(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project, err := s.userMCPOpsProject(p, r.PathValue("project"))
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	catalog, _ := s.cfg.ProjectRepoCatalogWith(r.Context(), project, nil)
	rows := s.mentionPRs(project, catalog)
	var cases, sessions []mentionRow
	for _, l := range s.sessions.List() { // newest first
		if l.Project != project || l.OwnerOnly() || l.IsImportedPR() || !s.userMCPCanSee(p, l.Entry, project) {
			continue
		}
		title := mentionTitle(cmp.Or(l.CustomerTitle, l.Goal))
		switch {
		case l.IsCase() && l.CaseKey != "":
			if len(cases) < maxMentionSessions {
				status := caseStatus(l.Entry, s.bot.CaseSLAFor(l.Entry).Breached)
				cases = append(cases, mentionRow{Kind: "case", Insert: "[" + l.CaseKey + "](/c/" + url.PathEscape(l.CaseKey) + ")", Ref: l.CaseKey, Title: title, Status: status, Tone: refTones[status]})
			}
		case title != "" && len(sessions) < maxMentionSessions:
			rd := refReader{s: s, p: p}
			info, _ := rd.session(l.ThreadID)
			sessions = append(sessions, mentionRow{Kind: "session", Insert: "[" + mentionLinkText(title) + "](/sessions/" + url.PathEscape(l.ThreadID) + ")", Title: title, Status: info.Status, Tone: info.Tone})
		}
	}
	rows = append(append(rows, cases...), sessions...)
	s.writeUserAPIResult(w, nil, map[string]any{"rows": rows, "repos": len(catalog)})
}

// userAPIProjectSkills lists the skills that a message can name with a slash. They are for
// those who can start a run with them.
func (s *Server) userAPIProjectSkills(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project, err := s.userMCPOpsProject(p, r.PathValue("project"))
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	rows := []mentionRow{}
	if config.RoleAtLeast(p.Role, config.WebRoleMember) {
		for _, sk := range s.bot.ProjectSkills(project) {
			name := "/" + sk.Name
			rows = append(rows, mentionRow{Kind: "skill", Insert: name, Ref: name, Title: sk.Description, Status: sk.From})
		}
	}
	s.writeUserAPIResult(w, nil, map[string]any{"rows": rows})
}

// mentionPRs lists the project's pull requests, the open ones first and then the newest.
func (s *Server) mentionPRs(project string, catalog []config.GitHubRepoRef) []mentionRow {
	names := map[string]int{}
	for _, c := range catalog {
		names[strings.ToLower(c.Repo)]++
	}
	known, _ := s.bot.KnownGitHubRefs([]string{project})
	prs := make([]bot.ShipPRRow, 0, len(known))
	for _, r := range known {
		if slices.ContainsFunc(catalog, func(c config.GitHubRepoRef) bool {
			return strings.EqualFold(c.Owner, r.GHOwner) && strings.EqualFold(c.Repo, r.GHRepo)
		}) {
			prs = append(prs, r)
		}
	}
	ended := func(r bot.ShipPRRow) int {
		if ghpr.IsTerminal(r.State) {
			return 1
		}
		return 0
	}
	slices.SortFunc(prs, func(a, b bot.ShipPRRow) int {
		return cmp.Or(cmp.Compare(ended(a), ended(b)), b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.Number, a.Number), strings.Compare(a.GHRepo, b.GHRepo))
	})
	rows := make([]mentionRow, 0, min(len(prs), maxMentionPRs))
	for _, r := range prs[:min(len(prs), maxMentionPRs)] {
		// The shortest name that means this one and no other. See refs.go.
		name := ""
		switch {
		case names[strings.ToLower(r.GHRepo)] > 1:
			name = r.GHOwner + "/" + r.GHRepo
		case len(catalog) > 1:
			name = r.GHRepo
		}
		ref := name + "#" + strconv.Itoa(r.Number)
		status := bot.ShipRowStatus(r)
		rows = append(rows, mentionRow{Kind: "pr", Insert: ref, Ref: ref, Title: r.Title, Status: status, Tone: refTones[status]})
	}
	return rows
}

// mentionTitle is the first line of a goal, which can be a whole prompt.
func mentionTitle(goal string) string {
	for line := range strings.Lines(goal) {
		if line = strings.TrimSpace(strings.TrimLeft(line, "# ")); line != "" {
			return cutTitle(line, 100)
		}
	}
	return ""
}

// mentionLinkText is a title that cannot end the Markdown link it is in.
func mentionLinkText(title string) string {
	return cutTitle(strings.NewReplacer("[", "(", "]", ")", "`", "", `\`, "").Replace(title), 60)
}

func cutTitle(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}
