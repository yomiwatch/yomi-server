package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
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
}

// addProviders adds the providers on the Providers page (and switches
// them on when they are available).
func (e *env) addProviders(ids ...string) {
	e.t.Helper()
	for _, id := range ids {
		wantStatus(e.t, e.adminDo("POST", "/providers/"+id, nil), 200)
	}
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
	e.addProviders("a", "b")
	w := e.adminDo("GET", "/subtitles/providers", nil)
	wantStatus(t, w, 200)
	if strings.Contains(w.Body.String(), "s3cret") || strings.Contains(w.Body.String(), `"fields"`) {
		t.Fatalf("secret or fields returned: %s", w.Body)
	}
	ps := decodeBody[[]providerOut](t, w)
	if len(ps) != 2 || ps[0].ID != "a" || ps[0].Name != "Provider a" || !ps[0].Available || !ps[0].Configured || !ps[0].Quota || !ps[0].Enabled {
		t.Fatalf("a = %+v", ps)
	}
	if ps[1].Available || ps[1].Configured || ps[1].Quota || ps[1].Enabled {
		t.Fatalf("b = %+v", ps[1])
	}
}

func TestSubtitleProvidersOnlyAdded(t *testing.T) {
	e := providersEnv(t, nil)
	if ps := e.providers(); len(ps) != 0 {
		t.Fatalf("nothing added: %+v", ps)
	}
	e.addProviders("b")
	if ps := e.providers(); providerIDs(ps) != "b" {
		t.Fatalf("after adding b = %s", providerIDs(ps))
	}
}

// A server from before the Providers page has subtitle_providers but no
// providers_added: a provider that was switched on stays added.
func TestSubtitleProvidersUpgradeKeepsOpenSubtitles(t *testing.T) {
	e := newEnv(t, func(c *Config) {
		c.SubtitleProviders = []subprovider.Provider{fakeProvider{id: "opensubtitles", available: true}}
	})
	if err := e.api.setSetting(context.Background(), subsettings.KeyProviders, `[{"id":"opensubtitles","enabled":true}]`); err != nil {
		t.Fatal(err)
	}
	ps := e.providers()
	if len(ps) != 1 || ps[0].ID != "opensubtitles" || !ps[0].Enabled {
		t.Fatalf("providers = %+v", ps)
	}
}

// An upgraded server (or a new install: OpenSubtitles is on by default)
// has no providers_added yet. The start stores it once, so switching
// OpenSubtitles off does not take it off the list, and it can be switched
// on again.
func TestSubtitleProvidersUpgradeSwitchOffAndOn(t *testing.T) {
	e := newEnv(t, func(c *Config) {
		c.SubtitleProviders = []subprovider.Provider{fakeProvider{id: "opensubtitles", available: true}}
	})
	ctx := context.Background()
	if _, err := e.db.ExecContext(ctx, `DELETE FROM settings WHERE key = 'providers_added'`); err != nil {
		t.Fatal(err)
	}
	if err := e.api.setSetting(ctx, subsettings.KeyProviders, `[{"id":"opensubtitles","enabled":true}]`); err != nil {
		t.Fatal(err)
	}
	e.api.storeProvidersAdded(ctx) // what New does at the start
	if got := e.api.setting(ctx, "providers_added"); got != `["tmdb","opensubtitles"]` {
		t.Fatalf("providers_added = %q", got)
	}
	wantStatus(t, e.adminDo("PUT", "/subtitles/providers", map[string]any{"enabled": map[string]bool{"opensubtitles": false}}), 200)
	if ps := e.providers(); len(ps) != 1 || ps[0].Enabled {
		t.Fatalf("switched off = %+v", ps)
	}
	wantStatus(t, e.adminDo("PUT", "/subtitles/providers", map[string]any{"enabled": map[string]bool{"opensubtitles": true}}), 200)
	if ps := e.providers(); len(ps) != 1 || !ps[0].Enabled {
		t.Fatalf("switched on again = %+v", ps)
	}
	// A later start keeps what is stored.
	wantStatus(t, e.adminDo("DELETE", "/providers/opensubtitles", nil), 204)
	e.api.storeProvidersAdded(ctx)
	if ps := e.providers(); len(ps) != 0 {
		t.Fatalf("removed = %+v", ps)
	}
}

// A new install stores providers_added at once.
func TestProvidersAddedStoredAtStart(t *testing.T) {
	e := providersEnv(t, nil)
	if got := e.api.setting(context.Background(), "providers_added"); got != `["tmdb"]` {
		t.Fatalf("providers_added = %q", got)
	}
}

func TestAddSubtitleProviderSwitchesItOn(t *testing.T) {
	e := providersEnv(t, nil)
	e.addProviders("b") // not available: stays off
	e.addProviders("a")
	ps := e.providers()
	if providerIDs(ps) != "a,b" || !ps[0].Enabled || ps[1].Enabled {
		t.Fatalf("providers = %+v", ps)
	}
	// Removing switches it off; adding again switches it on.
	wantStatus(t, e.adminDo("DELETE", "/providers/a", nil), 204)
	e.addProviders("a")
	if ps := e.providers(); !ps[0].Enabled {
		t.Fatalf("re-added = %+v", ps)
	}
}

func TestGetProvidersRemaining(t *testing.T) {
	e := providersEnv(t, nil)
	e.addProviders("a")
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
	e.addProviders("a", "b")
	wantStatus(t, e.adminDo("PUT", "/subtitles/providers", map[string]any{"enabled": map[string]bool{"a": false}}), 200)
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
	// A fields key is ignored.
	wantStatus(t, e.adminDo("PUT", "/subtitles/providers", map[string]any{"fields": map[string]map[string]string{"a": {"username": "x"}}}), 200)
	if e.api.setting(context.Background(), "subprovider.a.username") != "" {
		t.Fatal("fields were stored")
	}
}

func TestPutProvidersOrderMustListKnownIds(t *testing.T) {
	e := providersEnv(t, nil)
	e.addProviders("a", "b")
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
}

func TestPutSubtitleProvidersRejectsNotAdded(t *testing.T) {
	e := providersEnv(t, nil)
	before := e.api.setting(context.Background(), subsettings.KeyProviders)
	for _, body := range []map[string]any{
		{"enabled": map[string]bool{"a": true}},
		{"enabled": map[string]bool{"a": false}},
		{"order": []string{"a"}},
	} {
		w := e.adminDo("PUT", "/subtitles/providers", body)
		wantStatus(t, w, 400)
		wantError(t, w, "provider_not_added")
	}
	if v := e.api.setting(context.Background(), subsettings.KeyProviders); v != before {
		t.Fatalf("stored %s", v)
	}
}

func TestPutProvidersEnableUnavailable(t *testing.T) {
	e := providersEnv(t, nil)
	e.addProviders("b")
	w := e.adminDo("PUT", "/subtitles/providers", map[string]any{"enabled": map[string]bool{"b": true}})
	wantStatus(t, w, 400)
	wantError(t, w, "provider_unavailable")
	wantStatus(t, e.adminDo("PUT", "/subtitles/providers", map[string]any{"enabled": map[string]bool{"b": false}}), 200)
}

func TestProviderEndpointsAuth(t *testing.T) {
	e := providersEnv(t, &fakeSubtitles{})
	e.setupAdmin()
	for _, r := range [][2]string{{"GET", "/subtitles/providers"}, {"PUT", "/subtitles/providers"}} {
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
