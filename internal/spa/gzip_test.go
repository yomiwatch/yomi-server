package spa

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

var bigJS = strings.Repeat("console.log('yomi');\n", 200)

var gzipFS = fstest.MapFS{
	"index.html":             {Data: []byte("<!doctype html><title>Yomi</title>" + strings.Repeat(" ", 2000))},
	"assets/index-abc1.js":   {Data: []byte(bigJS)},
	"assets/font-abc1.woff2": {Data: bytes.Repeat([]byte{0x77}, 4000)},
}

func getWith(h http.Handler, path, acceptEncoding string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	if acceptEncoding != "" {
		r.Header.Set("Accept-Encoding", acceptEncoding)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func gunzip(t *testing.T, b []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestGzipTextAssets(t *testing.T) {
	h := New(gzipFS, "/admin/", testCSP)
	for range 2 { // the second time from the cache
		w := getWith(h, "/admin/assets/index-abc1.js", "br, gzip;q=0.8")
		if w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("status %d, encoding %q", w.Code, w.Header().Get("Content-Encoding"))
		}
		if got := gunzip(t, w.Body.Bytes()); got != bigJS {
			t.Fatalf("body differs after gunzip")
		}
		if w.Body.Len() >= len(bigJS) {
			t.Fatalf("not smaller: %d", w.Body.Len())
		}
		if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
			t.Errorf("Cache-Control = %q", cc)
		}
		if v := w.Header().Get("Vary"); v != "Accept-Encoding" {
			t.Errorf("Vary = %q", v)
		}
		if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
			t.Errorf("Content-Type = %q", ct)
		}
		wantSecurityHeaders(t, "js", w)
	}
	// The index page too, still revalidated.
	w := getWith(h, "/admin/", "gzip")
	if w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Cache-Control") != "no-cache" ||
		!strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("index headers %v", w.Header())
	}
	wantSecurityHeaders(t, "index", w)
}

func TestGzipOnlyWhenAccepted(t *testing.T) {
	h := New(gzipFS, "/admin/", testCSP)
	for _, ae := range []string{"", "br", "gzip;q=0", "identity", "*;q=0", "GZIP;Q=0", "gzip;q=0, *", "br, gzip; q=0.000"} {
		w := getWith(h, "/admin/assets/index-abc1.js", ae)
		if w.Header().Get("Content-Encoding") != "" || w.Body.String() != bigJS {
			t.Errorf("%q: encoding %q", ae, w.Header().Get("Content-Encoding"))
		}
		if v := w.Header().Get("Vary"); v != "Accept-Encoding" {
			t.Errorf("%q: Vary = %q", ae, v)
		}
	}
	for _, ae := range []string{"*", "*;q=0, gzip", "gzip;q=0.5", "deflate, gzip"} {
		if w := getWith(h, "/admin/assets/index-abc1.js", ae); w.Header().Get("Content-Encoding") != "gzip" {
			t.Errorf("%q: not gzipped", ae)
		}
	}
	// Already compressed formats are sent as they are.
	w := getWith(h, "/admin/assets/font-abc1.woff2", "gzip")
	if w.Header().Get("Content-Encoding") != "" || w.Body.Len() != 4000 {
		t.Errorf("woff2: encoding %q, %d bytes", w.Header().Get("Content-Encoding"), w.Body.Len())
	}
	// HEAD answers the same headers without a body.
	r := httptest.NewRequest("HEAD", "/admin/assets/index-abc1.js", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	hw := httptest.NewRecorder()
	h.ServeHTTP(hw, r)
	if hw.Header().Get("Content-Encoding") != "gzip" || hw.Body.Len() != 0 {
		t.Errorf("HEAD: encoding %q, body %d", hw.Header().Get("Content-Encoding"), hw.Body.Len())
	}
}
