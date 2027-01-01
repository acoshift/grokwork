package web

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/acoshift/grokwork/internal/bot"
	"github.com/acoshift/grokwork/internal/checks"
	"github.com/acoshift/grokwork/internal/config"
	"github.com/acoshift/grokwork/internal/deploy"
	"github.com/acoshift/grokwork/internal/ghpr"
	"github.com/acoshift/grokwork/internal/sessionstore"
)

// The web app shows the current status beside links in what agents and people write,
// and turns a plain "#42" into a link when it can tell what it is. This file answers
// both. A reference the viewer may not see is left out, exactly like one that does not
// exist: a chip must not tell anybody that something is there.

const (
	maxRefs     = 200
	maxRefLen   = 200
	refsTimeout = 15 * time.Second
	refCacheMax = 5000
)

// refInfo is what a link points to. Status is empty for something without one.
type refInfo struct {
	// Key is the same for every way to write one thing, such as #42 and web#42.
	Key    string `json:"key"`
	Kind   string `json:"kind"` // pr, issue, session, case, deploy, checks, actions
	Status string `json:"status,omitempty"`
	Tone   string `json:"tone,omitempty"`
	Title  string `json:"title,omitempty"`
	Href   string `json:"href,omitempty"` // for a number without a link
	// Missing means that the repository has no such number or run.
	Missing bool `json:"missing,omitempty"`
}

// refTones has the colors of Status.svelte. What is not here is neutral.
var refTones = map[string]string{
	"Merged": "merged", "Merging": "active",
	"Conflicts": "warning", "Checks failed": "bad", "Changes requested": "bad", "Checks running": "active", "Ready to merge": "good", "Open": "good",
	"Running": "active", "In progress": "active", "Needs review": "warning", "Blocked": "bad", "Done": "good",
	"Overdue": "bad", "Investigating": "active", "Fixing": "active", "Shipping": "active", "Answered": "good", "Resolved": "good",
	"Waiting": "warning", "Live": "good", "Passed": "good", "Failed": "bad", "Not found": "warning",
}

// A number is [~][[owner/]repo]#n. ~ asks only for what grokwork knows already, because
// "#3" in a sentence is often the third of something.
var refNumberRE = regexp.MustCompile(`^(~?)(?:(?:([\w.-]+)/)?([\w.-]+))?#(\d{1,7})$`)

type refGitHub struct {
	ref  ghpr.Ref
	run  ghpr.RunState
	till time.Time
}

// refCache keeps what GitHub said for a short time. Every open page asks again on each
// change, and most of what it shows is merged long ago.
type refCache struct {
	mu   sync.Mutex
	all  map[string]refGitHub
	busy sync.Map // repository → *sync.Mutex, so that two pages do not ask the same
}

func (c *refCache) get(key string) (refGitHub, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.all[key]
	return v, ok && time.Now().Before(v.till)
}

func (c *refCache) put(key string, v refGitHub, keep time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.all) >= refCacheMax {
		now := time.Now()
		for k, old := range c.all {
			if now.After(old.till) {
				delete(c.all, k)
			}
		}
		if len(c.all) >= refCacheMax {
			clear(c.all)
		}
	}
	if c.all == nil {
		c.all = map[string]refGitHub{}
	}
	v.till = time.Now().Add(keep)
	c.all[key] = v
}

func (c *refCache) lock(repo string) (unlock func()) {
	v, _ := c.busy.LoadOrStore(repo, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// refReader answers one request.
type refReader struct {
	s       *Server
	p       userMCPPrincipal
	project string // the page's project, or empty
	visible []string
	repos   map[string]refRepo
	// The rest is read once, when the first number asks for it.
	known  bool
	prs    map[string]bot.ShipPRRow
	issues map[string]bool
}

type refRepo struct {
	config.GitHubRepoRef
	project string
}

// userAPIRefs takes refs and answers for those it can. What GitHub has to be asked for
// comes back in pending, so that nothing waits for it, and a second request with wait
// reads it. An open pull request is in both.
func (s *Server) userAPIRefs(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	args, ok := s.userAPIBody(w, r)
	if !ok {
		return
	}
	list, _ := args["refs"].([]any)
	if len(list) > maxRefs {
		writeUserAPIError(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("at most %d refs at once", maxRefs))
		return
	}
	wait, _ := args["wait"].(bool)
	rd := &refReader{s: s, p: p, visible: s.cfg.ProjectsVisibleTo(p.ActorID, p.Role), repos: map[string]refRepo{}}
	if project, err := s.userMCPOpsProject(p, argString(args, "project")); err == nil {
		rd.project = project
	}
	found := map[string]refInfo{}
	pending := map[string]refAsk{}
	for _, v := range list {
		ref, _ := v.(string)
		if ref == "" || len(ref) > maxRefLen {
			continue
		}
		info, ask, ok := rd.read(r.Context(), ref)
		if ok {
			found[ref] = info
		}
		if ask.repo.Repo != "" {
			pending[ref] = ask
		}
	}
	later := []string{}
	if wait && len(pending) > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), refsTimeout)
		defer cancel()
		s.askGitHubRefs(ctx, pending)
		for ref := range pending {
			if info, _, ok := rd.read(ctx, ref); ok {
				found[ref] = info
			}
		}
	} else {
		for ref := range pending {
			later = append(later, ref)
		}
	}
	s.writeUserAPIResult(w, nil, map[string]any{"refs": found, "pending": later})
}

