package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/subprovider"
)

type provOut struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Added      bool   `json:"added"`
	Available  bool   `json:"available"`
	Configured bool   `json:"configured"`
	Removable  bool   `json:"removable"`
	Testable   bool   `json:"testable"`
	Quota      bool   `json:"quota"`
	Remaining  *int   `json:"remaining"`
	KeySource  string `json:"keySource"`
	Fields     []struct {
		Name   string  `json:"name"`
		Secret bool    `json:"secret"`
		Value  *string `json:"value"`
		Set    bool    `json:"set"`
	} `json:"fields"`
}

func (e *env) providerList() map[string]provOut {
	e.t.Helper()
	w := e.adminDo("GET", "/providers", nil)
	wantStatus(e.t, w, 200)
	out := map[string]provOut{}
	for _, p := range decodeBody[[]provOut](e.t, w) {
		out[p.ID] = p
	}
	return out
}

func TestProvidersList(t *testing.T) {
	e := providersEnv(t, &fakeSubtitles{})
	w := e.adminDo("GET", "/providers", nil)
	wantStatus(t, w, 200)
	list := decodeBody[[]provOut](t, w)
	if len(list) != 3 || list[0].ID != "tmdb" || list[1].ID != "a" || list[2].ID != "b" {
		t.Fatalf("list = %s", w.Body)
	}
	tm, a := list[0], list[1]
	if tm.Kind != "metadata" || !tm.Added || tm.Removable || tm.Testable || tm.KeySource != "builtin" || !tm.Available {
		t.Fatalf("tmdb = %+v", tm)
	}
	if a.Kind != "subtitles" || a.Added || !a.Removable || !a.Testable || !a.Quota || a.Configured {
		t.Fatalf("a = %+v", a)
	}
}

func TestProvidersHideSecrets(t *testing.T) {
	e := providersEnv(t, &fakeSubtitles{})
	ctx := context.Background()
	wantStatus(t, e.adminDo("POST", "/providers/a", nil), 200)
	for k, v := range map[string]string{"subprovider.a.username": "u", "subprovider.a.password": "p", "tmdb_key": "k"} {
		if err := e.api.setSetting(ctx, k, v); err != nil {
			t.Fatal(err)
		}
	}
	list := e.providerList()
	for _, id := range []string{"tmdb", "a"} {
		for _, f := range list[id].Fields {
			if f.Secret && (f.Value != nil || !f.Set) {
				t.Fatalf("%s %s = %+v", id, f.Name, f)
			}
		}
	}
	if list["a"].Fields[0].Value == nil || *list["a"].Fields[0].Value != "u" || !list["a"].Added || !list["a"].Configured {
		t.Fatalf("a = %+v", list["a"])
	}
	if strings.Contains(e.adminDo("GET", "/providers", nil).Body.String(), `"p"`) {
		t.Fatal("secret leaked")
	}
}

func TestProvidersTMDBOwnKey(t *testing.T) {
	e := providersEnv(t, &fakeSubtitles{})
	w := e.adminDo("PUT", "/providers/tmdb", map[string]any{"fields": map[string]string{"key": "abc"}})
	wantStatus(t, w, 200)
	if p := decodeBody[provOut](t, w); p.KeySource != "own" {
		t.Fatalf("keySource = %q", p.KeySource)
	}
	if e.api.TMDBKey() != "abc" {
		t.Fatalf("key = %q", e.api.TMDBKey())
	}
	w = e.adminDo("PUT", "/providers/tmdb", map[string]any{"fields": map[string]string{"key": ""}})
	wantStatus(t, w, 200)
	if p := decodeBody[provOut](t, w); p.KeySource != "builtin" {
		t.Fatalf("keySource = %q", p.KeySource)
	}
	w = e.adminDo("PUT", "/providers/tmdb", map[string]any{"fields": map[string]string{"key": "a b"}})
	wantStatus(t, w, 400)
	wantError(t, w, "invalid_provider_field")
}

func storedAdded(t *testing.T, e *env) []string {
	t.Helper()
	var got []string
	raw := e.api.setting(context.Background(), "providers_added")
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("providers_added = %q", raw)
	}
	return got
}

func TestAddProvider(t *testing.T) {
	e := providersEnv(t, &fakeSubtitles{})
	for range 2 { // idempotent
		w := e.adminDo("POST", "/providers/a", nil)
		wantStatus(t, w, 200)
		if p := decodeBody[provOut](t, w); !p.Added {
			t.Fatalf("a = %+v", p)
		}
	}
	got := storedAdded(t, e)
	if len(got) != 2 || !(got[0] == "tmdb" && got[1] == "a" || got[0] == "a" && got[1] == "tmdb") {
		t.Fatalf("providers_added = %v", got)
	}
	w := e.adminDo("POST", "/providers/zzz", nil)
	wantStatus(t, w, 400)
	wantError(t, w, "unknown_provider")
}

