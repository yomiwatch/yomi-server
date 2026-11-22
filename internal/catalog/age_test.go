package catalog

import (
	"errors"
	"slices"
	"testing"
)

// ageFixture: movies rated 0, 12, 16 and unrated; a series rated 12 with
// two episodes; an unrated series; a limited profile (max 12) with a
// favourite and progress on the 16 movie and on the unrated series, made
// before the limit was set; an unlimited profile.
type ageFixture struct {
	c                    *Catalog
	s                    *seed
	limited, unlimited   int64
	m0, m12, m16, mNull  int64
	ser12, serNull       int64
	ser12Eps, serNullEps []int64
	ser12Season          int64
}

func (s *seed) rate(item int64, rating any) {
	s.t.Helper()
	if _, err := s.d.Exec(`UPDATE items SET rating = ? WHERE id = ?`, rating, item); err != nil {
		s.t.Fatal(err)
	}
}

func newAgeFixture(t *testing.T) *ageFixture {
	t.Helper()
	c, s := newSeed(t)
	f := &ageFixture{c: c, s: s}
	f.m0 = s.movie("Zero")
	f.m12 = s.movie("Twelve")
	f.m16 = s.movie("Sixteen")
	f.mNull = s.movie("Unrated")
	f.ser12, f.ser12Eps = s.series("Series Twelve", 2)
	f.serNull, f.serNullEps = s.series("Series Unrated", 2)
	s.rate(f.m0, 0)
	s.rate(f.m12, 12)
	s.rate(f.m16, 16)
	s.rate(f.ser12, 12)
	if err := s.d.QueryRow(`SELECT id FROM items WHERE parent_id = ? AND kind = 'season'`, f.ser12).Scan(&f.ser12Season); err != nil {
		t.Fatal(err)
	}
	f.limited = s.profile("Kid")
	f.unlimited = s.profile("Parent")
	ctx := t.Context()
	for _, pid := range []int64{f.limited, f.unlimited} {
		for _, it := range []int64{f.m16, f.mNull, f.ser12, f.serNull} {
			if err := c.AddFavorite(ctx, pid, it); err != nil {
				t.Fatal(err)
			}
		}
		s.progress(c, pid, f.m16, 100, 6000)
		s.progress(c, pid, f.mNull, 100, 6000)
		s.progress(c, pid, f.serNullEps[0], 100, 6000)
		s.progress(c, pid, f.ser12Eps[0], 6000, 6000) // watched: up next is episode 2
	}
	if _, err := s.d.Exec(`UPDATE profiles SET max_age = 12 WHERE id = ?`, f.limited); err != nil {
		t.Fatal(err)
	}
	return f
}

func wantIDs(t *testing.T, what string, got []Item, want ...int64) {
	t.Helper()
	g := ids(got)
	slices.Sort(g)
	want = slices.Clone(want)
	slices.Sort(want)
	if !slices.Equal(g, want) {
		t.Fatalf("%s = %v, want %v", what, g, want)
	}
}

func TestAgeHome(t *testing.T) {
	f := newAgeFixture(t)
	h, err := f.c.Home(t.Context(), f.limited)
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, "continue watching", h.ContinueWatching, f.ser12Eps[1])
	wantIDs(t, "recently added", h.RecentlyAdded, f.m0, f.m12, f.ser12)
}

func TestAgeList(t *testing.T) {
	f := newAgeFixture(t)
	ctx := t.Context()
	movies, err := f.c.List(ctx, f.limited, ListQuery{Kind: "movie"})
	if err != nil {
		t.Fatal(err)
	}
	if movies.Total != 2 {
		t.Fatalf("movie total = %d", movies.Total)
	}
	wantIDs(t, "movies", movies.Items, f.m0, f.m12)
	series, err := f.c.List(ctx, f.limited, ListQuery{Kind: "series"})
	if err != nil {
		t.Fatal(err)
	}
	if series.Total != 1 {
		t.Fatalf("series total = %d", series.Total)
	}
	wantIDs(t, "series", series.Items, f.ser12)
	if it := series.Items[0]; it.EpisodeCount != 2 || it.SeasonCount != 1 || it.WatchedCount != 1 {
		t.Fatalf("series counts = %+v", it)
	}
	unwatched, err := f.c.List(ctx, f.limited, ListQuery{Kind: "series", Filter: "unwatched"})
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, "unwatched series", unwatched.Items, f.ser12)
}

