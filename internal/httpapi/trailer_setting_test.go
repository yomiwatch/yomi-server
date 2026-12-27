package httpapi

import "testing"

func TestTrailersSetting(t *testing.T) {
	e := newEnv(t)
	get := func() bool {
		t.Helper()
		w := e.adminDo("GET", "/settings", nil)
		wantStatus(t, w, 200)
		return decodeBody[map[string]any](t, w)["trailers"].(bool)
	}
	if !get() || !e.api.trailersOn(t.Context()) {
		t.Fatal("default must be on")
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"trailers": false}), 200)
	if get() || e.api.trailersOn(t.Context()) || e.api.setting(t.Context(), "trailers") != "off" {
		t.Fatal("want off")
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"trailers": true}), 200)
	if !get() {
		t.Fatal("want on")
	}
}
