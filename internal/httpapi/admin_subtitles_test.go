package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/subprovider"
	"github.com/yomiwatch/yomi-server/internal/subsettings"
)

type fakeSubtitles struct {
	status    SubtitleStatus
	searched  []int64
	rejected  []int64
	rejectErr error
	synced    []int64
	syncErr   error

	testRemaining *int
	testErr       error
	testID        string
	testCfg       subprovider.Config
}

func (f *fakeSubtitles) TestProvider(_ context.Context, id string, cfg subprovider.Config) (*int, error) {
	f.testID, f.testCfg = id, cfg
	return f.testRemaining, f.testErr
}
func (f *fakeSubtitles) Status(ctx context.Context) (SubtitleStatus, error) {
	return f.status, nil
}
func (f *fakeSubtitles) SearchNow(ctx context.Context, itemID int64) error {
	f.searched = append(f.searched, itemID)
	return nil
}
func (f *fakeSubtitles) SyncNow(ctx context.Context, itemID int64) error {
	if f.syncErr != nil {
		return f.syncErr
	}
	f.synced = append(f.synced, itemID)
	return nil
}
func (f *fakeSubtitles) Reject(ctx context.Context, id int64) error {
	f.rejected = append(f.rejected, id)
	return f.rejectErr
}

func TestSubtitleSettingsDefaultsAndRoundTrip(t *testing.T) {
	e := newEnv(t)
	s := decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil))
	if strings.Join(s.SubtitleLanguages, ",") != "en" || strings.Join(s.SubtitleTimes, ",") != "03:00,15:00" {
		t.Fatalf("defaults = %+v", s)
	}
	w := e.adminDo("PUT", "/settings", map[string]any{
		"subtitleLanguages": []string{"nl", "EN", "nl"}, "subtitleTimes": []string{"22:30", "04:05"},
	})
	wantStatus(t, w, 200)
	s = decodeBody[settingsJSON](t, w)
	if strings.Join(s.SubtitleLanguages, ",") != "nl,en" || strings.Join(s.SubtitleTimes, ",") != "04:05,22:30" {
		t.Fatalf("after PUT = %+v", s)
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

func TestSettingsNoOpenSubtitlesFields(t *testing.T) {
	e := newEnv(t)
	if body := e.adminDo("GET", "/settings", nil).Body.String(); strings.Contains(body, "openSubtitles") {
		t.Fatalf("GET /settings has openSubtitles fields: %s", body)
	}
	// An unknown field is ignored like any other.
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"openSubtitlesKey": "x"}), 200)
	if e.api.setting(context.Background(), "opensubtitles_api_key") != "" {
		t.Fatal("openSubtitlesKey was stored")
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
		{"GET", "/subtitles/status"},
		{"POST", "/items/1/subtitles/search"}, {"POST", "/items/1/subtitles/sync"}, {"POST", "/subtitles/1/reject"},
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
		{"GET", "/subtitles/status"},
		{"POST", "/items/1/subtitles/search"}, {"POST", "/items/1/subtitles/sync"}, {"POST", "/subtitles/1/reject"},
	} {
		w := e.do(e.h, r[0], "/admin/api/v1"+r[1], nil, withHeader("Content-Type", "application/json"))
		if w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden {
			t.Fatalf("%v without login: %d", r, w.Code)
		}
	}
}

func TestSubtitleEndpoints(t *testing.T) {
	five := 5
	f := &fakeSubtitles{
		status: SubtitleStatus{Enabled: true, DownloadedToday: 12, Remaining: &five, NextRun: 1700000000, Running: true}}
	e := newEnv(t, func(c *Config) { c.SubtitleService = f })
	item, _ := e.movie("Heat", "", "")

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

	wantStatus(t, e.adminDo("POST", "/items/"+strconv.FormatInt(item, 10)+"/subtitles/sync", nil), http.StatusAccepted)
	if len(f.synced) != 1 || f.synced[0] != item {
		t.Fatalf("synced = %v", f.synced)
	}
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{{subsettings.ErrItemNotFound, 404, "item_not_found"}, {subsettings.ErrNotPlayable, 400, "not_playable"}} {
		f.syncErr = c.err
		w := e.adminDo("POST", "/items/1/subtitles/sync", nil)
		wantStatus(t, w, c.status)
		wantError(t, w, c.code)
	}
	f.syncErr = nil

	wantStatus(t, e.adminDo("POST", "/subtitles/7/reject", nil), http.StatusNoContent)
	if len(f.rejected) != 1 || f.rejected[0] != 7 {
		t.Fatalf("rejected = %v", f.rejected)
	}
	f.rejectErr = ErrSubtitleNotFound
	w = e.adminDo("POST", "/subtitles/8/reject", nil)
	wantStatus(t, w, 404)
	wantError(t, w, "subtitle_not_found")
}

