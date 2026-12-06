package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// addedAt sets the added_at of items (unix seconds).
func (s *seed) addedAt(at int64, items ...int64) {
	s.t.Helper()
	for _, id := range items {
		if _, err := s.d.Exec(`UPDATE items SET added_at = ? WHERE id = ?`, at, id); err != nil {
			s.t.Fatal(err)
		}
	}
}

// episode adds episode n to the first season of series.
func (s *seed) episode(series int64, title string, n int) int64 {
	s.t.Helper()
	var season int64
	if err := s.d.QueryRow(`SELECT id FROM items WHERE parent_id = ? AND kind = 'season' ORDER BY id LIMIT 1`, series).Scan(&season); err != nil {
		s.t.Fatal(err)
	}
	ep := s.item("episode", season, title+" ep", 1, n)
	s.file(ep, fmt.Sprintf("/media/series/%s/new-%d.mkv", title, n), probeH264, "")
	return ep
}

// collection creates a collection and puts movies in it.
func (s *seed) collection(tmdbID int64, name string, movies ...int64) int64 {
	s.t.Helper()
	r, err := s.d.Exec(`INSERT INTO collections(tmdb_id, name, overview, poster, backdrop) VALUES(?, ?, ?, ?, ?)`,
		tmdbID, name, "About "+name, "cp"+name, "cb"+name)
	if err != nil {
		s.t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	for _, m := range movies {
		if _, err := s.d.Exec(`UPDATE items SET collection_id = ? WHERE id = ?`, id, m); err != nil {
			s.t.Fatal(err)
		}
	}
	return id
}

func (s *seed) year(item int64, y int) {
	s.t.Helper()
	if _, err := s.d.Exec(`UPDATE items SET year = ? WHERE id = ?`, y, item); err != nil {
		s.t.Fatal(err)
	}
}

func TestHomeNewEpisodes(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	show, eps := s.series("Show", 3)
	other, otherEps := s.series("Other", 2)
	untouched, _ := s.series("Untouched", 1)

	s.progress(c, pid, eps[0], 2000, 2000) // watched
	s.tick()
	s.progress(c, pid, otherEps[0], 100, 2000) // started
	s.tick()
	last := s.clock.Unix()

	// Before anything new: both series are in continue watching.
	h, err := c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.NewEpisodes) != 0 {
		t.Fatalf("newEpisodes before additions = %v", ids(h.NewEpisodes))
	}
	if got := ids(h.ContinueWatching); !slices.Equal(got, []int64{otherEps[0], eps[1]}) {
		t.Fatalf("continueWatching = %v", got)
	}

	// Show gets episodes 4 and 5 after the profile's last activity, Other
	// gets episode 3 later still; Untouched gets one too, but the profile
	// never watched it.
	ep4 := s.episode(show, "Show", 4)
	ep5 := s.episode(show, "Show", 5)
	s.addedAt(last+30, ep4, ep5)
	o3 := s.episode(other, "Other", 3)
	s.addedAt(last+60, o3)
	u2 := s.episode(untouched, "Untouched", 2)
	s.addedAt(last+90, u2)

	h, err = c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	// Newest addition first; the card is the first new episode.
	if got := ids(h.NewEpisodes); !slices.Equal(got, []int64{o3, ep4}) {
		t.Fatalf("newEpisodes = %v, want [%d %d]", got, o3, ep4)
	}
	e := h.NewEpisodes[1]
	if e.Kind != "episode" || e.SeriesID != show || e.SeriesTitle != "Show" || *e.Episode != 4 {
		t.Fatalf("new episode card = %+v", e)
	}
	// No duplicates: those series leave continue watching.
	if len(h.ContinueWatching) != 0 {
		t.Fatalf("continueWatching = %v, want none", ids(h.ContinueWatching))
	}

	// Watching the new episode makes it activity after the additions: the
	// series is back in continue watching with the next one.
	*s.clock = time.Unix(last+120, 0)
	s.progress(c, pid, ep4, 2000, 2000)
	h, _ = c.Home(ctx, pid)
	if got := ids(h.NewEpisodes); !slices.Equal(got, []int64{o3}) {
		t.Fatalf("newEpisodes after watching = %v", got)
	}
	if got := ids(h.ContinueWatching); !slices.Equal(got, []int64{ep5}) {
		t.Fatalf("continueWatching after watching = %v, want [%d]", got, ep5)
	}

	// A watched new episode does not count.
	if err := c.SetWatched(ctx, pid, o3, true); err != nil {
		t.Fatal(err)
	}
	// (SetWatched is activity too, so Other is no longer new either way.)
	h, _ = c.Home(ctx, pid)
	if len(h.NewEpisodes) != 0 {
		t.Fatalf("newEpisodes = %v, want none", ids(h.NewEpisodes))
	}
}