// userAPIRepos lists the repositories of every project that the caller can see. The app
// opens their pull requests itself, in place of GitHub's page.
func (s *Server) userAPIRepos(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	seen := map[string]bool{}
	all := []config.GitHubRepoRef{}
	for _, project := range s.cfg.ProjectsVisibleTo(p.ActorID, p.Role) {
		catalog, err := s.cfg.ProjectRepoCatalogWith(r.Context(), project, nil)
		if err != nil {
			continue
		}
		for _, c := range catalog {
			if key := strings.ToLower(c.Slug()); !seen[key] {
				seen[key] = true
				all = append(all, c)
			}
		}
	}
	s.writeUserAPIResult(w, nil, map[string]any{"repos": userMCPCatalogReposJSON(all)})
}

// refAsk is what GitHub has to be asked: a number, or a run.
type refAsk struct {
	repo refRepo
	n    int
	run  int64
}

func (a refAsk) key() string {
	if a.run > 0 {
		return strings.ToLower(a.repo.Slug()) + "/runs/" + strconv.FormatInt(a.run, 10)
	}
	return bot.GitHubKey(a.repo.Owner, a.repo.Repo, a.n)
}

// read answers ref from what is here. With a repository in ask, GitHub knows it, or for
// a pull request that has an answer, may know something newer.
func (rd *refReader) read(ctx context.Context, ref string) (info refInfo, ask refAsk, ok bool) {
	if m := refNumberRE.FindStringSubmatch(ref); m != nil {
		n, _ := strconv.Atoi(m[4])
		repo, ok := rd.repo(ctx, m[2], m[3])
		if !ok || n <= 0 {
			return refInfo{}, refAsk{}, false
		}
		return rd.number(repo, n, m[1] != "")
	}
	kind, rest, _ := strings.Cut(ref, ":")
	switch kind {
	case "session":
		info, ok = rd.session(rest)
	case "case":
		info, ok = rd.caseOf(rest)
	case "deploy":
		info, ok = rd.deploy(rest)
	case "checks":
		info, ok = rd.checks(rest)
	case "actions":
		return rd.actions(ctx, rest)
	}
	return info, refAsk{}, ok
}

// repo finds a repository among those of the projects that the viewer can see. Without
// an owner it has to be the page's project, and without a name its only repository.
func (rd *refReader) repo(ctx context.Context, owner, name string) (refRepo, bool) {
	key := strings.ToLower(owner + "/" + name)
	if r, ok := rd.repos[key]; ok {
		return r, r.Repo != ""
	}
	match := func(project string) (out refRepo) {
		if project == "" {
			return refRepo{}
		}
		catalog, err := rd.s.cfg.ProjectRepoCatalogWith(ctx, project, nil)
		if err != nil {
			return refRepo{}
		}
		for _, c := range catalog {
			if name != "" && !strings.EqualFold(c.Repo, name) || owner != "" && !strings.EqualFold(c.Owner, owner) {
				continue
			}
			if out.Repo != "" {
				return refRepo{} // could be either
			}
			out = refRepo{c, project}
		}
		return out
	}
	r := match(rd.project)
	if owner != "" {
		for _, project := range rd.visible {
			if r.Repo != "" {
				break
			}
			r = match(project)
		}
	}
	rd.repos[key] = r
	return r, r.Repo != ""
}

