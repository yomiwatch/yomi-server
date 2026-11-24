package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/events"
	"github.com/yomiwatch/yomi-server/internal/images"
	"github.com/yomiwatch/yomi-server/internal/probe"
	"github.com/yomiwatch/yomi-server/internal/scan"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
)

// eventList returns GET /events (newest first).
func (e *env) eventList() []events.Event {
	e.t.Helper()
	w := e.adminDo("GET", "/events", nil)
	wantStatus(e.t, w, http.StatusOK)
	return decodeBody[struct {
		Events []events.Event `json:"events"`
	}](e.t, w).Events
}

// eventsOf returns the events of one kind, newest first.
func (e *env) eventsOf(kind string) []events.Event {
	e.t.Helper()
	var out []events.Event
	for _, ev := range e.eventList() {
		if ev.Kind == kind {
			out = append(out, ev)
		}
	}
	return out
}

func (e *env) runScan() {
	e.t.Helper()
	wantStatus(e.t, e.adminDo("POST", "/libraries/"+itoa(e.lib)+"/scan", map[string]string{}), http.StatusAccepted)
	e.api.Wait()
}

func TestEventsAfterScan(t *testing.T) {
	e := newEnv(t)
	e.scanner.scan = func(ctx context.Context, id int64) (scan.Result, error) {
		return scan.Result{Added: 3, Updated: 1}, nil
	}
	e.runScan()
	got := e.eventsOf("items_added")
	if len(got) != 1 {
		t.Fatalf("items_added events = %+v, want 1", e.eventList())
	}
	ev := got[0]
	if ev.Data["count"] != float64(3) || len(ev.Data) != 1 || ev.LibraryID == nil || *ev.LibraryID != e.lib {
		t.Fatalf("items_added = %+v, want {count: 3} for library %d", ev, e.lib)
	}
	if !ev.At.Equal(e.clock.now()) {
		t.Fatalf("at = %v, want %v", ev.At, e.clock.now())
	}

	// A failed scan gives scan_failed with a code, never the error text.
	e.scanner.scan = func(ctx context.Context, id int64) (scan.Result, error) {
		return scan.Result{}, errors.New("library folder /media/movies is empty; is it not mounted?")
	}
	e.runScan()
	failed := e.eventsOf("scan_failed")
	if len(failed) != 1 || failed[0].Data["code"] != "scan_failed" || len(failed[0].Data) != 1 || *failed[0].LibraryID != e.lib {
		t.Fatalf("scan_failed = %+v", failed)
	}

	// limit
	w := e.adminDo("GET", "/events?limit=1", nil)
	wantStatus(t, w, http.StatusOK)
	if l := decodeBody[struct {
		Events []events.Event `json:"events"`
	}](t, w).Events; len(l) != 1 || l[0].Kind != "scan_failed" {
		t.Fatalf("limit=1: %+v", l)
	}
	w = e.adminDo("GET", "/events?limit=x", nil)
	wantStatus(t, w, http.StatusBadRequest)
	wantError(t, w, "invalid_paging")
}

