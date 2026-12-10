package httpapi

import (
	"net/http"
	"testing"
)

// GET /home carries the new rows; GET /collections/{id} is a collection's
// page (404 item_not_found when the profile sees none of its movies).
func TestHomeRowsAndCollection(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	a, _ := e.movie("Alien", probeH264, "")
	b, _ := e.movie("Aliens", probeH264, "")
	if _, err := e.db.Exec(`UPDATE items SET year = 1986 WHERE id = ?`, b); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE items SET year = 1979 WHERE id = ?`, a); err != nil {
		t.Fatal(err)
	}
	r, err := e.db.Exec(`INSERT INTO collections(tmdb_id, name, overview, poster) VALUES(8091, 'Alien Collection', 'Xenomorphs.', 'cposter')`)
	if err != nil {
		t.Fatal(err)
	}
	coll, _ := r.LastInsertId()
	if _, err := e.db.Exec(`UPDATE items SET collection_id = ? WHERE id IN (?, ?)`, coll, a, b); err != nil {
		t.Fatal(err)
	}

	w := e.do(e.h, "GET", "/api/v1/home", nil, withBearer(sesTok))
	wantStatus(t, w, 200)
	h := decodeBody[struct {
		ContinueWatching []map[string]any `json:"continueWatching"`
		NewEpisodes      []map[string]any `json:"newEpisodes"`
		Collections      []struct {
			ID     int64             `json:"id"`
			Name   string            `json:"name"`
			Images map[string]string `json:"images"`
			Count  int               `json:"count"`
		} `json:"collections"`
		Favorites     []map[string]any `json:"favorites"`
		Discover      []map[string]any `json:"discover"`
		RecentlyAdded []map[string]any `json:"recentlyAdded"`
	}](t, w)
	if h.NewEpisodes == nil || h.Favorites == nil || h.ContinueWatching == nil {
		t.Fatalf("rows missing: %s", w.Body)
	}
	if len(h.Collections) != 1 || h.Collections[0].ID != coll || h.Collections[0].Count != 2 ||
		h.Collections[0].Name != "Alien Collection" || h.Collections[0].Images["poster"] != "/api/v1/images/cposter" ||
		h.Collections[0].Images["backdrop"] != "" {
		t.Fatalf("collections = %s", w.Body)
	}
	if len(h.Discover) != 2 {
		t.Fatalf("discover = %s", w.Body)
	}

	w = e.do(e.h, "GET", "/api/v1/collections/"+itoa(coll), nil, withBearer(sesTok))
	wantStatus(t, w, 200)
	c := decodeBody[struct {
		ID       int64             `json:"id"`
		Name     string            `json:"name"`
		Overview string            `json:"overview"`
		Images   map[string]string `json:"images"`
		Items    []struct {
			ID int64 `json:"id"`
		} `json:"items"`
	}](t, w)
	if c.ID != coll || c.Name != "Alien Collection" || c.Overview != "Xenomorphs." || c.Images["poster"] != "/api/v1/images/cposter" ||
		len(c.Items) != 2 || c.Items[0].ID != a || c.Items[1].ID != b {
		t.Fatalf("collection = %s", w.Body)
	}

	w = e.do(e.h, "GET", "/api/v1/collections/999", nil, withBearer(sesTok))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "item_not_found")
	w = e.do(e.h, "GET", "/api/v1/collections/x", nil, withBearer(sesTok))
	wantStatus(t, w, http.StatusNotFound)
	wantError(t, w, "not_found")
	w = e.do(e.h, "GET", "/api/v1/collections/"+itoa(coll), nil)
	wantStatus(t, w, http.StatusUnauthorized)
}

// GET /screensaver lists titles with a backdrop; it needs a session.
func TestScreensaver(t *testing.T) {
	e := newEnv(t)
	_, sesTok, _ := e.tvSession()
	a, _ := e.movie("Alien", probeH264, "")
	e.movie("Aliens", probeH264, "") // no backdrop
	if _, err := e.db.Exec(`UPDATE items SET backdrop = 'bk' WHERE id = ?`, a); err != nil {
		t.Fatal(err)
	}
	w := e.do(e.h, "GET", "/api/v1/screensaver", nil, withBearer(sesTok))
	wantStatus(t, w, 200)
	got := decodeBody[struct {
		Items []struct {
			ID int64 `json:"id"`
		} `json:"items"`
	}](t, w)
	if len(got.Items) != 1 || got.Items[0].ID != a {
		t.Fatalf("items = %+v, want only %d", got.Items, a)
	}
	wantStatus(t, e.do(e.h, "GET", "/api/v1/screensaver", nil), http.StatusUnauthorized)
}
