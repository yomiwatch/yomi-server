package httpapi

import "testing"

func TestYouTubeTrailersSetting(t *testing.T) {
	e := newEnv(t)
	get := func() bool {
		t.Helper()
		w := e.adminDo("GET", "/settings", nil)
		wantStatus(t, w, 200)
		return decodeBody[map[string]any](t, w)["youtubeTrailers"].(bool)
	}
	if !get() || !e.api.youTubeTrailers(t.Context()) {
		t.Fatal("default must be on")
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"youtubeTrailers": false}), 200)
	if get() || e.api.youTubeTrailers(t.Context()) || e.api.setting(t.Context(), "youtube_trailers") != "off" {
		t.Fatal("want off")
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"youtubeTrailers": true}), 200)
	if !get() {
		t.Fatal("want on")
	}
}
