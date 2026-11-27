package webapp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/yomiwatch/yomi-server/internal/spa"
)

func TestWebAppServiceWorkerNoCache(t *testing.T) {
	h := spa.New(fstest.MapFS{
		"index.html":  {Data: []byte("<html>app</html>")},
		"sw.js":       {Data: []byte("self.x=1")},
		"assets/a.js": {Data: []byte("a()")},
	}, Prefix, webCSP)
	get := func(p string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		return w
	}
	if w := get("/web/sw.js"); w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("sw.js: %d, %q", w.Code, w.Header().Get("Cache-Control"))
	}
	if w := get("/web/assets/a.js"); w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("a.js: %d, %q", w.Code, w.Header().Get("Cache-Control"))
	}
	if w := get("/web/title/12"); w.Code != http.StatusOK || w.Body.String() != "<html>app</html>" {
		t.Errorf("deep link: %d, %q", w.Code, w.Body.String())
	}
}

func TestWebAppUnderWeb(t *testing.T) {
	h := Handler()
	get := func(p string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		return w
	}
	root := get("/web/")
	if root.Code != http.StatusOK {
		t.Fatalf("/web/: %d", root.Code)
	}
	if w := get("/web/login"); w.Code != http.StatusOK || w.Body.String() != root.Body.String() {
		t.Errorf("/web/login: %d, not index.html", w.Code)
	}
	if w := get("/web/assets/missing.js"); w.Code != http.StatusNotFound {
		t.Errorf("/web/assets/missing.js: %d", w.Code)
	}
}
