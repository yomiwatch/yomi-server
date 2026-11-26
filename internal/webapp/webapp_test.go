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
	if w := get("/sw.js"); w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("sw.js: %d, %q", w.Code, w.Header().Get("Cache-Control"))
	}
	if w := get("/assets/a.js"); w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("a.js: %d, %q", w.Code, w.Header().Get("Cache-Control"))
	}
	if w := get("/titel/12"); w.Code != http.StatusOK || w.Body.String() != "<html>app</html>" {
		t.Errorf("deep link: %d, %q", w.Code, w.Body.String())
	}
}
