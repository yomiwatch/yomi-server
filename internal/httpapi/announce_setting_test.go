package httpapi

import "testing"

func announceLANSetting(t *testing.T, e *env) bool {
	t.Helper()
	w := e.adminDo("GET", "/settings", nil)
	wantStatus(t, w, 200)
	return decodeBody[map[string]any](t, w)["announceLan"].(bool)
}

func TestAnnounceLANDefaultOn(t *testing.T) {
	e := newEnv(t)
	if !announceLANSetting(t, e) {
		t.Fatal("default must be on")
	}
	if !e.api.AnnounceOnLAN(t.Context()) {
		t.Fatal("AnnounceOnLAN must default to true")
	}
}

func TestAnnounceLANOff(t *testing.T) {
	e := newEnv(t)
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"announceLan": false}), 200)
	if announceLANSetting(t, e) {
		t.Fatal("want off")
	}
	if e.api.AnnounceOnLAN(t.Context()) {
		t.Fatal("AnnounceOnLAN must be false")
	}
	if e.api.setting(t.Context(), "announce_lan") != "off" {
		t.Fatal("stored value must be off")
	}
	wantStatus(t, e.adminDo("PUT", "/settings", map[string]any{"announceLan": true}), 200)
	if !announceLANSetting(t, e) || !e.api.AnnounceOnLAN(t.Context()) {
		t.Fatal("want on")
	}
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM settings WHERE key='announce_lan'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatal("row must be deleted when on")
	}
}