func (rd *refReader) number(repo refRepo, n int, onlyKnown bool) (refInfo, refAsk, bool) {
	if !rd.known {
		rd.known = true
		rd.prs, rd.issues = rd.s.bot.KnownGitHubRefs(rd.visible)
	}
	key := bot.GitHubKey(repo.Owner, repo.Repo, n)
	ask := refAsk{repo: repo, n: n}
	got, ok := rd.s.refs.get(ask.key())
	if row, tracked := rd.prs[key]; tracked {
		if ghpr.IsTerminal(row.RawState) {
			return prRef(repo, n, row), refAsk{}, true
		}
		// The poller reads a quiet one every ten minutes, and none while its session works.
		// Somebody who just merged it on GitHub and comes back should see that.
		if ok {
			if got.ref.IsPR && ghpr.IsTerminal(got.ref.State) {
				row.State = got.ref.State
			}
			ask = refAsk{}
		}
		return prRef(repo, n, row), ask, true
	}
	if onlyKnown && !rd.issues[key] {
		return refInfo{}, refAsk{}, false
	}
	if !ok {
		return refInfo{}, ask, false
	}
	g := got.ref
	switch {
	case g.Missing:
		return refInfo{Key: key, Missing: true, Status: "Not found", Tone: refTones["Not found"]}, refAsk{}, true
	case g.IsPR:
		row := bot.ShipPRRow{State: g.State, Title: g.Title, ChecksFailing: g.ChecksFailing, ChangesRequested: g.ChangesRequested}
		if g.IsDraft && g.State == "OPEN" {
			row.State = "DRAFT"
		}
		if g.Conflicts {
			row.MergeState = "CONFLICTING"
		}
		if g.ChecksPending {
			row.Checks = "…"
		}
		return prRef(repo, n, row), refAsk{}, true
	}
	status := "Open"
	if g.State != "OPEN" {
		status = "Closed"
	}
	return refInfo{
		Key: key, Kind: "issue", Status: status, Tone: refTones[status], Title: g.Title,
		Href: fmt.Sprintf("/projects/%s/issues/%d?repo=%s", url.PathEscape(repo.project), n, url.QueryEscape(repo.Slug())),
	}, refAsk{}, true
}

func prRef(repo refRepo, n int, row bot.ShipPRRow) refInfo {
	status := bot.ShipRowStatus(row)
	return refInfo{
		Key: bot.GitHubKey(repo.Owner, repo.Repo, n), Kind: "pr", Status: status, Tone: refTones[status], Title: row.Title,
		Href: fmt.Sprintf("/prs/%s/%s/%d", repo.Owner, repo.Repo, n),
	}
}

func (rd *refReader) session(id string) (refInfo, bool) {
	e, ok := rd.s.sessions.Get(id)
	if !ok || !rd.s.userMCPCanSee(rd.p, e, e.Project) {
		return refInfo{}, false
	}
	status := ""
	if rt := rd.s.bot.SessionRuntime(id); rt.Running || rt.QueueLen > 0 {
		status = "Running"
	} else if words := strings.ReplaceAll(e.EffectiveLabel(), "_", " "); words != "" {
		status = strings.ToUpper(words[:1]) + words[1:]
	}
	return refInfo{Key: "session:" + id, Kind: "session", Status: status, Tone: refTones[status]}, true
}

// caseOf takes a case key, or the id of its session.
func (rd *refReader) caseOf(key string) (refInfo, bool) {
	id, e, ok := rd.s.bot.FindCaseByKey(key)
	if !ok {
		id = key
		if e, ok = rd.s.sessions.Get(id); !ok || !e.IsCase() {
			return refInfo{}, false
		}
	}
	if !rd.s.userMCPCanSee(rd.p, e, e.Project) {
		return refInfo{}, false
	}
	status := caseStatus(e, rd.s.bot.CaseSLAFor(e).Breached)
	return refInfo{Key: "case:" + cmp.Or(e.CaseKey, id), Kind: "case", Status: status, Tone: refTones[status]}, true
}

func caseStatus(e sessionstore.Entry, late bool) string {
	switch {
	case e.IsCaseClosed() && (e.Resolution == "duplicate" || e.Resolution == "wontfix"):
		return "Closed"
	case e.IsCaseClosed():
		return "Resolved"
	case late:
		return "Overdue"
	}
	switch e.CasePhase() {
	case sessionstore.PhaseInvestigate:
		return "Investigating"
	case sessionstore.PhaseFixing:
		return "Fixing"
	case sessionstore.PhaseShipping:
		return "Shipping"
	case sessionstore.PhaseAnswered:
		return "Answered"
	default:
		return "New"
	}
}