// fakeProvider is a subtitle provider with a user name and a secret password.
type fakeProvider struct {
	id        string
	available bool
	quota     bool
}

func (p fakeProvider) Info() subprovider.Info {
	return subprovider.Info{ID: p.id, Name: "Provider " + p.id, Quota: p.quota, Fields: []subprovider.Field{
		{Name: "username", Max: 128},
		{Name: "password", Secret: true, Max: 256, Space: true},
	}}
}
func (p fakeProvider) Available() bool { return p.available }
func (p fakeProvider) Search(context.Context, subprovider.Config, subprovider.Query) ([]subprovider.Candidate, error) {
	return nil, nil
}
func (p fakeProvider) Download(context.Context, subprovider.Config, subprovider.Candidate) ([]byte, subprovider.Quota, error) {
	return nil, subprovider.Quota{}, nil
}
func (p fakeProvider) Test(context.Context, subprovider.Config) (*int, error) { return nil, nil }

// providersEnv has the available provider "a" (with a quota) and the
// unavailable provider "b".
func providersEnv(t *testing.T, f *fakeSubtitles) *env {
	t.Helper()
	return newEnv(t, func(c *Config) {
		c.SubtitleProviders = []subprovider.Provider{
			fakeProvider{id: "a", available: true, quota: true}, fakeProvider{id: "b"},
		}
		if f != nil {
			c.SubtitleService = f
		}
	})
}

type providerOut struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Enabled    bool   `json:"enabled"`
	Available  bool   `json:"available"`
	Configured bool   `json:"configured"`
	Quota      bool   `json:"quota"`
	Remaining  *int   `json:"remaining"`
	Fields     []struct {
		Name   string  `json:"name"`
		Secret bool    `json:"secret"`
		Max    int     `json:"max"`
		Value  *string `json:"value"`
		Set    bool    `json:"set"`
	} `json:"fields"`
}

func (e *env) providers() []providerOut {
	e.t.Helper()
	w := e.adminDo("GET", "/subtitles/providers", nil)
	wantStatus(e.t, w, 200)
	return decodeBody[[]providerOut](e.t, w)
}

func providerIDs(ps []providerOut) string {
	var ids []string
	for _, p := range ps {
		ids = append(ids, p.ID)
	}
	return strings.Join(ids, ",")
}

func TestGetProvidersHidesSecrets(t *testing.T) {
	e := providersEnv(t, nil)
	for k, v := range map[string]string{"subprovider.a.username": "anna", "subprovider.a.password": "s3cret"} {
		if err := e.api.setSetting(context.Background(), k, v); err != nil {
			t.Fatal(err)
		}
	}
	w := e.adminDo("GET", "/subtitles/providers", nil)
	wantStatus(t, w, 200)
	if strings.Contains(w.Body.String(), "s3cret") {
		t.Fatalf("secret returned: %s", w.Body)
	}
	ps := decodeBody[[]providerOut](t, w)
	if len(ps) != 2 || ps[0].ID != "a" || ps[0].Name != "Provider a" || !ps[0].Available || !ps[0].Configured || !ps[0].Quota || ps[0].Enabled {
		t.Fatalf("a = %+v", ps)
	}
	if ps[1].Available || ps[1].Configured || ps[1].Quota {
		t.Fatalf("b = %+v", ps[1])
	}
	u, p := ps[0].Fields[0], ps[0].Fields[1]
	if u.Name != "username" || u.Secret || u.Max != 128 || u.Value == nil || *u.Value != "anna" || !u.Set {
		t.Fatalf("username = %+v", u)
	}
	if p.Name != "password" || !p.Secret || p.Max != 256 || p.Value != nil || !p.Set {
		t.Fatalf("password = %+v", p)
	}
}

