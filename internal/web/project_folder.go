package web

import (
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/acoshift/grokwork/internal/audit"
	"github.com/acoshift/grokwork/internal/projfiles"
)

const maxFolderChanges = 100

var errFileExists = errors.New("a file with this name is already here")

// projectFolderFor is the folder whose files a person may look at. Members see
// them, as their sessions do, and only admins change them here.
func (s *Server) projectFolderFor(p userMCPPrincipal, project string, write bool) (root, name string, err error) {
	name, err = s.userMCPOpsProject(p, project)
	if err != nil {
		return "", "", err
	}
	if write {
		if err := s.userMCPRequireAdmin(p); err != nil {
			return "", "", err
		}
	}
	root, ok := s.cfg.ProjectFolder(name)
	if !ok || s.bot == nil || s.bot.ProjectFiles() == nil {
		return "", "", errUserMCPNotFound
	}
	return root, name, nil
}

func (s *Server) userAPIFolderList(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	root, name, err := s.projectFolderFor(p, r.PathValue("project"), false)
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	items, more, err := projfiles.List(root)
	if err != nil {
		err = errors.New("could not read the project folder")
	}
	if items == nil {
		items = []projfiles.Item{}
	}
	s.writeUserAPIResult(w, err, map[string]any{
		"project": name, "files": items, "truncated": more,
		"canWrite": s.userMCPRequireAdmin(p) == nil,
	})
}

// userAPIFolderFile reads a file as it is now, or as a change left it.
func (s *Server) userAPIFolderFile(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	root, _, err := s.projectFolderFor(p, r.PathValue("project"), false)
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	q := r.URL.Query()
	rel, id := q.Get("path"), q.Get("id")
	var data []byte
	if id != "" {
		data, err = s.bot.ProjectFiles().Version(r.Context(), root, id, rel, q.Get("before") == "true")
	} else {
		data, err = readFolderFile(root, rel)
	}
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	ctype := mime.TypeByExtension(path.Ext(rel))
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	out := map[string]any{
		"path": rel, "name": path.Base(rel), "size": len(data), "contentType": ctype,
		"content": base64.StdEncoding.EncodeToString(data),
	}
	if len(data) <= 512<<10 && utf8.Valid(data) && !slices.Contains(data, 0) {
		out["text"] = string(data)
	}
	s.writeUserAPIResult(w, nil, out)
}

func readFolderFile(root, rel string) ([]byte, error) {
	f, err := projfiles.Open(root, rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFileUploadBytes+1))
	if err != nil {
		return nil, errors.New("could not read the file")
	}
	if len(data) > maxFileUploadBytes {
		return nil, errors.New("the file is too large to open here")
	}
	return data, nil
}

func (s *Server) userAPIFolderHistory(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	root, name, err := s.projectFolderFor(p, r.PathValue("project"), false)
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	changes, err := s.bot.ProjectFiles().History(r.Context(), root, maxFolderChanges, "", r.URL.Query().Get("path"))
	rows := make([]map[string]any, 0, len(changes))
	for _, c := range changes {
		row := map[string]any{"id": c.ID, "at": c.At, "kind": c.Kind, "files": c.Files, "shared": len(c.Others) > 0}
		if c.Session != "" {
			row["sessionId"] = c.Session
		}
		if c.Actor != "" {
			row["actorId"] = c.Actor
			row["actorName"], _ = s.loginTokenProfile(c.Actor)
		}
		rows = append(rows, row)
	}
	s.writeUserAPIResult(w, err, map[string]any{"project": name, "changes": rows})
}

func (s *Server) userAPIFolderDiff(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	root, _, err := s.projectFolderFor(p, r.PathValue("project"), false)
	if err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	text, clipped, err := s.bot.ProjectFiles().Diff(r.Context(), root, r.URL.Query().Get("id"), r.URL.Query().Get("path"))
	s.writeUserAPIResult(w, err, map[string]any{"diff": text, "clipped": clipped})
}

// changeFolder runs one change of a project file. The audit row has the file's
// path in the folder and never its text.
func (s *Server) changeFolder(action string, do func(r *http.Request, root string, args map[string]any, by projfiles.Person) error) userAPIHandler {
	return func(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
		args, ok := s.userAPIBody(w, r)
		if !ok {
			return
		}
		root, name, err := s.projectFolderFor(p, r.PathValue("project"), true)
		if err == nil {
			err = do(r, root, args, projfiles.Person{Actor: p.ActorID, Running: s.bot.ProjectFileRuns(root)})
		}
		detail := map[string]any{"project": strings.TrimSpace(r.PathValue("project"))}
		if name != "" && !errors.Is(err, projfiles.ErrBadPath) {
			detail["file"] = argString(args, "path")
		}
		s.auditUserP(p, action, err, detail)
		s.writeUserAPIResult(w, err, nil)
	}
}

func (s *Server) folderUpload(r *http.Request, root string, args map[string]any, by projfiles.Person) error {
	rel := argString(args, "path")
	data, err := base64.StdEncoding.DecodeString(argString(args, "content"))
	if err != nil {
		return errors.New("content must be base64")
	}
	if len(data) > projfiles.MaxFileBytes {
		return errors.New("the file is over 20 MB, which the history does not keep")
	}
	if overwrite, _ := opsArgBool(args, "overwrite"); !overwrite {
		f, err := projfiles.Open(root, rel)
		if err == nil {
			f.Close()
			return errFileExists
		}
		if errors.Is(err, projfiles.ErrBadPath) {
			return err
		}
	}
	return s.bot.ProjectFiles().Write(r.Context(), root, rel, data, by)
}

func (s *Server) folderDelete(r *http.Request, root string, args map[string]any, by projfiles.Person) error {
	return s.bot.ProjectFiles().Remove(r.Context(), root, argString(args, "path"), by)
}

func (s *Server) folderRestore(r *http.Request, root string, args map[string]any, by projfiles.Person) error {
	before, _ := opsArgBool(args, "before")
	return s.bot.ProjectFiles().Restore(r.Context(), root, argString(args, "id"), argString(args, "path"), before, by)
}

func (s *Server) registerFolderRoutes(h func(string, userAPIHandler)) {
	h("GET /projects/{project}/folder", s.userAPIFolderList)
	h("GET /projects/{project}/folder/file", s.userAPIFolderFile)
	h("GET /projects/{project}/folder/history", s.userAPIFolderHistory)
	h("GET /projects/{project}/folder/diff", s.userAPIFolderDiff)
	h("POST /projects/{project}/folder/upload", s.changeFolder(audit.ActionProjectFileWrite, s.folderUpload))
	h("POST /projects/{project}/folder/delete", s.changeFolder(audit.ActionProjectFileDelete, s.folderDelete))
	h("POST /projects/{project}/folder/restore", s.changeFolder(audit.ActionProjectFileRestore, s.folderRestore))
}
