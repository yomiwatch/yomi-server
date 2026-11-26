// Package adminui serves the admin web UI: the single-page app from
// web/admin, built by Vite into dist and embedded in the binary. Without a
// build, dist holds only a placeholder index.html, so the server builds
// without Node.
package adminui

import (
	"embed"
	"io/fs"
	"net/http"

	"github.com/yomiwatch/yomi-server/internal/spa"
)

//go:embed all:dist
var dist embed.FS

const (
	// Prefix is where the UI is mounted.
	Prefix = "/admin/"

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

func newHandler(fsys fs.FS) http.Handler { return spa.New(fsys, Prefix, csp) }