func TestUnrecognizedEventsCapped(t *testing.T) {
	e := newEnv(t)
	at := e.clock.now().Unix()
	// An unrecognized movie from an earlier scan does not count.
	old, _ := e.movie("Old", probeH264, "")
	e.db.Exec(`UPDATE items SET status = 'unrecognized' WHERE id = ?`, old)
	var ids []int64
	e.scanner.scan = func(ctx context.Context, id int64) (scan.Result, error) {
		for i := range 8 {
			r, err := e.db.Exec(`INSERT INTO items(kind, library_id, title, sort_title, status, added_at)
				VALUES('movie', ?, ?, ?, 'unrecognized', ?)`, id, fmt.Sprintf("x%d", i), fmt.Sprintf("x%d", i), at)
			if err != nil {
				return scan.Result{}, err
			}
			item, _ := r.LastInsertId()
			ids = append(ids, item)
			e.db.Exec(`INSERT INTO files(item_id, path) VALUES(?, ?)`, item, fmt.Sprintf("/media/movies/x%d.mkv", i))
		}
		// And one recognised movie.
		e.db.Exec(`INSERT INTO items(kind, library_id, title, sort_title, status, added_at) VALUES('movie', ?, 'Alien', 'alien', 'ok', ?)`, id, at)
		return scan.Result{Added: 9}, nil
	}
	e.runScan()
	got := e.eventsOf("unrecognized")
	if len(got) != 6 {
		t.Fatalf("unrecognized events = %d (%+v), want 5 + 1 summary", len(got), got)
	}
	var single, summary int
	for _, ev := range got {
		if c, ok := ev.Data["count"]; ok {
			summary++
			if c != float64(8) || ev.ItemID != nil || ev.LibraryID == nil || *ev.LibraryID != e.lib {
				t.Errorf("summary = %+v, want {count: 8}", ev)
			}
			continue
		}
		single++
		if ev.ItemID == nil || *ev.ItemID == old || ev.Data["path"] == "" || ev.Data["path"] == nil || ev.Data["reason"] != "name" {
			t.Errorf("single = %+v", ev)
		}
	}
	if single != 5 || summary != 1 {
		t.Fatalf("single %d, summary %d", single, summary)
	}
	if e.eventsOf("items_added")[0].Data["count"] != float64(9) {
		t.Fatalf("items_added = %+v", e.eventsOf("items_added"))
	}
}

func TestEventOnClaimAndUnpair(t *testing.T) {
	e := newEnv(t)
	e.pair("Living room")
	paired := e.eventsOf("device_paired")
	if len(paired) != 1 || paired[0].Data["name"] != "Living room" || paired[0].DeviceID == nil {
		t.Fatalf("device_paired = %+v", paired)
	}
	dev := *paired[0].DeviceID
	wantStatus(t, e.adminDo("DELETE", "/devices/"+itoa(dev), nil), http.StatusNoContent)
	removed := e.eventsOf("device_removed")
	if len(removed) != 1 || removed[0].Data["name"] != "Living room" {
		t.Fatalf("device_removed = %+v", removed)
	}
	// Removing an unknown device writes nothing.
	e.adminDo("DELETE", "/devices/9999", nil)
	if n := len(e.eventsOf("device_removed")); n != 1 {
		t.Fatalf("device_removed events = %d, want 1", n)
	}

	wantStatus(t, e.adminDo("POST", "/hardware/test", nil), http.StatusOK)
	hwEv := e.eventsOf("hardware_tested")
	if len(hwEv) != 1 || hwEv[0].Data["kind"] != "vaapi" {
		t.Fatalf("hardware_tested = %+v", hwEv)
	}
}

func TestEventOnAdminAddRemove(t *testing.T) {
	e := newEnv(t)
	w := e.adminDo("POST", "/admins", map[string]string{"username": "bob"})
	wantStatus(t, w, http.StatusCreated)
	body := decodeBody[map[string]any](t, w)
	id := int64(body["admin"].(map[string]any)["id"].(float64))
	added := e.eventsOf("admin_added")
	if len(added) != 1 || added[0].Data["username"] != "bob" || len(added[0].Data) != 1 {
		t.Fatalf("admin_added = %+v", added)
	}
	wantStatus(t, e.adminDo("DELETE", "/admins/"+itoa(id), nil), http.StatusNoContent)
	removed := e.eventsOf("admin_removed")
	if len(removed) != 1 || removed[0].Data["username"] != "bob" {
		t.Fatalf("admin_removed = %+v", removed)
	}
	// A refused removal (yourself) writes nothing.
	me := decodeBody[map[string]any](t, e.adminDo("GET", "/me", nil))
	e.adminDo("DELETE", "/admins/"+itoa(int64(me["id"].(float64))), nil)
	if n := len(e.eventsOf("admin_removed")); n != 1 {
		t.Fatalf("admin_removed events = %d, want 1", n)
	}
}