func (rd *refReader) deploy(ref string) (refInfo, bool) {
	project, id, _ := strings.Cut(ref, "/")
	run, err := rd.s.userMCPLoadDeployRun(rd.p, project, id)
	if err != nil {
		return refInfo{}, false
	}
	status := "Failed"
	switch run.Status {
	case deploy.StatusPending:
		status = "Waiting"
	case deploy.StatusRunning, deploy.StatusCancelling:
		status = "Running"
	case deploy.StatusSucceeded:
		if status = "Live"; run.SupersededBy != "" {
			status = "Replaced"
		}
	case deploy.StatusCancelled:
		status = "Cancelled"
	case deploy.StatusSkipped:
		status = "Skipped"
	}
	return refInfo{Key: "deploy:" + id, Kind: "deploy", Status: status, Tone: refTones[status]}, true
}

func (rd *refReader) checks(ref string) (refInfo, bool) {
	project, id, _ := strings.Cut(ref, "/")
	run, err := rd.s.checksRun(rd.p, project, id)
	if err != nil {
		return refInfo{}, false
	}
	status := ""
	switch run.Status {
	case checks.Queued:
		status = "Waiting"
	case checks.Running:
		status = "Running"
	case checks.Passed:
		status = "Passed"
	case checks.Failed:
		status = "Failed"
	case checks.Skipped:
		status = "Skipped"
	default:
		status = "Stopped"
	}
	return refInfo{Key: "checks:" + id, Kind: "checks", Status: status, Tone: refTones[status]}, true
}

// actions takes [owner/repo/]id.
func (rd *refReader) actions(ctx context.Context, ref string) (refInfo, refAsk, bool) {
	slug, last, ok := strings.CutLast(ref, "/")
	if !ok {
		slug, last = "", ref
	}
	id, err := strconv.ParseInt(last, 10, 64)
	owner, name, _ := strings.Cut(slug, "/")
	repo, ok := rd.repo(ctx, owner, name)
	if err != nil || id <= 0 || !ok || slug != "" && name == "" {
		return refInfo{}, refAsk{}, false
	}
	ask := refAsk{repo: repo, run: id}
	got, ok := rd.s.refs.get(ask.key())
	if !ok {
		return refInfo{}, ask, false
	}
	info := refInfo{Key: ask.key(), Kind: "actions", Missing: got.run.Missing}
	switch {
	case info.Missing:
		info.Status = "Not found"
	case got.run.Status != "completed":
		info.Status = "Running"
	case got.run.Conclusion == "success":
		info.Status = "Passed"
	case got.run.Conclusion == "cancelled", got.run.Conclusion == "skipped":
		info.Status = strings.ToUpper(got.run.Conclusion[:1]) + got.run.Conclusion[1:]
	default:
		info.Status = "Failed"
	}
	info.Tone = refTones[info.Status]
	return info, refAsk{}, true
}

// askGitHubRefs reads what is pending into the cache. What GitHub does not answer stays
// out, and its link stays plain.
func (s *Server) askGitHubRefs(ctx context.Context, pending map[string]refAsk) {
	byRepo := map[string]map[string]refAsk{}
	for _, a := range pending {
		slug := strings.ToLower(a.repo.Slug())
		if byRepo[slug] == nil {
			byRepo[slug] = map[string]refAsk{}
		}
		byRepo[slug][a.key()] = a
	}
	var wg sync.WaitGroup
	for slug, asks := range byRepo {
		wg.Go(func() {
			defer s.refs.lock(slug)()
			var repo refRepo
			var numbers []int
			for key, a := range asks {
				repo = a.repo
				if _, ok := s.refs.get(key); ok {
					continue // another page asked meanwhile
				}
				if a.run == 0 {
					numbers = append(numbers, a.n)
					continue
				}
				run, err := ghpr.RunStateWith(ctx, s.ghRun(), repo.Owner, repo.Repo, a.run)
				if err != nil {
					log.Printf("refs: run %d of %s: %v", a.run, slug, err)
					continue
				}
				keep := time.Hour
				if run.Status != "completed" {
					keep = 30 * time.Second
				}
				s.refs.put(key, refGitHub{run: run}, keep)
			}
			if len(numbers) == 0 {
				return
			}
			got, err := ghpr.RefsWith(ctx, s.ghRun(), repo.Owner, repo.Repo, numbers)
			if err != nil {
				log.Printf("refs: %s: %v", slug, err)
			}
			for n, ref := range got {
				keep := 30 * time.Second
				if ghpr.IsTerminal(ref.State) {
					keep = 15 * time.Minute
					if ref.IsPR {
						s.bot.NotePREnded(repo.Owner, repo.Repo, n, ref.State)
					}
				}
				s.refs.put(bot.GitHubKey(repo.Owner, repo.Repo, n), refGitHub{ref: ref}, keep)
			}
		})
	}
	wg.Wait()
}
