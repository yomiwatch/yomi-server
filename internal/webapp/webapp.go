// Package webapp serves the web version of Yomi: the single-page app from
// web/app, built by Vite into dist and embedded in the binary. Without a
// build, dist holds only a placeholder index.html, so the server builds
// without Node.
package webapp

import (
	"embed"
	"io/fs"
	"net/http"

	"github.com/yomiwatch/yomi-server/internal/spa"
)

//go:embed all:dist
var dist embed.FS

// Prefix is where the app is mounted.
const Prefix = "/web/"

const webCSP = "default-src 'self'; img-src 'self' data:; media-src 'self' blob:; worker-src 'self' blob:; style-src 'self'; script-src 'self'; connect-src 'self'; font-src 'self'; manifest-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

// Handler serves the app at Prefix; see spa.New for the rules. The caller
// keeps /api/ away from it.
func Handler() http.Handler {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // the embed pattern guarantees the folder
	}
	return spa.New(sub, Prefix, webCSP)
}
