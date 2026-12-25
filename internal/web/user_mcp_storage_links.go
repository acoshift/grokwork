package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"
)

// userMCPInlineMaxBytes caps files_download with inline, whose reply goes into a
// model's context.
const userMCPInlineMaxBytes = 256 << 10

// userMCPFilesLink answers files_download with a one-time URL. The object is
// fetched from storage when the URL is used.
func (s *Server) userMCPFilesLink(ctx context.Context, p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	f, err := s.describeStorageFile(p, argString(args, "project"), cmp.Or(argString(args, "key"), argString(args, "object")))
	if err != nil {
		return nil, err
	}
	expires := time.Now().Add(userMCPDownloadTTL)
	id, err := s.mcpDownloads.create(userMCPDownload{p: p, project: f.project, name: f.key})
	if err != nil {
		return nil, err
	}
	url := s.userMCPPublicURL(ctx, "/mcp/user/downloads/"+id)
	return map[string]any{
		"project": f.project, "key": f.key, "name": f.name, "size": f.size, "contentType": f.contentType,
		"url": url, "method": http.MethodGet,
		"command":   "curl --fail-with-body -o '" + shellSafeFileName(f.name) + "' '" + url + "'",
		"expiresAt": expires.UTC().Format(time.RFC3339),
	}, nil
}

func (s *Server) userMCPFilesInline(p userMCPPrincipal, args map[string]any) (map[string]any, error) {
	f, err := s.describeStorageFile(p, argString(args, "project"), cmp.Or(argString(args, "key"), argString(args, "object")))
	if err != nil {
		return nil, err
	}
	tooBig := fmt.Errorf("the file is over %s: leave inline out to get a download URL", formatFileBytes(userMCPInlineMaxBytes))
	if f.size > userMCPInlineMaxBytes {
		return nil, tooBig
	}
	out, err := s.userMCPFilesDownload(p, args)
	if err != nil {
		return nil, err
	}
	if n, _ := out["size"].(int); n > userMCPInlineMaxBytes { // an export has no size before
		return nil, tooBig
	}
	return out, nil
}

// sendStorageDownload serves a files_download URL. The person's project access is
// read again on the way to the object.
func (s *Server) sendStorageDownload(w http.ResponseWriter, r *http.Request, id string, dl userMCPDownload, p userMCPPrincipal) {
	refuse := func(err error) {
		if errors.Is(err, errUserMCPNotFound) || errors.Is(err, errUserMCPForbidden) {
			http.Error(w, "download not found or expired", http.StatusNotFound)
			return
		}
		log.Printf("error: user mcp storage download: %v", err)
		http.Error(w, "could not read the file from storage; try again", http.StatusBadGateway)
	}
	if r.Method == http.MethodHead {
		f, err := s.describeStorageFile(p, dl.project, dl.name)
		if err != nil {
			refuse(err)
			return
		}
		setDownloadFileHeaders(w.Header(), f.name, cmp.Or(f.contentType, "application/octet-stream"), f.size)
		w.Header().Del("Content-Length") // not known for an export
		return
	}
	// Claimed first, so one URL cannot start many fetches at once.
	if !s.claimDownload(w, id) {
		return
	}
	f, err := s.fetchStorageFile(p, dl.project, dl.name)
	if err != nil {
		s.mcpDownloads.abort(id)
		refuse(err)
		return
	}
	defer os.RemoveAll(f.dir)
	file, err := os.Open(f.path)
	if err != nil {
		s.mcpDownloads.abort(id)
		refuse(err)
		return
	}
	defer file.Close()
	setDownloadFileHeaders(w.Header(), f.name, cmp.Or(f.contentType, "application/octet-stream"), f.size)
	s.sendDownload(w, id, file, f.size)
}