func TestAgeSearch(t *testing.T) {
	f := newAgeFixture(t)
	ctx := t.Context()
	// Matches only via sort_title: allowed, and a hidden one that must stay hidden.
	if _, err := f.s.d.Exec(`UPDATE items SET sort_title = 'sort-x twelve' WHERE id = ?`, f.m12); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.d.Exec(`UPDATE items SET sort_title = 'sort-x sixteen' WHERE id = ?`, f.m16); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string][]int64{
		"sixteen": nil,
		"unrated": nil,
		"twelve":  {f.m12, f.ser12},
		"zero":    {f.m0},
		"sort-x":  {f.m12},
	} {
		r, err := f.c.Search(ctx, f.limited, q)
		if err != nil {
			t.Fatal(err)
		}
		wantIDs(t, "search "+q, r, want...)
	}
}

func TestAgeFavorites(t *testing.T) {
	f := newAgeFixture(t)
	ctx := t.Context()
	fav, err := f.c.Favorites(ctx, f.limited)
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, "favourites", fav, f.ser12)
	// Writes on a hidden item act as if it did not exist.
	if err := f.c.AddFavorite(ctx, f.limited, f.m16); !errors.Is(err, ErrNotFound) {
		t.Fatalf("favourite on hidden item: %v", err)
	}
	if err := f.c.SaveProgress(ctx, f.limited, f.m16, 10, 6000); !errors.Is(err, ErrNotFound) {
		t.Fatalf("progress on hidden item: %v", err)
	}
	if err := f.c.SaveProgress(ctx, f.limited, f.serNullEps[1], 10, 6000); !errors.Is(err, ErrNotFound) {
		t.Fatalf("progress on hidden episode: %v", err)
	}
	if err := f.c.AddFavorite(ctx, f.limited, f.m12); err != nil {
		t.Fatal(err)
	}
	if err := f.c.SaveProgress(ctx, f.limited, f.ser12Eps[1], 10, 6000); err != nil {
		t.Fatal(err)
	}
	// Removing stays possible (cleaning up an old favourite).
	if err := f.c.RemoveFavorite(ctx, f.limited, f.m16); err != nil {
		t.Fatal(err)
	}
}

func TestAgeDetailHidden(t *testing.T) {
	f := newAgeFixture(t)
	ctx := t.Context()
	var serNullSeason int64
	if err := f.s.d.QueryRow(`SELECT id FROM items WHERE parent_id = ?`, f.serNull).Scan(&serNullSeason); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{f.m16, f.mNull, f.serNull, serNullSeason, f.serNullEps[0]} {
		if _, err := f.c.Detail(ctx, f.limited, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("detail %d: %v, want ErrNotFound", id, err)
		}
		ok, err := f.c.Allowed(ctx, f.limited, id)
		if err != nil || ok {
			t.Fatalf("Allowed(%d) = %v, %v", id, ok, err)
		}
	}
	d, err := f.c.Detail(ctx, f.limited, f.ser12Eps[0])
	if err != nil {
		t.Fatal(err)
	}
	if d.SeriesID != f.ser12 || d.NextEpisode == nil || d.NextEpisode.ID != f.ser12Eps[1] {
		t.Fatalf("episode detail = %+v", d)
	}
	if d, err := f.c.Detail(ctx, f.limited, f.ser12Season); err != nil || len(d.Episodes) != 2 {
		t.Fatalf("season detail = %+v, %v", d, err)
	}
	for _, id := range []int64{f.m0, f.m12, f.ser12, f.ser12Season, f.ser12Eps[1]} {
		ok, err := f.c.Allowed(ctx, f.limited, id)
		if err != nil || !ok {
			t.Fatalf("Allowed(%d) = %v, %v", id, ok, err)
		}
	}
	if ok, err := f.c.Allowed(ctx, f.limited, 9999); err != nil || ok {
		t.Fatalf("Allowed(unknown) = %v, %v", ok, err)
	}
}

