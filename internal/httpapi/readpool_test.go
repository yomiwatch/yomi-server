package httpapi

import (
	"net/http"
	"testing"
	"time"
)

// TestReadsDoNotWaitForWriter: while a write transaction holds the single
// writer connection (a scan or enrichment writing), the admin pages and
// the TV catalogue still answer, through the read-only connections.
func TestReadsDoNotWaitForWriter(t *testing.T) {
	e := newEnv(t)
	e.movie("Alpha", probeH264, "")
	_, sessionTok, _ := e.tvSession()
	e.status() // fills the counts cache path once

	tx, err := e.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE items SET title = 'Beta' WHERE title = 'Alpha'`); err != nil {
		t.Fatal(err)
	}

	type req struct {
		tv   bool
		path string
	}
	for _, r := range []req{
		{false, "/status"}, {false, "/libraries"}, {false, "/devices"}, {false, "/households"},
		{false, "/profiles"}, {false, "/events"}, {false, "/settings"}, {false, "/items?kind=movie&filter=unrated"},
		{false, "/items?kind=movie&filter=unrecognized"}, {false, "/users"}, {false, "/invitations"},
		{true, "/api/v1/home"}, {true, "/api/v1/items?kind=movie"},
	} {
		done := make(chan int, 1)
		go func() {
			if r.tv {
				done <- e.do(e.h, "GET", r.path, nil, withBearer(sessionTok)).Code
			} else {
				done <- e.adminDo("GET", r.path, nil).Code
			}
		}()
		select {
		case code := <-done:
			if code != http.StatusOK {
				t.Errorf("GET %s during a write transaction: status %d", r.path, code)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("GET %s waits for the open write transaction", r.path)
		}
	}
}
