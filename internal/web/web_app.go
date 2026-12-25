package web

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// The browser app is built from webapp/ into app/dist. The all: prefix is what
// lets SvelteKit's _app directory in; without it embed skips names that start
// with an underscore.
//
//go:embed all:app/dist
var webAppFS embed.FS

const webAppPrefix = "/app"

// webAppMissing is served while the binary has no build of the app in it, which
// is normal for a plain `go build` in a fresh checkout.
const webAppMissing = `<!doctype html><meta charset="utf-8"><title>Grok Work</title>
<p>This binary was built without the new web app. Run <code>npm ci &amp;&amp; npm run build</code> in <code>webapp/</code>, then build it again.</p>
<p><a href="/">Open the current web UI</a></p>
`

func registerWebApp(mux *http.ServeMux) {
	dist, err := fs.Sub(webAppFS, "app/dist")
	if err != nil {
		panic("web: app fs: " + err.Error())
	}
	h := webAppHandler(dist)
	mux.Handle("GET "+webAppPrefix, http.RedirectHandler(webAppPrefix+"/", http.StatusFound))
	mux.Handle("GET "+webAppPrefix+"/", http.StripPrefix(webAppPrefix+"/", h))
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
		name := path.Clean(r.URL.Path)
		info, err := fs.Stat(dist, name)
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
