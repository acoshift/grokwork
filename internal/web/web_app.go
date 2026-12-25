package web

import (
	"cmp"
	"embed"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
)

// The browser app is built from webapp/ into app/dist. The all: prefix is what
// lets SvelteKit's _app directory in; without it embed skips names that start
// with an underscore.
//
//go:embed all:app/dist
var webAppFS embed.FS

// webAppReserved are the first path segments that belong to the server. A path
// under one that no route matched is missing. Answering it with the app would
// tell an API or MCP client that probes for an endpoint that it exists.
var webAppReserved = []string{".well-known", "api", "auth", "events", "mcp", "partials", "static"}

// webAppMoved sends an address of the earlier server-rendered UI to its page in the app, for the ones
// that differ. Chat messages, commit messages, and bookmarks still hold them.
// The patterns match the escaped path and the first match wins.
var webAppMoved = []struct {
	from *regexp.Regexp
	to   string
}{
	{regexp.MustCompile(`^/projects/[^/]+/cases/new$`), ""},
	{regexp.MustCompile(`^/(?:c|projects/[^/]+/cases)/([^/]+)$`), "/cases/$1"},
	{regexp.MustCompile(`^/config/projects/new$`), "/config?pane=projects"},
	{regexp.MustCompile(`^/config/projects/([^/]+)/integrations$`), "/projects/$1/settings?pane=integrations"},
	{regexp.MustCompile(`^/config/projects/([^/]+)/deploy$`), "/projects/$1/settings?pane=deploys"},
	{regexp.MustCompile(`^/config/projects/([^/]+)(?:/.*)?$`), "/projects/$1/settings"},
	{regexp.MustCompile(`^/config/(skills|storage|worktrees|models|ci)$`), "/config?pane=$1"},
	{regexp.MustCompile(`^/config/(?:run|notify)$`), "/config?pane=general"},
	{regexp.MustCompile(`^/config/agent$`), "/config?pane=models"},
	{regexp.MustCompile(`^/config/model-rates$`), "/config?pane=prices"},
	{regexp.MustCompile(`^/config/(?:bot|channels|pr-links|board)$`), "/config?pane=discord"},
	{regexp.MustCompile(`^/config/risky$`), "/config?pane=ci"},
	{regexp.MustCompile(`^/config/api-tokens$`), "/config?pane=access"},
	{regexp.MustCompile(`^/config/.+$`), "/config"},
	{regexp.MustCompile(`^/account/.+$`), "/account"},
	{regexp.MustCompile(`^/history(/[^/]+)?$`), "/sessions$1"},
	{regexp.MustCompile(`^/projects/([^/]+)/today$`), "/today?project=$1"},
	{regexp.MustCompile(`^(/projects/[^/]+/code)/raw$`), "$1"},
	{regexp.MustCompile(`^(/projects/[^/]+/actions)/runs/([^/]+)$`), "$1/$2"},
	{regexp.MustCompile(`^(/projects/[^/]+/deploys/[^/]+)/log(?:\.txt)?$`), "$1"},
	{regexp.MustCompile(`^/(?:issues|commits)$`), "/"},
	{regexp.MustCompile(`^(/sessions/[^/]+/(?:artifacts|run/files|turns/[^/]+/files)/[^/]+)$`), "/api/web/v1$1"},
	// The API wraps a stored file in JSON, so a link to one opens the files page.
	{regexp.MustCompile(`^(/projects/[^/]+/files)/(?:download|preview)$`), "$1"},
	{regexp.MustCompile(`^(/(?:sessions/[^/]+|prs/[^/]+/[^/]+/[^/]+)/diff)/file$`), "$1"},
	{regexp.MustCompile(`^(/projects/[^/]+/commits/[^/]+)/file$`), "$1/diff"},
	{regexp.MustCompile(`^(/projects/[^/]+/github-images)$`), "/api/web/v1$1"},
}

func webAppMovedTo(u *url.URL) string {
	from := u.EscapedPath()
	for _, m := range webAppMoved {
		if !m.from.MatchString(from) {
			continue
		}
		to := m.from.ReplaceAllString(from, m.to)
		if to != "" && u.RawQuery != "" && !strings.Contains(to, "?") {
			to += "?" + u.RawQuery
		}
		return to
	}
	return ""
}

// webAppMissing is served while the binary has no build of the app in it, which
// is normal for a plain `go build` in a fresh checkout.
const webAppMissing = `<!doctype html><meta charset="utf-8"><title>Grok Work</title>
<p>This binary was built without the web app. Run <code>bun install --frozen-lockfile &amp;&amp; bun run build</code> in <code>webapp/</code>, then build and restart it.</p>
`

func registerWebApp(mux *http.ServeMux) {
	dist, err := fs.Sub(webAppFS, "app/dist")
	if err != nil {
		panic("web: app fs: " + err.Error())
	}
	mux.Handle("/", webAppHandler(dist))
	// The app was first served at /app.
	mux.HandleFunc("GET /app/", func(w http.ResponseWriter, r *http.Request) {
		to := url.URL{Path: "/" + strings.TrimLeft(strings.TrimPrefix(r.URL.Path, "/app"), `/\`), RawQuery: r.URL.RawQuery}
		http.Redirect(w, r, to.String(), http.StatusFound)
	})
}

// webAppHandler serves the built app. It is public, like the login page: the
// files hold no data, and the app sends a signed-out visitor to /login itself.
//
// A path that names no file is a route inside the app and gets index.html. The
// exception is _app/, where the hashed bundles live: a tab left open over a
// deploy asks for a bundle that is gone, and HTML in place of a script would
// hide that from the app's own reload check.
func webAppHandler(dist fs.FS) http.Handler {
	files := http.FileServerFS(dist)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if first, _, _ := strings.Cut(name, "/"); slices.Contains(webAppReserved, first) {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if to := webAppMovedTo(r.URL); to != "" {
			http.Redirect(w, r, to, http.StatusFound)
			return
		}
		info, err := fs.Stat(dist, cmp.Or(name, "."))
		isFile := err == nil && !info.IsDir() && name != "index.html" && name != ".gitignore"
		switch {
		case isFile && strings.HasPrefix(name, "_app/immutable/"):
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		case strings.HasPrefix(name, "_app/") && !isFile:
			http.NotFound(w, r)
			return
		default:
			w.Header().Set("Cache-Control", "no-cache")
		}
		if isFile {
			files.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		index, err := fs.ReadFile(dist, "index.html")
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(webAppMissing))
			return
		}
		// Every action here is one click for a signed-in person, so no other
		// site may frame the page.
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "same-origin")
		_, _ = w.Write(index)
	})
}