func TestGetProvidersRemaining(t *testing.T) {
	e := providersEnv(t, nil)
	if ps := e.providers(); ps[0].Remaining != nil {
		t.Fatalf("unknown remaining = %v", *ps[0].Remaining)
	}
	now := e.api.now()
	store := func(resetAt time.Time) {
		v := fmt.Sprintf(`{"day":%q,"downloaded":3,"remaining":17,"resetAt":%d}`, now.UTC().Format(time.DateOnly), resetAt.Unix())
		if err := e.api.setSetting(context.Background(), subsettings.QuotaKey("a"), v); err != nil {
			t.Fatal(err)
		}
	}
	store(now.Add(time.Hour))
	if ps := e.providers(); ps[0].Remaining == nil || *ps[0].Remaining != 17 {
		t.Fatalf("remaining = %v", ps[0].Remaining)
	}
	store(now.Add(-time.Hour)) // the reset has passed: stale
	if ps := e.providers(); ps[0].Remaining != nil {
		t.Fatalf("stale remaining = %v", *ps[0].Remaining)
	}
}

func TestPutProvidersOrderAndEnable(t *testing.T) {
	e := providersEnv(t, nil)
	w := e.adminDo("PUT", "/subtitles/providers", map[string]any{"order": []string{"b", "a"}, "enabled": map[string]bool{"a": true}})
	wantStatus(t, w, 200)
	ps := decodeBody[[]providerOut](t, w)
	if providerIDs(ps) != "b,a" || ps[0].Enabled || !ps[1].Enabled {
		t.Fatalf("answer = %+v", ps)
	}
	if ps := e.providers(); providerIDs(ps) != "b,a" || !ps[1].Enabled {
		t.Fatalf("get = %+v", ps)
	}
	if v := e.api.setting(context.Background(), subsettings.KeyProviders); v != `[{"id":"b","enabled":false},{"id":"a","enabled":true}]` {
		t.Fatalf("stored %s", v)
	}
	// Disabling keeps the order.
	wantStatus(t, e.adminDo("PUT", "/subtitles/providers", map[string]any{"enabled": map[string]bool{"a": false}}), 200)
	if ps := e.providers(); providerIDs(ps) != "b,a" || ps[1].Enabled {
		t.Fatalf("after disable = %+v", ps)
	}
}

func TestPutProvidersOrderMustListKnownIds(t *testing.T) {
	e := providersEnv(t, nil)
	w := e.adminDo("PUT", "/subtitles/providers", map[string]any{"order": []string{"a", "zzz"}})
	wantStatus(t, w, 400)
	wantError(t, w, "unknown_provider")
	// Unlisted providers follow in their relative order.
	wantStatus(t, e.adminDo("PUT", "/subtitles/providers", map[string]any{"order": []string{"b"}}), 200)
	if ps := e.providers(); providerIDs(ps) != "b,a" {
		t.Fatalf("order = %s", providerIDs(ps))
	}
	wantStatus(t, e.adminDo("PUT", "/subtitles/providers", map[string]any{"order": []string{"a", "a"}}), 200)
	if ps := e.providers(); providerIDs(ps) != "a,b" {
		t.Fatalf("order with a duplicate = %s", providerIDs(ps))
	}
	w = e.adminDo("PUT", "/subtitles/providers", map[string]any{"enabled": map[string]bool{"zzz": false}})
	wantStatus(t, w, 400)
	wantError(t, w, "unknown_provider")
	w = e.adminDo("PUT", "/subtitles/providers", map[string]any{"fields": map[string]map[string]string{"zzz": {"username": "x"}}})
	wantStatus(t, w, 400)
	wantError(t, w, "unknown_provider")
}

