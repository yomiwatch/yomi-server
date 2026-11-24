// Package adminui serves the admin web UI: the single-page app from
// web/admin, built by Vite into dist and embedded in the binary. Without a
// build, dist holds only a placeholder index.html, so the server builds
// without Node.
package adminui

import (
	"bytes"
	"compress/gzip"
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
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
	gz := &gzipCache{m: map[string][]byte{}}
	serveFile := func(w http.ResponseWriter, r *http.Request, fsys fs.FS, name, cacheControl string) {
		serveFileGzip(w, r, fsys, name, cacheControl, gz)
	}
	serveAsset := func(w http.ResponseWriter, r *http.Request, fsys fs.FS, rel string) {
		// No cleaning: "assets/../index.html" is not a valid fs path and is
		// refused rather than resolved.
		if !fs.ValidPath(rel) || path.Dir(rel) == "." {
			http.NotFound(w, r)
			return
		}
		serveFile(w, r, fsys, rel, "public, max-age=31536000, immutable")
	}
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

// compressible are the text formats sent gzipped when the browser accepts
// it; fonts and images are already compressed.
var compressible = map[string]bool{
	".html": true, ".js": true, ".mjs": true, ".css": true, ".svg": true,
	".json": true, ".map": true, ".txt": true, ".webmanifest": true,
}

// minGzipSize: smaller files are not worth compressing.
const minGzipSize = 1024

// gzipCache holds the gzipped form of each embedded file, made on the
// first request (the files never change while the server runs).
type gzipCache struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (c *gzipCache) get(name string, b []byte) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	if z, ok := c.m[name]; ok {
		return z
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	zw.Write(b)
	zw.Close()
	c.m[name] = buf.Bytes()
	return c.m[name]
}

// acceptsGzip reports whether Accept-Encoding allows gzip: an explicit
// gzip with q > 0, or else a * with q > 0. q=0 means "not acceptable".
func acceptsGzip(r *http.Request) bool {
	gzipQ, starQ := -1.0, -1.0 // -1: not mentioned
	for _, part := range strings.Split(strings.Join(r.Header.Values("Accept-Encoding"), ","), ",") {
		coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		q := 1.0
		for _, p := range strings.Split(params, ";") {
			if k, v, ok := strings.Cut(strings.TrimSpace(p), "="); ok && strings.EqualFold(strings.TrimSpace(k), "q") {
				f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
				if err != nil {
					f = 0 // an unreadable weight is not a yes
				}
				q = f
			}
		}
		switch strings.ToLower(strings.TrimSpace(coding)) {
		case "gzip", "x-gzip":
			gzipQ = max(gzipQ, q)
		case "*":
			starQ = max(starQ, q)
		}
	}
	if gzipQ >= 0 {
		return gzipQ > 0
	}
	return starQ > 0
}

// serveFileGzip serves name from fsys; text formats gzipped (from gz)
// when the browser accepts that, always with Vary: Accept-Encoding.
func serveFileGzip(w http.ResponseWriter, r *http.Request, fsys fs.FS, name, cacheControl string, gz *gzipCache) {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		// A directory or a missing file.
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Cache-Control", cacheControl)
	if compressible[path.Ext(name)] {
		h.Set("Vary", "Accept-Encoding")
		if len(b) >= minGzipSize && acceptsGzip(r) {
			// The type of the file, not of the gzip data ServeContent would
			// otherwise sniff.
			if ct := mimeType(name); ct != "" {
				h.Set("Content-Type", ct)
			}
			h.Set("Content-Encoding", "gzip")
			b = gz.get(name, b)
		}
	}
	// ServeContent sets Content-Type from the extension, handles Range
	// and HEAD. The zero modtime leaves out Last-Modified: the embedded
	// files have none.
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(b))
}

// mimeType is the Content-Type for name's extension ("" when unknown).
func mimeType(name string) string {
	return mime.TypeByExtension(path.Ext(name))
}
