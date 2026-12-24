package web

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/acoshift/grokwork/internal/ghpr"
)

// userAPIGitHubImage is GET /api/user/v1/projects/{project}/github-images?u=.
// Same allowlist and fetch as the cookie web proxy; Bearer is required.
func (s *Server) userAPIGitHubImage(w http.ResponseWriter, r *http.Request, p userMCPPrincipal) {
	project := strings.TrimSpace(r.PathValue("project"))
	if err := s.userMCPBrowseEnsureProject(p, project); err != nil {
		s.writeUserAPIResult(w, err, nil)
		return
	}
	raw := strings.TrimSpace(r.URL.Query().Get("u"))
	if !ghpr.UserAssetURLAllowed(raw) {
		writeUserAPIError(w, http.StatusBadRequest, "invalid_request", "unsupported image url")
		return
	}
	ctype, body, err := s.fetchGitHubImage(r.Context(), raw)
	if err != nil {
		if errors.Is(err, ghpr.ErrNotImage) {
			writeUserAPIError(w, http.StatusUnsupportedMediaType, "unsupported_media", "not an image")
			return
		}
		fmt.Fprintf(os.Stderr, "web: github image fetch failed: %v\n", err)
		writeUserAPIError(w, http.StatusBadGateway, "bad_gateway", "image fetch failed")
		return
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=3600")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
