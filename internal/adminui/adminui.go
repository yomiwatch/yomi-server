// Package adminui serves the admin web UI: the single-page app from
// web/admin, built by Vite into dist and embedded in the binary. Without a
// build, dist holds only a placeholder index.html, so the server builds
// without Node.
package adminui

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed all:dist
var dist embed.FS

const (
	// Prefix is where the UI is mounted.
	Prefix    = "/admin/"
	assetsDir = "assets"

	csp = "default-src 'self'; img-src 'self' data: https://image.tmdb.org; style-src 'self'; script-src 'self'; connect-src 'self'; font-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
)

// Handler serves /admin/assets/* from dist/assets (hashed names, cached for
// a year) and dist/index.html (revalidated every time) for every other path
// under /admin/ without a file extension, so the app's client-side routes
// work on reload. A path with an extension is a file: served from the top
// of dist when it is there (never a name starting with a dot), a 404
// otherwise (no index page for a missing favicon.ico). Paths with dot segments (also percent-encoded ones, which
// the mux does not clean) are a 404. The caller keeps /admin/api/ away
// from it.
func Handler() http.Handler {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // the embed pattern guarantees the folder
	}
	return newHandler(sub)
}

func newHandler(fsys fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		rel := strings.TrimPrefix(r.URL.Path, Prefix)
		if rel == assetsDir || strings.HasPrefix(rel, assetsDir+"/") {
			serveAsset(w, r, fsys, rel)
			return
		}
		if trimmed := strings.TrimSuffix(rel, "/"); trimmed != "" && !fs.ValidPath(trimmed) {
			http.NotFound(w, r)
			return
		}
		if path.Ext(rel) != "" {
			// A file. Only the top of dist (anything deeper is an asset),
			// and never a name starting with a dot.
			if strings.Contains(rel, "/") || strings.HasPrefix(rel, ".") {
				http.NotFound(w, r)
				return
			}
			serveFile(w, r, fsys, rel, "no-cache")
			return
		}
		serveFile(w, r, fsys, "index.html", "no-cache")
	})
}

func serveAsset(w http.ResponseWriter, r *http.Request, fsys fs.FS, rel string) {
	// No cleaning: "assets/../index.html" is not a valid fs path and is
	// refused rather than resolved.
	if !fs.ValidPath(rel) || path.Dir(rel) == "." {
		http.NotFound(w, r)
		return
	}
	serveFile(w, r, fsys, rel, "public, max-age=31536000, immutable")
}

func serveFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, name, cacheControl string) {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		// A directory or a missing file.
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", cacheControl)
	// ServeContent sets Content-Type from the extension, handles Range
	// and HEAD. The zero modtime leaves out Last-Modified: the embedded
	// files have none.
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(b))
}
