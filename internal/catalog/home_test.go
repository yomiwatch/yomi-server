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
	show, eps := s.series("Show", 2)
	other, otherEps := s.series("Other", 1)
	untouched, _ := s.series("Untouched", 1)

	// Caught up on both series.
	s.progress(c, pid, eps[0], 2000, 2000)
	s.progress(c, pid, eps[1], 2000, 2000)
	s.progress(c, pid, otherEps[0], 2000, 2000)
	last := s.clock.Unix()
	h, err := c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.NewEpisodes) != 0 || len(h.ContinueWatching) != 0 {
		t.Fatalf("caught up: newEpisodes = %v, continueWatching = %v", ids(h.NewEpisodes), ids(h.ContinueWatching))
	}

	// Show gets episodes 3 and 4, Other gets episode 2 later still;
	// Untouched gets one too, but the profile never watched it.
	ep3 := s.episode(show, "Show", 3)
	ep4 := s.episode(show, "Show", 4)
	s.addedAt(last+30, ep3, ep4)
	o2 := s.episode(other, "Other", 2)
	s.addedAt(last+60, o2)
	u2 := s.episode(untouched, "Untouched", 2)
	s.addedAt(last+90, u2)

	h, err = c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	// Newest addition first; the card is the next episode.
	if got := ids(h.NewEpisodes); !slices.Equal(got, []int64{o2, ep3}) {
		t.Fatalf("newEpisodes = %v, want [%d %d]", got, o2, ep3)
	}
	e := h.NewEpisodes[1]
	if e.Kind != "episode" || e.SeriesID != show || e.SeriesTitle != "Show" || *e.Episode != 3 {
		t.Fatalf("new episode card = %+v", e)
	}
	// No duplicates: those series are not in continue watching.
	if len(h.ContinueWatching) != 0 {
		t.Fatalf("continueWatching = %v, want none", ids(h.ContinueWatching))
	}

	// Starting the new episode makes it continue watching again.
	*s.clock = time.Unix(last+120, 0)
	s.progress(c, pid, ep3, 100, 2000)
	h, _ = c.Home(ctx, pid)
	if got := ids(h.NewEpisodes); !slices.Equal(got, []int64{o2}) {
		t.Fatalf("newEpisodes after starting = %v", got)
	}
	if got := ids(h.ContinueWatching); !slices.Equal(got, []int64{ep3}) {
		t.Fatalf("continueWatching after starting = %v, want [%d]", got, ep3)
	}
}

// An episode in progress is never hidden by a newer addition.
func TestHomeNewEpisodesKeepInProgress(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	show, eps := s.series("Show", 2)
	s.progress(c, pid, eps[0], 100, 2000) // in progress
	ep3 := s.episode(show, "Show", 3)
	s.addedAt(s.clock.Unix()+30, ep3)
	h, err := c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.NewEpisodes) != 0 {
		t.Fatalf("newEpisodes = %v, want none", ids(h.NewEpisodes))
	}
	if got := ids(h.ContinueWatching); !slices.Equal(got, []int64{eps[0]}) {
		t.Fatalf("continueWatching = %v, want [%d]", got, eps[0])
	}
}

// A viewer who is behind is not jumped ahead to the new episode.
func TestHomeNewEpisodesViewerBehind(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	show, eps := s.series("Show", 3)
	s.progress(c, pid, eps[0], 2000, 2000) // watched E1 of 3
	ep4 := s.episode(show, "Show", 4)
	s.addedAt(s.clock.Unix()+30, ep4)
	h, err := c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.NewEpisodes) != 0 {
		t.Fatalf("newEpisodes = %v, want none", ids(h.NewEpisodes))
	}
	if got := ids(h.ContinueWatching); !slices.Equal(got, []int64{eps[1]}) {
		t.Fatalf("continueWatching = %v, want [%d]", got, eps[1])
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

// New episodes looks at a bounded number of series: it stops once the row
// is full, and examines at most newEpisodeCandidates series.
func TestHomeNewEpisodesBounded(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	loads := 0
	c.onNewEpisodeCandidate = func() { loads++ }
	var shows []int64
	for i := range rowLimit + 5 { // caught up, then a new episode each
		show, eps := s.series(fmt.Sprintf("Caught %d", i), 1)
		s.progress(c, pid, eps[0], 2000, 2000)
		shows = append(shows, show)
	}
	at := s.clock.Unix() + 30
	for i, show := range shows {
		s.addedAt(at+int64(i), s.episode(show, fmt.Sprintf("Caught %d", i), 2))
	}
	h, err := c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.NewEpisodes) != rowLimit || loads != rowLimit {
		t.Fatalf("newEpisodes %d, series loaded %d; want %d and %d", len(h.NewEpisodes), loads, rowLimit, rowLimit)
	}
	if h.NewEpisodes[0].SeriesID != shows[len(shows)-1] {
		t.Fatalf("newest addition not first: %+v", h.NewEpisodes[0])
	}

	// Viewers behind in many series: candidates that never qualify.
	c2, s2 := newSeed(t)
	pid2 := s2.profile("Bob")
	loads = 0
	c2.onNewEpisodeCandidate = func() { loads++ }
	for i := range newEpisodeCandidates + 5 {
		show, eps := s2.series(fmt.Sprintf("Behind %d", i), 2)
		s2.progress(c2, pid2, eps[0], 2000, 2000)
		s2.addedAt(s2.clock.Unix()+30, s2.episode(show, fmt.Sprintf("Behind %d", i), 3))
	}
	h, err = c2.Home(ctx, pid2)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.NewEpisodes) != 0 || loads != newEpisodeCandidates {
		t.Fatalf("newEpisodes %d, series loaded %d; want 0 and %d", len(h.NewEpisodes), loads, newEpisodeCandidates)
	}
}