func TestPutProvidersEnableUnavailable(t *testing.T) {
	e := providersEnv(t, nil)
	w := e.adminDo("PUT", "/subtitles/providers", map[string]any{"enabled": map[string]bool{"b": true}})
	wantStatus(t, w, 400)
	wantError(t, w, "provider_unavailable")
	wantStatus(t, e.adminDo("PUT", "/subtitles/providers", map[string]any{"enabled": map[string]bool{"b": false}}), 200)
}

func TestPutProvidersFields(t *testing.T) {
	e := providersEnv(t, nil)
	put := func(a map[string]string) *httptest.ResponseRecorder {
		return e.adminDo("PUT", "/subtitles/providers", map[string]any{"fields": map[string]map[string]string{"a": a}})
	}
	wantStatus(t, put(map[string]string{"username": " anna ", "password": "p w"}), 200)
	ctx := context.Background()
	if e.api.setting(ctx, "subprovider.a.username") != "anna" || e.api.setting(ctx, "subprovider.a.password") != "p w" {
		t.Fatal("fields not stored (user name is trimmed, password is not)")
	}
	// Omitted secret: unchanged.
	wantStatus(t, put(map[string]string{"username": "bob"}), 200)
	if e.api.setting(ctx, "subprovider.a.username") != "bob" || e.api.setting(ctx, "subprovider.a.password") != "p w" {
		t.Fatal("omitted secret changed")
	}
	// "" clears.
	w := put(map[string]string{"password": ""})
	wantStatus(t, w, 200)
	ps := decodeBody[[]providerOut](t, w)
	if ps[0].Configured || ps[0].Fields[1].Set {
		t.Fatalf("after clear = %+v", ps[0])
	}
	for _, bad := range []map[string]string{
		{"username": strings.Repeat("x", 129)},
		{"username": "a b"},
		{"password": "a\tb"},
		{"nope": "x"},
	} {
		w := put(bad)
		wantStatus(t, w, 400)
		wantError(t, w, "invalid_provider_field")
	}
	if e.api.setting(ctx, "subprovider.a.username") != "bob" {
		t.Fatal("a rejected request stored something")
	}
	// A request is all or nothing.
	w = e.adminDo("PUT", "/subtitles/providers", map[string]any{"order": []string{"b", "a"}, "fields": map[string]map[string]string{"a": {"username": strings.Repeat("x", 129)}}})
	wantStatus(t, w, 400)
	if ps := e.providers(); providerIDs(ps) != "a,b" {
		t.Fatalf("order changed by a rejected request: %s", providerIDs(ps))
	}
}

func TestTestProviderMergesTyped(t *testing.T) {
	five := 5
	f := &fakeSubtitles{testRemaining: &five}
	e := providersEnv(t, f)
	ctx := context.Background()
	if err := e.api.setSetting(ctx, "subprovider.a.username", "u"); err != nil {
		t.Fatal(err)
	}
	if err := e.api.setSetting(ctx, "subprovider.a.password", "p1"); err != nil {
		t.Fatal(err)
	}
	w := e.adminDo("POST", "/subtitles/providers/a/test", map[string]any{"fields": map[string]string{"password": "p2"}})
	wantStatus(t, w, 200)
	if got := decodeBody[struct{ Remaining *int }](t, w); got.Remaining == nil || *got.Remaining != 5 {
		t.Fatalf("answer = %s", w.Body)
	}
	if f.testID != "a" || !reflect.DeepEqual(f.testCfg, subprovider.Config{"username": "u", "password": "p2"}) {
		t.Fatalf("service got %q %v", f.testID, f.testCfg)
	}
	if e.api.setting(ctx, "subprovider.a.password") != "p1" {
		t.Fatal("the test stored something")
	}
	// No body: the stored values.
	wantStatus(t, e.adminDo("POST", "/subtitles/providers/a/test", nil), 200)
	if !reflect.DeepEqual(f.testCfg, subprovider.Config{"username": "u", "password": "p1"}) {
		t.Fatalf("service got %v", f.testCfg)
	}
	// Typed values are validated like PUT.
	w = e.adminDo("POST", "/subtitles/providers/a/test", map[string]any{"fields": map[string]string{"username": "a b"}})
	wantStatus(t, w, 400)
	wantError(t, w, "invalid_provider_field")
	w = e.adminDo("POST", "/subtitles/providers/a/test", map[string]any{"fields": map[string]string{"nope": "x"}})
	wantStatus(t, w, 400)
	wantError(t, w, "invalid_provider_field")
	// null remaining.
	f.testRemaining = nil
	w = e.adminDo("POST", "/subtitles/providers/a/test", nil)
	wantStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), `"remaining":null`) {
		t.Fatalf("answer = %s", w.Body)
	}
}