func TestRemoveProviderDisablesIt(t *testing.T) {
	e := providersEnv(t, &fakeSubtitles{})
	ctx := context.Background()
	wantStatus(t, e.adminDo("POST", "/providers/a", nil), 200) // added and switched on
	wantStatus(t, e.adminDo("PUT", "/providers/a", map[string]any{
		"fields": map[string]string{"username": "u", "password": "p"},
	}), 200)
	if !strings.Contains(e.api.setting(ctx, "subtitle_providers"), `{"id":"a","enabled":true}`) {
		t.Fatalf("not switched on: %q", e.api.setting(ctx, "subtitle_providers"))
	}
	wantStatus(t, e.adminDo("DELETE", "/providers/a", nil), 204)
	if !strings.Contains(e.api.setting(ctx, "subtitle_providers"), `{"id":"a","enabled":false}`) {
		t.Fatalf("subtitle_providers = %q", e.api.setting(ctx, "subtitle_providers"))
	}
	if e.api.setting(ctx, "subprovider.a.username") != "" || e.api.setting(ctx, "subprovider.a.password") != "" {
		t.Fatal("fields kept")
	}
	if e.providerList()["a"].Added {
		t.Fatal("still added")
	}
}

func TestRemoveTMDB(t *testing.T) {
	e := providersEnv(t, &fakeSubtitles{})
	w := e.adminDo("DELETE", "/providers/tmdb", nil)
	wantStatus(t, w, 409)
	wantError(t, w, "provider_not_removable")
}

func TestPutFieldsNotAdded(t *testing.T) {
	e := providersEnv(t, &fakeSubtitles{})
	w := e.adminDo("PUT", "/providers/a", map[string]any{"fields": map[string]string{"username": "u"}})
	wantStatus(t, w, 400)
	wantError(t, w, "provider_not_added")
	wantStatus(t, e.adminDo("POST", "/providers/a", nil), 200)
	w = e.adminDo("PUT", "/providers/a", map[string]any{"fields": map[string]string{"username": "a b"}})
	wantStatus(t, w, 400)
	wantError(t, w, "invalid_provider_field")
	w = e.adminDo("PUT", "/providers/a", map[string]any{"fields": map[string]string{"username": " u "}})
	wantStatus(t, w, 200)
	if p := decodeBody[provOut](t, w); p.Fields[0].Value == nil || *p.Fields[0].Value != "u" {
		t.Fatalf("a = %s", w.Body)
	}
}

func TestTestProvider(t *testing.T) {
	five := 5
	f := &fakeSubtitles{testRemaining: &five}
	e := providersEnv(t, f)
	ctx := context.Background()
	for k, v := range map[string]string{"subprovider.a.username": "u", "subprovider.a.password": "p1"} {
		if err := e.api.setSetting(ctx, k, v); err != nil {
			t.Fatal(err)
		}
	}
	w := e.adminDo("POST", "/providers/a/test", map[string]any{"fields": map[string]string{"password": "p2"}})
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
	wantStatus(t, e.adminDo("POST", "/providers/a/test", nil), 200)
	if !reflect.DeepEqual(f.testCfg, subprovider.Config{"username": "u", "password": "p1"}) {
		t.Fatalf("service got %v", f.testCfg)
	}
	w = e.adminDo("POST", "/providers/a/test", map[string]any{"fields": map[string]string{"nope": "x"}})
	wantStatus(t, w, 400)
	wantError(t, w, "invalid_provider_field")
	f.testRemaining = nil
	if w = e.adminDo("POST", "/providers/a/test", nil); !strings.Contains(w.Body.String(), `"remaining":null`) {
		t.Fatalf("answer = %s", w.Body)
	}
	w = e.adminDo("POST", "/providers/tmdb/test", nil)
	wantStatus(t, w, 400)
	wantError(t, w, "provider_not_testable")
	w = e.adminDo("POST", "/providers/zzz/test", nil)
	wantStatus(t, w, 400)
	wantError(t, w, "unknown_provider")
}

func TestProvidersAuth(t *testing.T) {
	e := providersEnv(t, &fakeSubtitles{})
	e.setupAdmin()
	for _, r := range [][2]string{{"GET", "/providers"}, {"POST", "/providers/a"}, {"DELETE", "/providers/a"},
		{"PUT", "/providers/a"}, {"POST", "/providers/a/test"}} {
		w := e.do(e.h, r[0], "/admin/api/v1"+r[1], nil, withHeader("Content-Type", "application/json"))
		if w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden {
			t.Fatalf("%v without login: %d", r, w.Code)
		}
	}
}
