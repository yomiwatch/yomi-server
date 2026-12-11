package httpapi

import (
	"context"
	"net/http"
	"reflect"
	"sync"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/providers"
	"github.com/yomiwatch/yomi-server/internal/segsettings"
	"github.com/yomiwatch/yomi-server/internal/subprovider"
)

type fakeSegments struct {
	mu     sync.Mutex
	status segsettings.Status
	queued []int64
}

func (f *fakeSegments) Status(context.Context) (segsettings.Status, error) { return f.status, nil }
func (f *fakeSegments) Queue(id int64) {
	f.mu.Lock()
	f.queued = append(f.queued, id)
	f.mu.Unlock()
}

func (f *fakeSegments) queue() []int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int64(nil), f.queued...)
}

// segmentsEnv has TheIntroDB as an extra provider; f nil: no segment worker.
func segmentsEnv(t *testing.T, f *fakeSegments) *env {
	t.Helper()
	return newEnv(t, func(c *Config) {
		c.Providers = []providers.Entry{{ID: "theintrodb", Name: "TheIntroDB", Kind: providers.KindSegments,
			Fields: []subprovider.Field{{Name: "apiKey", Secret: true, Optional: true, Max: 256}}, Removable: true,
			DefaultAdded: func(providers.Getter) bool { return true }}}
		if f != nil {
			c.SegmentService = f
		}
	})
}

type segmentSourceOut struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

func TestSegmentSourcesGet(t *testing.T) {
	e := segmentsEnv(t, &fakeSegments{})
	w := e.adminDo("GET", "/segments/sources", nil)
	wantStatus(t, w, 200)
	want := []segmentSourceOut{{"chapters", "Chapters", true}, {"theintrodb", "TheIntroDB", true}}
	if got := decodeBody[[]segmentSourceOut](t, w); !reflect.DeepEqual(got, want) {
		t.Fatalf("sources = %+v", got)
	}
}

func TestSegmentSourcesPut(t *testing.T) {
	e := segmentsEnv(t, nil)
	w := e.adminDo("PUT", "/segments/sources", map[string]any{"order": []string{"theintrodb"}, "enabled": map[string]bool{"chapters": false}})
	wantStatus(t, w, 200)
	want := []segmentSourceOut{{"theintrodb", "TheIntroDB", true}, {"chapters", "Chapters", false}}
	if got := decodeBody[[]segmentSourceOut](t, w); !reflect.DeepEqual(got, want) {
		t.Fatalf("answer = %+v", got)
	}
	if got := decodeBody[[]segmentSourceOut](t, e.adminDo("GET", "/segments/sources", nil)); !reflect.DeepEqual(got, want) {
		t.Fatalf("sources = %+v", got)
	}
	// Only the switch: the order stays.
	w = e.adminDo("PUT", "/segments/sources", map[string]any{"enabled": map[string]bool{"theintrodb": false}})
	wantStatus(t, w, 200)
	want = []segmentSourceOut{{"theintrodb", "TheIntroDB", false}, {"chapters", "Chapters", false}}
	if got := decodeBody[[]segmentSourceOut](t, w); !reflect.DeepEqual(got, want) {
		t.Fatalf("answer = %+v", got)
	}
	for _, body := range []map[string]any{
		{"order": []string{"tmdb"}}, {"order": []string{"zzz"}}, {"enabled": map[string]bool{"zzz": true}},
	} {
		w = e.adminDo("PUT", "/segments/sources", body)
		wantStatus(t, w, 400)
		wantError(t, w, "unknown_provider")
	}
	// Removed: not listed, and not to be switched on.
	wantStatus(t, e.adminDo("DELETE", "/providers/theintrodb", nil), http.StatusNoContent)
	w = e.adminDo("PUT", "/segments/sources", map[string]any{"enabled": map[string]bool{"theintrodb": true}})
	wantStatus(t, w, 400)
	wantError(t, w, "provider_not_added")
	w = e.adminDo("PUT", "/segments/sources", map[string]any{"order": []string{"theintrodb", "chapters"}})
	wantStatus(t, w, 400)
	wantError(t, w, "provider_not_added")
	if got := decodeBody[[]segmentSourceOut](t, e.adminDo("GET", "/segments/sources", nil)); !reflect.DeepEqual(got, []segmentSourceOut{{"chapters", "Chapters", false}}) {
		t.Fatalf("sources after removal = %+v", got)
	}
}

func TestSegmentStatus(t *testing.T) {
	f := &fakeSegments{status: segsettings.Status{Enabled: true, Files: 10, WithSegments: 4, Queued: 2, StoppedUntil: 1700000000}}
	e := segmentsEnv(t, f)
	w := e.adminDo("GET", "/segments/status", nil)
	wantStatus(t, w, 200)
	if got := decodeBody[segsettings.Status](t, w); got != f.status {
		t.Fatalf("status = %s", w.Body)
	}
	e = segmentsEnv(t, nil)
	w = e.adminDo("GET", "/segments/status", nil)
	wantStatus(t, w, http.StatusConflict)
	wantError(t, w, "segments_off")
}

func TestSegmentsAuth(t *testing.T) {
	e := segmentsEnv(t, &fakeSegments{})
	e.setupAdmin()
	for _, r := range [][2]string{{"GET", "/segments/sources"}, {"PUT", "/segments/sources"}, {"GET", "/segments/status"}} {
		w := e.do(e.h, r[0], "/admin/api/v1"+r[1], map[string]any{}, withHeader("Content-Type", "application/json"))
		if w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden {
			t.Fatalf("%v without login: %d", r, w.Code)
		}
	}
}

func TestItemDetailQueuesSegments(t *testing.T) {
	f := &fakeSegments{}
	e := segmentsEnv(t, f)
	_, sesTok, _ := e.tvSession()
	m, file := e.movie("Film", probeH264, "")
	wantStatus(t, e.do(e.h, "GET", "/api/v1/items/"+itoa(m), nil, withBearer(sesTok)), http.StatusOK)
	if got := f.queue(); !reflect.DeepEqual(got, []int64{m}) {
		t.Fatalf("queued = %v", got)
	}
	// Looked up already: not queued again.
	if _, err := e.db.Exec(`INSERT INTO segment_lookups(file_id, source, checked_at, result) VALUES(?, 'theintrodb', 1, 'not_found')`, file); err != nil {
		t.Fatal(err)
	}
	wantStatus(t, e.do(e.h, "GET", "/api/v1/items/"+itoa(m), nil, withBearer(sesTok)), http.StatusOK)
	if got := f.queue(); len(got) != 1 {
		t.Fatalf("queued = %v", got)
	}
	// Without a segment worker the page still works.
	e = segmentsEnv(t, nil)
	_, sesTok, _ = e.tvSession()
	m, _ = e.movie("Film", probeH264, "")
	wantStatus(t, e.do(e.h, "GET", "/api/v1/items/"+itoa(m), nil, withBearer(sesTok)), http.StatusOK)
}
