package httpapi

import (
	"net/http"
	"testing"
)

type langs struct{ audio, mode, sub any }

func readLangs(p map[string]any) langs {
	return langs{p["audioLanguage"], p["subtitleMode"], p["subtitleLanguage"]}
}

// Profile language settings through the admin API: defaults, update, partial
// update validated against the stored values, and clearing on mode off.
func TestProfileLanguagesAdmin(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("POST", "/profiles", map[string]any{"name": "Anna", "householdId": 1})
	wantStatus(t, w, http.StatusCreated)
	created := decodeBody[map[string]any](t, w)
	if got := readLangs(created); got != (langs{"", "off", ""}) {
		t.Fatalf("created = %v", got)
	}
	id := "/profiles/" + itoa(int64(created["id"].(float64)))
	list := func() langs {
		w := e.adminDo("GET", "/profiles", nil)
		wantStatus(t, w, 200)
		l := decodeBody[[]map[string]any](t, w)
		return readLangs(l[len(l)-1])
	}
	if got := list(); got != (langs{"", "off", ""}) {
		t.Fatalf("list = %v", got)
	}
	wantStatus(t, e.adminDo("PUT", id, map[string]any{"subtitleMode": "always", "subtitleLanguage": "nl", "audioLanguage": "nl"}), http.StatusNoContent)
	if got := list(); got != (langs{"nl", "always", "nl"}) {
		t.Fatalf("after update = %v", got)
	}
	// Absent = unchanged.
	wantStatus(t, e.adminDo("PUT", id, map[string]any{"name": "Anna B"}), http.StatusNoContent)
	if got := list(); got != (langs{"nl", "always", "nl"}) {
		t.Fatalf("after rename = %v", got)
	}
	// Mode foreign keeps the stored language.
	wantStatus(t, e.adminDo("PUT", id, map[string]any{"subtitleMode": "foreign"}), http.StatusNoContent)
	if got := list(); got != (langs{"nl", "foreign", "nl"}) {
		t.Fatalf("after foreign = %v", got)
	}
	// Mode off clears the language.
	wantStatus(t, e.adminDo("PUT", id, map[string]any{"subtitleMode": "off"}), http.StatusNoContent)
	if got := list(); got != (langs{"nl", "off", ""}) {
		t.Fatalf("after off = %v", got)
	}
	// A mode other than off needs a language, from the body or the row.
	wantError(t, e.adminDo("PUT", id, map[string]any{"subtitleMode": "always"}), "invalid_subtitle_language")
	wantError(t, e.adminDo("PUT", id, map[string]any{"subtitleMode": "always", "subtitleLanguage": "xx"}), "invalid_subtitle_language")
	wantError(t, e.adminDo("PUT", id, map[string]any{"audioLanguage": "xx"}), "invalid_audio_language")
	wantError(t, e.adminDo("PUT", id, map[string]any{"subtitleMode": "sometimes"}), "invalid_subtitle_mode")
	// Original audio again.
	wantStatus(t, e.adminDo("PUT", id, map[string]any{"audioLanguage": ""}), http.StatusNoContent)
	if got := list(); got != (langs{"", "off", ""}) {
		t.Fatalf("after original = %v", got)
	}
	// Create with settings; a mode without language is refused.
	w = e.adminDo("POST", "/profiles", map[string]any{"name": "Bo", "householdId": 1, "audioLanguage": "ja", "subtitleMode": "foreign", "subtitleLanguage": "en"})
	wantStatus(t, w, http.StatusCreated)
	if got := readLangs(decodeBody[map[string]any](t, w)); got != (langs{"ja", "foreign", "en"}) {
		t.Fatalf("created with settings = %v", got)
	}
	wantError(t, e.adminDo("POST", "/profiles", map[string]any{"name": "Cy", "householdId": 1, "subtitleMode": "always"}), "invalid_subtitle_language")
}

func TestProfileLanguagesHousehold(t *testing.T) {
	f := newHouseholdFixture(t)
	read := func() langs {
		w := f.do("GET", "", nil)
		wantStatus(t, w, 200)
		hh := decodeBody[struct {
			Profiles []map[string]any `json:"profiles"`
		}](t, w)
		return readLangs(hh.Profiles[0])
	}
	if got := read(); got != (langs{"", "off", ""}) {
		t.Fatalf("household = %v", got)
	}
	p := "/profiles/" + itoa(f.pa)
	wantStatus(t, f.do("PUT", p, map[string]any{"subtitleMode": "always", "subtitleLanguage": "nl", "audioLanguage": "nl"}), http.StatusNoContent)
	if got := read(); got != (langs{"nl", "always", "nl"}) {
		t.Fatalf("household = %v", got)
	}
	wantStatus(t, f.do("PUT", p, map[string]any{"subtitleMode": "off"}), http.StatusNoContent)
	if got := read(); got != (langs{"nl", "off", ""}) {
		t.Fatalf("household = %v", got)
	}
	wantError(t, f.do("PUT", p, map[string]any{"subtitleMode": "always"}), "invalid_subtitle_language")
	wantError(t, f.do("PUT", p, map[string]any{"audioLanguage": "xx"}), "invalid_audio_language")
	wantError(t, f.do("PUT", p, map[string]any{"subtitleMode": "sometimes"}), "invalid_subtitle_mode")
	w := f.do("POST", "/profiles", map[string]any{"name": "Fresh"})
	wantStatus(t, w, http.StatusCreated)
	if got := readLangs(decodeBody[map[string]any](t, w)); got != (langs{"", "off", ""}) {
		t.Fatalf("created = %v", got)
	}
	w = f.do("POST", "/profiles", map[string]any{"name": "Dutch", "audioLanguage": "nl", "subtitleMode": "always", "subtitleLanguage": "nl"})
	wantStatus(t, w, http.StatusCreated)
	if got := readLangs(decodeBody[map[string]any](t, w)); got != (langs{"nl", "always", "nl"}) {
		t.Fatalf("created = %v", got)
	}
	wantError(t, f.do("POST", "/profiles", map[string]any{"name": "Bad", "subtitleMode": "foreign"}), "invalid_subtitle_language")
}