// With the real scanner and TMDB matcher (TMDB finds nothing): a title
// TMDB cannot match gives unrecognized {reason: "no_match"} after the
// enrichment, an unparseable episode name {reason: "name"}; one event per
// item.
func TestUnrecognizedAfterEnrichment(t *testing.T) {
	var mu sync.Mutex
	var searches []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/search/") {
			mu.Lock()
			searches = append(searches, r.URL.Path+"?"+r.URL.Query().Get("query"))
			mu.Unlock()
			w.Write([]byte(`{"page":1,"results":[],"total_results":0,"total_pages":0}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	e := newEnv(t, func(c *Config) {
		c.Scanner = scan.New(c.DB, func(ctx context.Context, path string) (probe.Info, []byte, error) {
			return probe.Info{Video: probe.Video{Codec: "h264"}}, []byte(`{}`), nil
		}, c.Now)
		c.Matcher = tmdb.NewMatcher(c.DB, tmdb.New(func() string { return "key" }, srv.URL, srv.URL), images.New(t.TempDir()))
	})
	write := func(rel string) {
		p := filepath.Join(e.media, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("video"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("movies/film_2019_final.mkv")
	write("series/Dark/S01E01.mkv")
	write("series/Show/random clip.mkv")
	r, err := e.db.Exec(`INSERT INTO libraries(kind, path) VALUES('series', ?)`, filepath.Join(e.media, "series"))
	if err != nil {
		t.Fatal(err)
	}
	seriesLib, _ := r.LastInsertId()

	e.runScan()
	wantStatus(t, e.adminDo("POST", "/libraries/"+itoa(seriesLib)+"/scan", map[string]string{}), http.StatusAccepted)
	e.api.Wait()
	mu.Lock()
	searched := len(searches)
	mu.Unlock()
	if searched == 0 {
		t.Fatal("TMDB was not searched")
	}

	itemOf := func(where string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := e.db.QueryRow(`SELECT id FROM items WHERE `+where, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", where, err)
		}
		return id
	}
	movie := itemOf(`kind = 'movie' AND status = 'unrecognized'`)
	dark := itemOf(`kind = 'series' AND title = 'Dark' AND status = 'unrecognized'`)
	clip := itemOf(`kind = 'episode' AND title = 'random clip' AND status = 'unrecognized'`)

	got := map[int64]events.Event{}
	for _, ev := range e.eventsOf("unrecognized") {
		if ev.ItemID == nil {
			t.Fatalf("unexpected summary %+v", ev)
		}
		if _, dup := got[*ev.ItemID]; dup {
			t.Fatalf("two unrecognized events for item %d", *ev.ItemID)
		}
		got[*ev.ItemID] = ev
	}
	if len(got) != 3 {
		t.Fatalf("unrecognized events = %+v, want movie, Dark and the clip", got)
	}
	if d := got[movie].Data; d["reason"] != "no_match" || d["path"] != filepath.Join(e.media, "movies/film_2019_final.mkv") {
		t.Errorf("movie = %v", d)
	}
	if d := got[dark].Data; d["reason"] != "no_match" || d["path"] != filepath.Join(e.media, "series/Dark/S01E01.mkv") {
		t.Errorf("series = %v", d)
	}
	if d := got[clip].Data; d["reason"] != "name" || d["path"] != filepath.Join(e.media, "series/Show/random clip.mkv") {
		t.Errorf("clip = %v", d)
	}
	if ev := got[movie]; ev.LibraryID == nil || *ev.LibraryID != e.lib {
		t.Errorf("movie libraryId = %v", ev.LibraryID)
	}

	// A second scan adds nothing and writes no new unrecognized events.
	e.runScan()
	if n := len(e.eventsOf("unrecognized")); n != 3 {
		t.Fatalf("after a rescan: %d unrecognized events, want 3", n)
	}
}
