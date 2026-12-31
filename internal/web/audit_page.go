package web

import (
	"cmp"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/config"
)

const (
	auditPageRows    = 50
	auditPageRowsMax = 200
	// A row is shown whole up to these. What someone put in it is not known.
	auditDetailRunes  = 2000
	auditDetailFields = 60
	auditAboutRunes   = 120
)

// auditRequireAdmin refuses everyone but a web admin, as the settings do. With web
// auth off, everyone who reaches the server is one. The log is for people in a
// browser or the iOS app: no MCP tool reads it, because an agent that did would
// learn what everyone does in every project.
func (s *Server) auditRequireAdmin(w http.ResponseWriter, p userMCPPrincipal) bool {
	err := s.userMCPRequireAdmin(p)
	if err == nil && p.ReadOnly {
		err = errUserMCPForbidden
	}
	if err != nil {
		s.auditUserP(p, audit.ActionAccessDeny, err, map[string]any{"page": "audit", "reason": "forbidden"})
		s.writeUserAPIResult(w, err, nil)
		return false
	}
	return true
}

// userAPIAuditList serves one page of the audit log, newest first.
func (s *Server) userAPIAuditList(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	if !s.auditRequireAdmin(w, p) {
		return
	}
	bad := func(msg string) { writeUserAPIError(w, http.StatusBadRequest, "invalid_request", msg) }
	get := func(key string) string { return strings.TrimSpace(r.URL.Query().Get(key)) }

	q := audit.Query{Cursor: get("cursor"), Limit: auditPageRows, Roots: s.hostRoots()}
	for key, at := range map[string]*time.Time{"since": &q.Since, "before": &q.Before} {
		if raw := get(key); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				bad(key + " must be a time such as 2026-01-31T00:00:00Z")
				return
			}
			*at = t.UTC()
		}
	}
	if raw := get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			bad("limit must be a number above 0")
			return
		}
		q.Limit = min(n, auditPageRowsMax)
	}
	kind := get("kind")
	if kind != "" && !slices.ContainsFunc(audit.Kinds(), func(k audit.Kind) bool { return k.Key == kind }) {
		bad("unknown kind of action")
		return
	}
	project := get("project")
	problems := get("problems") == "1"
	who := s.auditDirectory()
	var actors []string
	if id := get("person"); id != "" {
		actors = s.auditLoginsOf(id)
	}
	q.Match = func(ev audit.Event) bool {
		return (!problems || !ev.OK) &&
			(kind == "" || audit.KindOf(ev.Action) == kind) &&
			(actors == nil || slices.Contains(actors, config.NormalizeActorID(ev.Actor))) &&
			(project == "" || who.project(ev) == project)
	}
	page, err := s.audit.Read(r.Context(), q)
	if errors.Is(err, audit.ErrBadCursor) {
		bad("unknown place in the log")
		return
	}
	if err != nil {
		s.auditReadFailed(w, err)
		return
	}

	rows := make([]map[string]any, 0, len(page.Rows))
	for _, row := range page.Rows {
		rows = append(rows, s.auditRowJSON(row, who))
	}
	kindRows := []map[string]any{}
	for _, k := range audit.Kinds() {
		kindRows = append(kindRows, map[string]any{"key": k.Key, "label": k.Label})
	}
	out := map[string]any{
		"rows": rows, "next": page.Next, "limited": page.Limited, "unreadable": page.Unreadable,
		"kinds": kindRows, "people": who.people(s),
	}
	if !page.Reached.IsZero() {
		out["reached"] = page.Reached.UTC().Format(time.RFC3339)
	}
	writeUserAPIJSON(w, http.StatusOK, out)
}

// userAPIAuditGet serves one row with its details.
func (s *Server) userAPIAuditGet(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	if !s.auditRequireAdmin(w, p) {
		return
	}
	row, ok, err := s.audit.Get(r.PathValue("id"), s.hostRoots())
	if err != nil && !errors.Is(err, audit.ErrBadCursor) {
		s.auditReadFailed(w, err)
		return
	}
	if !ok {
		s.writeUserAPIResult(w, errUserMCPNotFound, nil)
		return
	}
	who := s.auditDirectory()
	out := s.auditRowJSON(row, who)
	out["role"] = row.Role
	out["error"] = truncateRunes(row.Error, auditDetailRunes)
	details := []map[string]any{}
	for _, name := range slices.Sorted(maps.Keys(row.Detail)) {
		if len(details) == auditDetailFields {
			out["detailsCut"] = true
			break
		}
		if text := auditValue(row.Detail[name]); text != "" {
			details = append(details, map[string]any{"name": truncateRunes(name, auditAboutRunes), "value": truncateRunes(text, auditDetailRunes)})
		}
	}
	out["details"] = details
	if id := auditValue(row.Detail["threadId"]); id != "" && s.sessions != nil {
		if ent, ok := s.sessions.Get(id); ok && ent.ReadableBy(p.ActorID) {
			out["sessionId"] = id
		}
	}
	writeUserAPIJSON(w, http.StatusOK, out)
}

// auditReadFailed answers without the error, which names a file on the host.
func (s *Server) auditReadFailed(w http.ResponseWriter, err error) {
	log.Printf("warn: read audit log: %v", err)
	writeUserAPIError(w, http.StatusInternalServerError, "internal", "could not read the audit log")
}

