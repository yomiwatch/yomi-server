package httpapi

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/compat"
	"github.com/yomiwatch/yomi-server/internal/updates"
)

type fakeUpdates struct {
	v  updates.Versions
	ok bool
}

func (f fakeUpdates) Latest() (updates.Versions, bool) { return f.v, f.ok }

func withUpdates(v updates.Versions) func(*Config) {
	return func(c *Config) { c.Updates = fakeUpdates{v, true} }
}

func statusMap(t *testing.T, e *env) map[string]any {
	t.Helper()
	w := e.adminDo("GET", "/status", nil)
	wantStatus(t, w, http.StatusOK)
	return decodeBody[map[string]any](t, w)
}

func TestStatusUpdateBanner(t *testing.T) {
	rel := &updates.Release{Version: "9.9.9", Date: "2026-12-01", Notes: "n", Highlights: []string{"a"}}
	e := newEnv(t, withUpdates(updates.Versions{Stable: rel}))
	u, _ := statusMap(t, e)["update"].(map[string]any)
	if u["version"] != "9.9.9" || u["date"] != "2026-12-01" || u["notes"] != "n" {
		t.Fatalf("update = %v", u)
	}
	if h, _ := u["highlights"].([]any); len(h) != 1 || h[0] != "a" {
		t.Fatalf("highlights = %v", u["highlights"])
	}
	same := &updates.Release{Version: "1.2.3"}
	e = newEnv(t, withUpdates(updates.Versions{Stable: same}))
	if v, ok := statusMap(t, e)["update"]; !ok || v != nil {
		t.Fatalf("update = %v, %v; want null", v, ok)
	}
	e = newEnv(t) // no checker
	if v, ok := statusMap(t, e)["update"]; !ok || v != nil {
		t.Fatalf("update = %v, %v; want null", v, ok)
	}
}

func TestStatusCompatNotice(t *testing.T) {
	pl := func(level int, from string) updates.Minimum {
		return updates.Minimum{MinServerAPILevel: 1, Planned: &updates.Planned{MinServerAPILevel: level, From: from}}
	}
	e := newEnv(t, withUpdates(updates.Versions{TV: pl(compat.APILevel+1, "2027-06-01")}))
	n, _ := statusMap(t, e)["compatNotice"].(map[string]any)
	if n["component"] != "tv" || n["date"] != "2027-06-01" {
		t.Fatalf("compatNotice = %v", n)
	}
	e = newEnv(t, withUpdates(updates.Versions{Connect: pl(compat.APILevel+1, "2027-07-01")}))
	n, _ = statusMap(t, e)["compatNotice"].(map[string]any)
	if n["component"] != "connect" || n["date"] != "2027-07-01" {
		t.Fatalf("compatNotice = %v", n)
	}
	e = newEnv(t, withUpdates(updates.Versions{TV: pl(compat.APILevel, "2027-06-01")}))
	if v := statusMap(t, e)["compatNotice"]; v != nil {
		t.Fatalf("compatNotice = %v, want null", v)
	}
}

func TestStatusInstallKind(t *testing.T) {
	e := newEnv(t, func(c *Config) { c.Install = "unraid" })
	if got := statusMap(t, e)["install"]; got != "unraid" {
		t.Fatalf("install = %v", got)
	}
}

func TestStatusDeprecatedEnv(t *testing.T) {
	e := newEnv(t)
	if d, ok := statusMap(t, e)["deprecatedEnv"].([]any); !ok || len(d) != 0 {
		t.Fatalf("deprecatedEnv = %v", statusMap(t, e)["deprecatedEnv"])
	}
	e = newEnv(t, func(c *Config) { c.Deprecated = []DeprecatedEnv{{Old: "A", New: "B"}} })
	d := statusMap(t, e)["deprecatedEnv"].([]any)
	if len(d) != 1 || d[0].(map[string]any)["old"] != "A" || d[0].(map[string]any)["new"] != "B" {
		t.Fatalf("deprecatedEnv = %v", d)
	}
}

func TestSettingsUpdateCheckRoundTrip(t *testing.T) {
	e := newEnv(t)
	get := func() bool {
		w := e.adminDo("GET", "/settings", nil)
		wantStatus(t, w, 200)
		return decodeBody[map[string]any](t, w)["updateCheck"].(bool)
	}
	if !get() {
		t.Fatal("default must be on")
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"updateCheck": false}), 200)
	if get() {
		t.Fatal("want off")
	}
	if e.api.setting(t.Context(), "update_check") != "off" {
		t.Fatal("stored value must be off")
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"updateCheck": true}), 200)
	if !get() {
		t.Fatal("want on")
	}
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM settings WHERE key='update_check'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatal("row must be deleted when on")
	}
}

func TestSetupReportsAPILevel(t *testing.T) {
	e := newEnv(t)
	w := e.do(e.h, "GET", "/admin/api/v1/setup", nil)
	wantStatus(t, w, 200)
	if got := decodeBody[map[string]any](t, w)["apiLevel"]; got != float64(compat.APILevel) {
		t.Fatalf("apiLevel = %v", got)
	}
}

func TestServerInfoAPILevelAndNotice(t *testing.T) {
	e := newEnv(t)
	tok := e.pair("TV")
	get := func() map[string]any {
		w := e.do(e.h, "GET", "/api/v1/server", nil, withBearer(tok))
		wantStatus(t, w, 200)
		return decodeBody[map[string]any](t, w)
	}
	m := get()
	if m["apiLevel"] != float64(compat.APILevel) {
		t.Fatalf("apiLevel = %v", m["apiLevel"])
	}
	if v, ok := m["notice"]; !ok || v != nil {
		t.Fatalf("notice = %v, %v", v, ok)
	}
	e = newEnv(t, withUpdates(updates.Versions{TV: updates.Minimum{Planned: &updates.Planned{MinServerAPILevel: compat.APILevel + 1, From: "2027-06-01"}}}))
	tok = e.pair("TV")
	n, _ := get()["notice"].(map[string]any)
	if n["kind"] != "server_too_old_soon" || n["date"] != "2027-06-01" {
		t.Fatalf("notice = %v", n)
	}
}

func TestClientVersionLoggedOnce(t *testing.T) {
	var logs bytes.Buffer
	e := newEnv(t, func(c *Config) { c.Logger = slog.New(slog.NewJSONHandler(&logs, nil)) })
	tok := e.pair("TV")
	for _, q := range []string{"?client=tv%2F1.4.0", "?client=tv%2F1.4.0", "?client=", "", "?client=tv%2F1.5.0"} {
		wantStatus(t, e.do(e.h, "GET", "/api/v1/server"+q, nil, withBearer(tok)), 200)
	}
	var seen []string
	for _, l := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(l), &m) == nil && m["msg"] == "client version" {
			seen = append(seen, m["client"].(string))
		}
	}
	if len(seen) != 2 || seen[0] != "tv/1.4.0" || seen[1] != "tv/1.5.0" {
		t.Fatalf("logged %v", seen)
	}
}

func TestClientVersionSetCapped(t *testing.T) {
	a := &API{log: slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil))}
	for i := 0; i < 500; i++ {
		a.logClientVersion("tv/" + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + strings.Repeat("y", i))
	}
	if len(a.clientSeen) > 100 {
		t.Fatalf("set grew to %d", len(a.clientSeen))
	}
}
