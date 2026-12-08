package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/subprovider"
	"github.com/yomiwatch/yomi-server/internal/subsettings"
)

type fakeSubtitles struct {
	quota     Quota
	testErr   error
	status    SubtitleStatus
	searched  []int64
	rejected  []int64
	rejectErr error
}

func (f *fakeSubtitles) Test(ctx context.Context) (Quota, error) { return f.quota, f.testErr }
func (f *fakeSubtitles) TestProvider(context.Context, string, subprovider.Config) (*int, error) {
	return nil, nil
}
func (f *fakeSubtitles) Status(ctx context.Context) (SubtitleStatus, error) {
	return f.status, nil
}
func (f *fakeSubtitles) SearchNow(ctx context.Context, itemID int64) error {
	f.searched = append(f.searched, itemID)
	return nil
}
func (f *fakeSubtitles) Reject(ctx context.Context, id int64) error {
	f.rejected = append(f.rejected, id)
	return f.rejectErr
}

func TestSubtitleSettingsDefaultsAndRoundTrip(t *testing.T) {
	e := newEnv(t)
	s := decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if s.OpenSubtitlesKeySet || s.OpenSubtitlesPasswordSet || s.OpenSubtitlesUser != "" ||
		strings.Join(s.SubtitleLanguages, ",") != "en" || strings.Join(s.SubtitleTimes, ",") != "03:00,15:00" {
		t.Fatalf("defaults = %+v", s)
	}
	w := e.adminDo("PUT", "/settings", map[string]any{
		"openSubtitlesKey": "k3y", "openSubtitlesUser": "me", "openSubtitlesPassword": "pw",
		"subtitleLanguages": []string{"nl", "EN", "nl"}, "subtitleTimes": []string{"22:30", "04:05"},
	})
	wantStatus(t, w, 200)
	if strings.Contains(w.Body.String(), "k3y") || strings.Contains(w.Body.String(), "pw\"") {
		t.Fatalf("secret returned: %s", w.Body)
	}
	s = decodeBody[settingsJSON](t, w)
	if !s.OpenSubtitlesKeySet || !s.OpenSubtitlesPasswordSet || s.OpenSubtitlesUser != "me" ||
		strings.Join(s.SubtitleLanguages, ",") != "nl,en" || strings.Join(s.SubtitleTimes, ",") != "04:05,22:30" {
		t.Fatalf("after PUT = %+v", s)
	}
	if e.api.setting(context.Background(), "opensubtitles_api_key") != "k3y" {
		t.Fatal("key not stored")
	}
	// Absent fields stay; empty clears.
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"openSubtitlesKey": ""}), 200)
	s = decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if s.OpenSubtitlesKeySet || !s.OpenSubtitlesPasswordSet || s.OpenSubtitlesUser != "me" {
		t.Fatalf("after clear = %+v", s)
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"subtitleLanguages": []string{}}), 200)
	s = decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if s.SubtitleLanguages == nil || len(s.SubtitleLanguages) != 0 || len(s.SubtitleTimes) != 2 {
		t.Fatalf("after empty languages = %+v", s)
	}
	if !strings.Contains(e.adminDo("GET", "/settings", nil).Body.String(), `"subtitleLanguages":[]`) {
		t.Fatal("explicit empty list must stay empty, not fall back to the default")
	}
	// The default follows the metadata language.
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"metadataLanguage": "nl-NL"}), 200)
	s = decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if len(s.SubtitleLanguages) != 0 {
		t.Fatalf("explicit empty list changed: %+v", s)
	}
}

func TestSubtitleSettingsInvalid(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct {
		body map[string]any
		code string
	}{
		{map[string]any{"subtitleLanguages": []string{"xx"}}, "invalid_subtitle_languages"},
		{map[string]any{"subtitleLanguages": []string{"nld"}}, "invalid_subtitle_languages"},
		{map[string]any{"subtitleLanguages": []string{"nl", "en", "de", "fr", "es", "it", "pt"}}, "invalid_subtitle_languages"},
		{map[string]any{"subtitleTimes": []string{"24:00"}}, "invalid_subtitle_times"},
		{map[string]any{"subtitleTimes": []string{"3:00"}}, "invalid_subtitle_times"},
		{map[string]any{"subtitleTimes": []string{"12:60"}}, "invalid_subtitle_times"},
		{map[string]any{"subtitleTimes": []string{}}, "invalid_subtitle_times"},
		{map[string]any{"openSubtitlesKey": "a b"}, "invalid_opensubtitles_credentials"},
		{map[string]any{"openSubtitlesKey": "a\u00a0b"}, "invalid_opensubtitles_credentials"},
		{map[string]any{"openSubtitlesUser": "a\tb"}, "invalid_opensubtitles_credentials"},
		{map[string]any{"openSubtitlesKey": strings.Repeat("x", 513)}, "invalid_opensubtitles_credentials"},
		{map[string]any{"openSubtitlesUser": "a\nb"}, "invalid_opensubtitles_credentials"},
		{map[string]any{"openSubtitlesPassword": strings.Repeat("x", 257)}, "invalid_opensubtitles_credentials"},
	} {
		w := e.adminDo("PUT", "/settings", c.body)
		wantStatus(t, w, http.StatusBadRequest)
		wantError(t, w, c.code)
	}
}

