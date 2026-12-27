package httpapi

import (
	"testing"

	"github.com/yomiwatch/yomi-server/internal/apierr"
)

func TestTrailersSetting(t *testing.T) {
	e := newEnv(t)
	get := func() string {
		t.Helper()
		w := e.adminDo("GET", "/settings", nil)
		wantStatus(t, w, 200)
		return decodeBody[map[string]any](t, w)["trailers"].(string)
	}
	if get() != "auto" || !e.api.trailersOn(t.Context()) {
		t.Fatal("default must be auto")
	}
	for _, mode := range []string{"button", "off", "auto"} {
		wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"trailers": mode}), 200)
		if got := get(); got != mode {
			t.Fatalf("set %s, got %s", mode, got)
		}
	}
	if e.api.setting(t.Context(), "trailers") != "" {
		t.Error("auto must clear the stored value")
	}
	w := e.adminDo("PUT", "/settings", map[string]any{"trailers": "sometimes"})
	wantStatus(t, w, 400)
	wantError(t, w, apierr.CodeInvalidTrailers)
}