func TestHomeNewEpisodesRespectAgeLimit(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Kid")
	show, eps := s.series("Show", 1)
	s.rate(show, 16)
	s.progress(c, pid, eps[0], 2000, 2000)
	ep2 := s.episode(show, "Show", 2)
	s.addedAt(s.clock.Unix()+30, ep2)
	if _, err := s.d.Exec(`UPDATE profiles SET max_age = 12 WHERE id = ?`, pid); err != nil {
		t.Fatal(err)
	}
	h, err := c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.NewEpisodes) != 0 {
		t.Fatalf("newEpisodes = %v, want none for a hidden series", ids(h.NewEpisodes))
	}
}

func TestHomeFavoritesRow(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	a := s.movie("Alpha")
	b := s.movie("Beta")
	show, _ := s.series("Show", 1)
	broken := s.item("movie", 0, "Broken", nil, nil) // no file: not visible
	for _, it := range []int64{a, show, b} {
		if err := c.AddFavorite(ctx, pid, it); err != nil {
			t.Fatal(err)
		}
		s.tick()
	}
	if _, err := s.d.Exec(`INSERT INTO favorites(profile_id, item_id, added_at) VALUES(?, ?, ?)`, pid, broken, s.clock.Unix()+60); err != nil {
		t.Fatal(err)
	}
	h, err := c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(h.Favorites); !slices.Equal(got, []int64{b, show, a}) {
		t.Fatalf("favorites = %v, want [%d %d %d]", got, b, show, a)
	}
	for i := range 25 {
		m := s.movie(fmt.Sprintf("Fav %d", i))
		if err := c.AddFavorite(ctx, pid, m); err != nil {
			t.Fatal(err)
		}
	}
	h, _ = c.Home(ctx, pid)
	if len(h.Favorites) != rowLimit {
		t.Fatalf("favorites row has %d items, want %d", len(h.Favorites), rowLimit)
	}
}

func TestHomeDiscover(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	other := s.profile("Bob")
	var all []int64
	for i := range 30 {
		all = append(all, s.movie(fmt.Sprintf("Movie %02d", i)))
	}
	started := all[3]
	watched := all[4]
	show, eps := s.series("Show", 2)
	fresh, _ := s.series("Fresh", 1)
	all = append(all, show, fresh)
	s.item("movie", 0, "No file", nil, nil) // not visible
	s.progress(c, pid, started, 100, 6000)
	if err := c.SetWatched(ctx, pid, watched, true); err != nil {
		t.Fatal(err)
	}
	s.progress(c, pid, eps[1], 100, 2000)

	discover := func(pid int64) []int64 {
		t.Helper()
		h, err := c.Home(ctx, pid)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range h.Discover {
			if it.Kind != "movie" && it.Kind != "series" {
				t.Fatalf("discover holds a %s", it.Kind)
			}
		}
		return ids(h.Discover)
	}
	first := discover(pid)
	if len(first) != rowLimit {
		t.Fatalf("discover has %d items, want %d", len(first), rowLimit)
	}
	for _, id := range first {
		if id == started || id == watched || id == show {
			t.Fatalf("discover holds %d, which the profile started", id)
		}
		if !slices.Contains(all, id) {
			t.Fatalf("discover holds %d, which is not visible", id)
		}
	}
	// Stable during the day.
	s.tick()
	if again := discover(pid); !slices.Equal(again, first) {
		t.Fatalf("discover changed within the day: %v, then %v", first, again)
	}
	// Another selection for another profile and on another day.
	if theirs := discover(other); slices.Equal(theirs, first) {
		t.Fatal("discover is the same for another profile")
	}
	*s.clock = s.clock.Add(24 * time.Hour)
	if next := discover(pid); slices.Equal(next, first) {
		t.Fatal("discover is the same the next day")
	}
}