func TestSubtitleLanguagesDefaultFollowsMetadata(t *testing.T) {
	e := newEnv(t)
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"metadataLanguage": "nl-NL"}), 200)
	s := decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if strings.Join(s.SubtitleLanguages, ",") != "nl" {
		t.Fatalf("languages = %v", s.SubtitleLanguages)
	}
	if _, err := e.db.Exec(`INSERT INTO settings(key, value) VALUES('subtitle_languages', 'zzz,en')`); err != nil {
		t.Fatal(err)
	}
	s = decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if strings.Join(s.SubtitleLanguages, ",") != "en" {
		t.Fatalf("corrupt languages = %v", s.SubtitleLanguages)
	}
}

func TestSubtitleEndpointsOff(t *testing.T) {
	e := newEnv(t)
	for _, r := range [][2]string{
		{"POST", "/subtitles/test"}, {"GET", "/subtitles/status"},
		{"POST", "/items/1/subtitles/search"}, {"POST", "/subtitles/1/reject"},
	} {
		w := e.adminDo(r[0], r[1], nil)
		wantStatus(t, w, http.StatusConflict)
		wantError(t, w, "subtitles_off")
	}
}

func TestSubtitleEndpointsAuth(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.SubtitleService = &fakeSubtitles{} })
	e.setupAdmin()
	for _, r := range [][2]string{
		{"POST", "/subtitles/test"}, {"GET", "/subtitles/status"},
		{"POST", "/items/1/subtitles/search"}, {"POST", "/subtitles/1/reject"},
	} {
		w := e.do(e.h, r[0], "/admin/api/v1"+r[1], nil, withHeader("Content-Type", "application/json"))
		if w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden {
			t.Fatalf("%v without login: %d", r, w.Code)
		}
	}
}

func TestSubtitleEndpoints(t *testing.T) {
	five := 5
	f := &fakeSubtitles{quota: Quota{Remaining: &five},
		status: SubtitleStatus{Enabled: true, DownloadedToday: 12, Remaining: &five, NextRun: 1700000000, Running: true}}
	e := newEnv(t, func(c *Config) { c.SubtitleService = f })
	item, _ := e.movie("Heat", "", "")

	q := decodeBody[Quota](t, func() *httptest.ResponseRecorder {
		w := e.adminDo("POST", "/subtitles/test", nil)
		wantStatus(t, w, 200)
		return w
	}())
	if q.Remaining == nil || *q.Remaining != 5 {
		t.Fatalf("quota = %+v", q)
	}
	st := decodeBody[SubtitleStatus](t, func() *httptest.ResponseRecorder {
		w := e.adminDo("GET", "/subtitles/status", nil)
		wantStatus(t, w, 200)
		return w
	}())
	if !st.Enabled || st.DownloadedToday != 12 || st.NextRun != 1700000000 || !st.Running || *st.Remaining != 5 {
		t.Fatalf("status = %+v", st)
	}

	wantStatus(t, e.adminDo("POST", "/items/"+strconv.FormatInt(item, 10)+"/subtitles/search", nil), http.StatusAccepted)
	if len(f.searched) != 1 || f.searched[0] != item {
		t.Fatalf("searched = %v", f.searched)
	}
	w := e.adminDo("POST", "/items/999999/subtitles/search", nil)
	wantStatus(t, w, 404)
	wantError(t, w, "item_not_found")
	wantStatus(t, e.adminDo("POST", "/items/x/subtitles/search", nil), 404)

	wantStatus(t, e.adminDo("POST", "/subtitles/7/reject", nil), http.StatusNoContent)
	if len(f.rejected) != 1 || f.rejected[0] != 7 {
		t.Fatalf("rejected = %v", f.rejected)
	}
	f.rejectErr = ErrSubtitleNotFound
	w = e.adminDo("POST", "/subtitles/8/reject", nil)
	wantStatus(t, w, 404)
	wantError(t, w, "subtitle_not_found")
}

func TestSubtitleTestFailures(t *testing.T) {
	f := &fakeSubtitles{testErr: ErrSubtitlesOff}
	e := newEnv(t, func(c *Config) { c.SubtitleService = f })
	w := e.adminDo("POST", "/subtitles/test", nil)
	wantStatus(t, w, 409)
	wantError(t, w, "subtitles_off")
	f.testErr = &subsettings.UpstreamError{Err: errors.New("login refused")}
	w = e.adminDo("POST", "/subtitles/test", nil)
	wantStatus(t, w, http.StatusBadGateway)
	wantError(t, w, "subtitles_failed")
	// Not OpenSubtitles' fault: an internal error.
	f.testErr = errors.New("database is locked")
	w = e.adminDo("POST", "/subtitles/test", nil)
	wantStatus(t, w, http.StatusInternalServerError)
	if strings.Contains(w.Body.String(), "locked") {
		t.Fatalf("internal error leaked: %s", w.Body)
	}
}