func TestTestProviderErrors(t *testing.T) {
	f := &fakeSubtitles{}
	e := providersEnv(t, f)
	w := e.adminDo("POST", "/subtitles/providers/zzz/test", nil)
	wantStatus(t, w, 400)
	wantError(t, w, "unknown_provider")
	f.testErr = subsettings.ErrUnknownProvider
	w = e.adminDo("POST", "/subtitles/providers/a/test", nil)
	wantStatus(t, w, 400)
	wantError(t, w, "unknown_provider")
	f.testErr = subsettings.ErrProviderUnavailable
	w = e.adminDo("POST", "/subtitles/providers/a/test", nil)
	wantStatus(t, w, 400)
	wantError(t, w, "provider_unavailable")
	f.testErr = &subsettings.UpstreamError{Err: errors.New("login refused")}
	w = e.adminDo("POST", "/subtitles/providers/a/test", nil)
	wantStatus(t, w, http.StatusBadGateway)
	wantError(t, w, "subtitles_failed")
	f.testErr = fmt.Errorf("wrapped: %w", subprovider.ErrNotConfigured)
	w = e.adminDo("POST", "/subtitles/providers/a/test", nil)
	wantStatus(t, w, 400)
	wantError(t, w, "invalid_provider_field")
	// Not the provider's fault: an internal error.
	f.testErr = errors.New("database is locked")
	w = e.adminDo("POST", "/subtitles/providers/a/test", nil)
	wantStatus(t, w, http.StatusInternalServerError)
	if strings.Contains(w.Body.String(), "locked") {
		t.Fatalf("internal error leaked: %s", w.Body)
	}
}

func TestProviderEndpointsAuth(t *testing.T) {
	e := providersEnv(t, &fakeSubtitles{})
	e.setupAdmin()
	for _, r := range [][2]string{{"GET", "/subtitles/providers"}, {"PUT", "/subtitles/providers"}, {"POST", "/subtitles/providers/a/test"}} {
		w := e.do(e.h, r[0], "/admin/api/v1"+r[1], nil, withHeader("Content-Type", "application/json"))
		if w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden {
			t.Fatalf("%v without login: %d", r, w.Code)
		}
	}
}

func TestSubtitlesTestRemoved(t *testing.T) {
	e := providersEnv(t, &fakeSubtitles{})
	if w := e.adminDo("POST", "/subtitles/test", nil); w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /subtitles/test = %d", w.Code)
	}
}

func TestTestProviderWithoutServiceIsOff(t *testing.T) {
	e := providersEnv(t, nil)
	w := e.adminDo("POST", "/subtitles/providers/a/test", nil)
	wantStatus(t, w, 409)
	wantError(t, w, "subtitles_off")
}

func TestSubtitleAudioSyncSetting(t *testing.T) {
	e := newEnv(t)
	get := func() bool {
		return decodeBody[settingsJSON](t, e.adminDo("GET", "/settings", nil)).SubtitleAudioSync
	}
	if !get() {
		t.Fatal("absent must be on")
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"subtitleAudioSync": false}), 200)
	if get() {
		t.Fatal("after false: still on")
	}
	var v string
	if err := e.db.QueryRow(`SELECT value FROM settings WHERE key = 'subtitle_audio_sync'`).Scan(&v); err != nil || v != "off" {
		t.Fatalf("stored = %q, %v", v, err)
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"subtitleLanguages": []string{"nl"}}), 200)
	if get() {
		t.Fatal("an unrelated PUT must not change it")
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"subtitleAudioSync": true}), 200)
	if !get() {
		t.Fatal("after true: off")
	}
}
