package httpapi

import (
	"net/http"
	"testing"
)

func TestPutWatchedMovieAndSeries(t *testing.T) {
	e := newEnv(t)
	_, ses, pid := e.tvSession()
	m, _ := e.movie("Alpha", probeH264, "")
	ser, season, ep := e.series("Show")
	progress := func(id int64) (watched, row bool) {
		var w int
		if err := e.db.QueryRow(`SELECT watched FROM progress WHERE profile_id = ? AND item_id = ?`, pid, id).Scan(&w); err != nil {
			return false, false
		}
		return w == 1, true
	}
	put := func(id int64, body any) int {
		return e.do(e.h, "PUT", "/api/v1/watched/"+itoa(id), body, withBearer(ses)).Code
	}

	if c := put(m, map[string]any{"watched": true}); c != http.StatusNoContent {
		t.Fatalf("status %d", c)
	}
	if w, _ := progress(m); !w {
		t.Fatal("movie not watched")
	}
	if c := put(m, map[string]any{"watched": false}); c != http.StatusNoContent {
		t.Fatalf("status %d", c)
	}
	if _, row := progress(m); row {
		t.Fatal("movie progress left")
	}
	for _, id := range []int64{ser, season} {
		if c := put(id, map[string]any{"watched": true}); c != http.StatusNoContent {
			t.Fatalf("status %d", c)
		}
		if w, _ := progress(ep); !w {
			t.Fatalf("episode not watched after marking %d", id)
		}
		put(id, map[string]any{"watched": false})
		if _, row := progress(ep); row {
			t.Fatal("episode progress left")
		}
	}
}

func TestPutWatchedErrors(t *testing.T) {
	e := newEnv(t)
	_, ses, pid := e.tvSession()
	m16, _ := e.movie("Sixteen", probeH264, "")
	e.rate(m16, 16)
	e.limit(pid, 12)
	body := map[string]any{"watched": true}
	wantError(t, e.do(e.h, "PUT", "/api/v1/watched/"+itoa(m16), body, withBearer(ses)), "item_not_found")
	wantError(t, e.do(e.h, "PUT", "/api/v1/watched/99999", body, withBearer(ses)), "item_not_found")
	wantStatus(t, e.do(e.h, "PUT", "/api/v1/watched/abc", body, withBearer(ses)), http.StatusNotFound)
	m, _ := e.movie("Free", probeH264, "")
	// watched is required.
	wantStatus(t, e.do(e.h, "PUT", "/api/v1/watched/"+itoa(m), map[string]any{}, withBearer(ses)), http.StatusBadRequest)
}

// hideSpoilers: default on, read everywhere a profile is sent, set through
// the admin and the household endpoints.
func TestHideSpoilersDefaultAndTVList(t *testing.T) {
	e := newEnv(t)
	p := e.profile("Anna")
	devTok := e.pair("TV")
	read := func() any {
		w := e.do(e.h, "GET", "/api/v1/server", nil, withBearer(devTok))
		wantStatus(t, w, 200)
		body := decodeBody[struct {
			Profiles []map[string]any `json:"profiles"`
		}](t, w)
		if len(body.Profiles) != 1 {
			t.Fatalf("profiles = %v", body.Profiles)
		}
		return body.Profiles[0]["hideSpoilers"]
	}
	if got := read(); got != true {
		t.Fatalf("hideSpoilers = %v, want true", got)
	}
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(p), map[string]any{"hideSpoilers": false}), http.StatusNoContent)
	if got := read(); got != false {
		t.Fatalf("hideSpoilers = %v, want false", got)
	}
	// Absent = unchanged.
	wantStatus(t, e.adminDo("PUT", "/profiles/"+itoa(p), map[string]any{"name": "Anna B"}), http.StatusNoContent)
	if got := read(); got != false {
		t.Fatalf("hideSpoilers = %v, want false", got)
	}
	var list []map[string]any
	w := e.adminDo("GET", "/profiles", nil)
	wantStatus(t, w, 200)
	list = decodeBody[[]map[string]any](t, w)
	if list[0]["hideSpoilers"] != false {
		t.Fatalf("admin list = %v", list)
	}
	w = e.adminDo("POST", "/profiles", map[string]any{"name": "New", "householdId": 1})
	wantStatus(t, w, http.StatusCreated)
	if decodeBody[map[string]any](t, w)["hideSpoilers"] != true {
		t.Fatalf("created = %s", w.Body)
	}
	w = e.adminDo("POST", "/profiles", map[string]any{"name": "Open", "householdId": 1, "hideSpoilers": false})
	wantStatus(t, w, http.StatusCreated)
	if decodeBody[map[string]any](t, w)["hideSpoilers"] != false {
		t.Fatalf("created = %s", w.Body)
	}
}

func TestHideSpoilersHousehold(t *testing.T) {
	f := newHouseholdFixture(t)
	w := f.do("GET", "", nil)
	wantStatus(t, w, 200)
	hh := decodeBody[struct {
		Profiles []map[string]any `json:"profiles"`
	}](t, w)
	if hh.Profiles[0]["hideSpoilers"] != true {
		t.Fatalf("household = %s", w.Body)
	}
	wantStatus(t, f.do("PUT", "/profiles/"+itoa(f.pa), map[string]any{"hideSpoilers": false}), http.StatusNoContent)
	w = f.do("GET", "", nil)
	hh = decodeBody[struct {
		Profiles []map[string]any `json:"profiles"`
	}](t, w)
	if hh.Profiles[0]["hideSpoilers"] != false {
		t.Fatalf("household = %s", w.Body)
	}
	w = f.do("POST", "/profiles", map[string]any{"name": "Fresh"})
	wantStatus(t, w, http.StatusCreated)
	if decodeBody[map[string]any](t, w)["hideSpoilers"] != true {
		t.Fatalf("created = %s", w.Body)
	}
	// The web session's profile (/web/me) carries it too.
	c, _ := f.e.webProfileSession("pia", f.pa, false)
	w = f.e.webDo("GET", "/me", nil, withCookie(c))
	wantStatus(t, w, 200)
	me := decodeBody[struct {
		Profile map[string]any `json:"profile"`
	}](t, w)
	if me.Profile["hideSpoilers"] != false {
		t.Fatalf("me = %s", w.Body)
	}
}