func TestHomeCollections(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	kid := s.profile("Kid")
	if _, err := s.d.Exec(`UPDATE profiles SET max_age = 12 WHERE id = ?`, kid); err != nil {
		t.Fatal(err)
	}
	a1, a2, a3 := s.movie("Alien"), s.movie("Aliens"), s.movie("Alien 3")
	for _, m := range []int64{a1, a2, a3} {
		s.rate(m, 16)
	}
	t1, t2 := s.movie("Toy Story"), s.movie("Toy Story 2")
	s.rate(t1, 0)
	s.rate(t2, 0)
	lone := s.movie("Lone")
	broken := s.item("movie", 0, "Lone 2", nil, nil) // no file
	aliens := s.collection(8091, "Alien Collection", a1, a2, a3)
	toys := s.collection(10194, "Toy Story Collection", t1, t2)
	s.collection(1, "Lone Collection", lone, broken)

	h, err := c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Collections) != 2 {
		t.Fatalf("collections = %+v, want Alien and Toy Story", h.Collections)
	}
	// The collection with the most recently added movie first.
	toy, alien := h.Collections[0], h.Collections[1]
	if toy.ID != toys || toy.Name != "Toy Story Collection" || toy.Count != 2 {
		t.Fatalf("first card = %+v", toy)
	}
	if alien.ID != aliens || alien.Count != 3 || alien.Images.Poster != "/api/v1/images/cpAlien Collection" ||
		alien.Images.Backdrop != "/api/v1/images/cbAlien Collection" {
		t.Fatalf("second card = %+v", alien)
	}
	// The kid sees only Toy Story.
	h, _ = c.Home(ctx, kid)
	if len(h.Collections) != 1 || h.Collections[0].ID != toys {
		t.Fatalf("kid's collections = %+v", h.Collections)
	}
}

func TestCollectionPage(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	kid := s.profile("Kid")
	if _, err := s.d.Exec(`UPDATE profiles SET max_age = 12 WHERE id = ?`, kid); err != nil {
		t.Fatal(err)
	}
	b := s.movie("B Side")
	a := s.movie("A Side")
	old := s.movie("Origins")
	noYear := s.movie("Unknown")
	s.year(a, 2001)
	s.year(b, 2001)
	s.year(old, 1990)
	for _, m := range []int64{a, b, old, noYear} {
		s.rate(m, 16)
	}
	s.rate(old, 6)
	coll := s.collection(42, "Sides", a, b, old, noYear)

	got, err := c.Collection(ctx, pid, coll)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != coll || got.Name != "Sides" || got.Overview != "About Sides" || got.Images.Poster != "/api/v1/images/cpSides" {
		t.Fatalf("collection = %+v", got)
	}
	// By year (unknown last), then title.
	if w := []int64{old, a, b, noYear}; !slices.Equal(ids(got.Items), w) {
		t.Fatalf("items = %v, want %v", ids(got.Items), w)
	}
	// The page works with one visible movie.
	got, err = c.Collection(ctx, kid, coll)
	if err != nil || !slices.Equal(ids(got.Items), []int64{old}) {
		t.Fatalf("kid: items = %v, err = %v", ids(got.Items), err)
	}
	s.rate(old, 16)
	if _, err := c.Collection(ctx, kid, coll); !errors.Is(err, ErrNotFound) {
		t.Fatalf("nothing visible: err = %v, want ErrNotFound", err)
	}
	if _, err := c.Collection(ctx, pid, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown collection: err = %v, want ErrNotFound", err)
	}
}

// The new rows are empty arrays, not null, in JSON.
func TestHomeEmptyRowsAreArrays(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Anna")
	h, err := c.Home(t.Context(), pid)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(h)
	for _, k := range []string{"continueWatching", "newEpisodes", "collections", "favorites", "discover", "recentlyAdded"} {
		if !strings.Contains(string(b), `"`+k+`":[]`) {
			t.Fatalf("%s is not an empty array: %s", k, b)
		}
	}
}
