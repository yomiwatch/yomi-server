package httpapi

import (
	"net/http"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/hw"
)

func TestTranscodeSettingsPrecedence(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.MaxTranscodesEnv = 4; c.TranscodeDir = "/transcode" })
	s := decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if s.MaxTranscodes != 4 || s.MaxTranscodesSource != "env" || s.HardwareMode != "auto" || s.TranscodeDir != "/transcode" {
		t.Fatalf("settings = %+v", s)
	}
	w := e.adminDo("PUT", "/settings", map[string]any{"maxTranscodes": 3, "transcodeDir": "/elsewhere"})
	wantStatus(t, w, 200)
	s = decodeBody[settingsJSON](t, w)
	if s.MaxTranscodes != 3 || s.MaxTranscodesSource != "setting" || s.TranscodeDir != "/transcode" {
		t.Fatalf("after PUT = %+v", s)
	}
	if got := e.player.maxSet(); got != 3 {
		t.Fatalf("player received %d", got)
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"hardwareMode": "cpu"}), 200)
	s = decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if s.MaxTranscodes != 3 || s.HardwareMode != "cpu" {
		t.Fatalf("absent field changed: %+v", s)
	}
	w = e.adminDo("PUT", "/settings", map[string]any{"maxTranscodes": nil})
	wantStatus(t, w, 200)
	s = decodeBody[settingsJSON](t, w)
	if s.MaxTranscodes != 4 || s.MaxTranscodesSource != "env" || e.player.maxSet() != 4 {
		t.Fatalf("after null = %+v, player %d", s, e.player.maxSet())
	}
}

func TestTranscodeSettingsDefault(t *testing.T) {
	e := newEnv(t)
	s := decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if s.MaxTranscodes != 2 || s.MaxTranscodesSource != "default" {
		t.Fatalf("settings = %+v", s)
	}
}

func TestTranscodeSettingsInvalid(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct {
		body map[string]any
		code string
	}{
		{map[string]any{"hardwareMode": "gpu"}, "invalid_hardware_mode"},
		{map[string]any{"maxTranscodes": 0}, "invalid_max_transcodes"},
		{map[string]any{"maxTranscodes": 9}, "invalid_max_transcodes"},
		{map[string]any{"maxTranscodes": "x"}, "invalid_max_transcodes"},
	} {
		w := e.adminDo("PUT", "/settings", c.body)
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, c.code)
	}
}

func TestHardwareModeCPU(t *testing.T) {
	e := newEnv(t, func(c *Config) {
		c.Hardware = hw.Hardware{Kind: "vaapi", Device: "/dev/dri/renderD128", H264: true, HEVC: true}
	})
	_, sess, _ := e.tvSession()
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"hardwareMode": "cpu"}), 200)
	item, _ := e.movie("Movie", probeHEVC, "")
	w := e.do(e.tv, "POST", "/api/v1/play", map[string]any{"itemId": item, "startSeconds": 0}, withBearer(sess))
	wantStatus(t, w, 200)
	if got := e.player.lastCall(t).hw.Kind; got != "cpu" {
		t.Fatalf("hardware kind = %q, want cpu", got)
	}
}