func TestAgeUpNext(t *testing.T) {
	f := newAgeFixture(t)
	d, err := f.c.Detail(t.Context(), f.limited, f.ser12)
	if err != nil {
		t.Fatal(err)
	}
	if d.NextEpisode == nil || d.NextEpisode.ID != f.ser12Eps[1] {
		t.Fatalf("next episode = %+v", d.NextEpisode)
	}
	wantIDs(t, "seasons", d.Seasons, f.ser12Season)
}

func TestAgeOverride(t *testing.T) {
	f := newAgeFixture(t)
	ctx := t.Context()
	if _, err := f.s.d.Exec(`UPDATE items SET rating_override = 6 WHERE id IN (?, ?)`, f.mNull, f.serNull); err != nil {
		t.Fatal(err)
	}
	// An override also wins over a TMDB rating, in both directions.
	if _, err := f.s.d.Exec(`UPDATE items SET rating_override = 16 WHERE id = ?`, f.m12); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.d.Exec(`UPDATE items SET rating_override = 9 WHERE id = ?`, f.m16); err != nil {
		t.Fatal(err)
	}
	movies, err := f.c.List(ctx, f.limited, ListQuery{Kind: "movie"})
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, "movies", movies.Items, f.m0, f.m16, f.mNull)
	if _, err := f.c.Detail(ctx, f.limited, f.serNullEps[1]); err != nil {
		t.Fatalf("episode of overridden series: %v", err)
	}
}

func TestUnlimitedSeesAll(t *testing.T) {
	f := newAgeFixture(t)
	ctx := t.Context()
	h, err := f.c.Home(ctx, f.unlimited)
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, "continue watching", h.ContinueWatching, f.m16, f.mNull, f.serNullEps[0], f.ser12Eps[1])
	wantIDs(t, "recently added", h.RecentlyAdded, f.m0, f.m12, f.m16, f.mNull, f.ser12, f.serNull)
	fav, err := f.c.Favorites(ctx, f.unlimited)
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, "favourites", fav, f.m16, f.mNull, f.ser12, f.serNull)
	r, err := f.c.Search(ctx, f.unlimited, "unrated")
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, "search", r, f.mNull, f.serNull)
	for _, id := range []int64{f.m16, f.mNull, f.serNull, f.serNullEps[1]} {
		if _, err := f.c.Detail(ctx, f.unlimited, id); err != nil {
			t.Fatalf("detail %d: %v", id, err)
		}
		if ok, err := f.c.Allowed(ctx, f.unlimited, id); err != nil || !ok {
			t.Fatalf("Allowed(%d) = %v, %v", id, ok, err)
		}
	}
}

// Hidden series with newer progress must not crowd allowed series out of
// continue watching.
func TestAgeContinueWatchingManyHiddenSeries(t *testing.T) {
	f := newAgeFixture(t)
	ctx := t.Context()
	for i := range rowLimit + 1 {
		ser, eps := f.s.series("Hidden "+string(rune('A'+i)), 1)
		f.s.rate(ser, 16)
		if _, err := f.s.d.Exec(`UPDATE profiles SET max_age = NULL WHERE id = ?`, f.limited); err != nil {
			t.Fatal(err)
		}
		f.s.progress(f.c, f.limited, eps[0], 100, 6000)
		if _, err := f.s.d.Exec(`UPDATE profiles SET max_age = 12 WHERE id = ?`, f.limited); err != nil {
			t.Fatal(err)
		}
	}
	h, err := f.c.Home(ctx, f.limited)
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, "continue watching", h.ContinueWatching, f.ser12Eps[1])
}