func (s *Server) auditRowJSON(row audit.Row, who auditDirectory) map[string]any {
	return map[string]any{
		"id": row.ID, "time": row.Time.UTC().Format(time.RFC3339Nano),
		"action": row.Action, "label": audit.Label(row.Action), "outcome": string(row.Outcome()),
		"actor": row.Actor, "actorName": s.auditName(who, row.Actor),
		"project": who.project(row.Event), "about": auditAbout(row.Event),
	}
}

// hostRoots are the folders that no text for a page may name, longest first so
// that a folder inside another goes as a whole.
func (s *Server) hostRoots() []string {
	snap := s.cfg.Snapshot()
	var roots []string
	add := func(p string) {
		if p == "" {
			return
		}
		// A relative "data" is an ordinary word. What a tool prints is the
		// absolute path.
		if abs, err := filepath.Abs(p); err == nil {
			roots = append(roots, abs)
		}
	}
	add(s.cfg.DataDir)
	add(snap.WorktreesRoot)
	for _, p := range snap.Projects {
		add(p.Path)
	}
	slices.SortFunc(roots, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	return roots
}

// auditDirectory is what the server knows without asking Discord: a page can hold
// many ids that nobody knows, such as strangers who tried to sign in.
type auditDirectory struct {
	names    map[string]string // normalized actor id to name
	projects map[string]string // session id to project
}

func (s *Server) auditDirectory() auditDirectory {
	d := auditDirectory{names: map[string]string{}, projects: map[string]string{}}
	add := func(id, name string) {
		id, name = config.NormalizeActorID(id), strings.TrimSpace(name)
		if id != "" && name != "" && d.names[id] == "" {
			d.names[id] = name
		}
	}
	if s.webUsers != nil {
		for id, name := range s.webUsers.displayNames() {
			add(id, name)
		}
	}
	if s.webSessions != nil {
		for id, name := range s.webSessions.displayNames() {
			add(id, name)
		}
	}
	if s.sessions != nil {
		for _, listed := range s.sessions.List() {
			e := listed.Entry
			d.projects[listed.ThreadID] = e.Project
			add(e.OwnerID, e.OwnerName)
			if !strings.HasPrefix(e.CreatedBy, "web:") {
				add(e.CreatedBy, e.CreatedByName)
			}
		}
	}
	return d
}

// project is the project a row is about. Settings call it name, and some session
// rows have only the session.
func (d auditDirectory) project(ev audit.Event) string {
	if p := auditValue(ev.Detail["project"]); p != "" {
		return p
	}
	if audit.KindOf(ev.Action) == "settings" {
		return auditValue(ev.Detail["name"])
	}
	return d.projects[auditValue(ev.Detail["threadId"])]
}

// people lists the accounts with a known name, for the filter.
func (d auditDirectory) people(s *Server) []map[string]any {
	names := map[string]string{}
	for id, name := range d.names {
		account := config.NormalizeActorID(s.identity.Canonical(id))
		if id == account || names[account] == "" {
			names[account] = name
		}
	}
	ids := slices.SortedFunc(maps.Keys(names), func(a, b string) int {
		return cmp.Or(cmp.Compare(strings.ToLower(names[a]), strings.ToLower(names[b])), cmp.Compare(a, b))
	})
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, map[string]any{"id": id, "name": names[id]})
	}
	return out
}

func (s *Server) auditName(d auditDirectory, actor string) string {
	id := config.NormalizeActorID(actor)
	if name := d.names[id]; name != "" {
		return name
	}
	return d.names[config.NormalizeActorID(s.identity.Canonical(actor))]
}

// auditLoginsOf is every id that rows of this person can carry: what they did
// before they linked a login is under that login.
func (s *Server) auditLoginsOf(id string) []string {
	account := s.identity.Canonical(id)
	out := []string{config.NormalizeActorID(id), config.NormalizeActorID(account)}
	for _, alias := range s.identity.AliasesOf(account) {
		out = append(out, config.NormalizeActorID(alias))
	}
	return out
}

// auditAbout names the thing an action was done to, in a few words.
func auditAbout(ev audit.Event) string {
	d := func(key string) string { return auditValue(ev.Detail[key]) }
	join := func(parts ...string) string {
		return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), " ")
	}
	var about string
	switch audit.KindOf(ev.Action) {
	case "prs", "issues":
		number := cmp.Or(d("number"), d("issue"))
		repo := d("repo")
		if owner := d("owner"); owner != "" && repo != "" && !strings.Contains(repo, "/") {
			repo = owner + "/" + repo
		}
		if number != "" {
			about = repo + "#" + number
		} else {
			about = cmp.Or(d("pr"), repo)
		}
	case "cases":
		about = d("caseKey")
	case "deploys":
		about = cmp.Or(join(d("service"), d("env")), d("workflow"))
	case "git":
		about = cmp.Or(d("target"), d("branch"))
	case "settings":
		about = cmp.Or(d("section"), d("repo"), d("key"), d("env"))
	case "files":
		about = cmp.Or(d("path"), d("object"), d("key"), d("name"))
	case "notes":
		about = d("name")
	case "sessions":
		about = strings.ReplaceAll(cmp.Or(d("label"), d("kind")), "_", " ")
	}
	return truncateRunes(about, auditAboutRunes)
}

// auditValue is one detail as plain text. It is never read as Markdown or HTML.
func auditValue(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	case bool:
		return strconv.FormatBool(t)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case []any:
		if !slices.ContainsFunc(t, func(x any) bool { _, plain := x.(string); return !plain }) {
			parts := make([]string, len(t))
			for i, x := range t {
				parts[i] = auditValue(x)
			}
			return strings.Join(parts, ", ")
		}
	}
	raw, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(raw)
}
