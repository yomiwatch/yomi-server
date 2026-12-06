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
