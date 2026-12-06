package catalog

import (
	"errors"
	"testing"
)

// watchedOf returns the watched flag and whether a progress row exists.
func (s *seed) watchedOf(pid, item int64) (watched, row bool) {
	s.t.Helper()
	var w int
	err := s.d.QueryRow(`SELECT watched FROM progress WHERE profile_id = ? AND item_id = ?`, pid, item).Scan(&w)
	if err != nil {
		return false, false
	}
	return w == 1, true
}

func TestSetWatchedMovie(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	other := s.profile("Bob")
	m := s.movie("Alpha")
	s.progress(c, pid, m, 600, 6000)

	if err := c.SetWatched(ctx, pid, m, true); err != nil {
		t.Fatal(err)
	}
	if w, _ := s.watchedOf(pid, m); !w {
		t.Fatal("not watched")
	}
	var dur float64
	s.d.QueryRow(`SELECT duration_s FROM progress WHERE profile_id = ? AND item_id = ?`, pid, m).Scan(&dur)
	if dur != 6000 {
		t.Fatalf("duration = %v, want kept", dur)
	}
	h, err := c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.ContinueWatching) != 0 {
		t.Fatalf("continueWatching = %v", ids(h.ContinueWatching))
	}
	if _, row := s.watchedOf(other, m); row {
		t.Fatal("another profile was touched")
	}

	if err := c.SetWatched(ctx, pid, m, false); err != nil {
		t.Fatal(err)
	}
	if _, row := s.watchedOf(pid, m); row {
		t.Fatal("progress row left")
	}
	// Idempotent, and a movie never started can be marked watched.
	if err := c.SetWatched(ctx, pid, m, false); err != nil {
		t.Fatal(err)
	}
	if err := c.SetWatched(ctx, pid, m, true); err != nil {
		t.Fatal(err)
	}
	if w, _ := s.watchedOf(pid, m); !w {
		t.Fatal("not watched")
	}
}

func TestSetWatchedEpisodeMovesUpNext(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	ser, eps := s.series("Show", 3)
	s.tick()
	if err := c.SetWatched(ctx, pid, eps[0], true); err != nil {
		t.Fatal(err)
	}
	d, err := c.Detail(ctx, pid, ser)
	if err != nil {
		t.Fatal(err)
	}
	if d.NextEpisode == nil || d.NextEpisode.ID != eps[1] {
		t.Fatalf("nextEpisode = %+v, want %d", d.NextEpisode, eps[1])
	}
	if w, _ := s.watchedOf(pid, eps[1]); w {
		t.Fatal("neighbour touched")
	}
}

func TestSetWatchedSeasonOnlyItsEpisodes(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	ser, eps := s.series("Show", 2)
	season2 := s.item("season", ser, "Season 2", 2, nil)
	ep2 := s.item("episode", season2, "Show ep", 2, 1)
	s.file(ep2, "/media/series/Show/s2.mkv", probeH264, "")
	var season1 int64
	s.d.QueryRow(`SELECT id FROM items WHERE parent_id = ? AND kind = 'season' AND season = 1`, ser).Scan(&season1)

	if err := c.SetWatched(ctx, pid, season1, true); err != nil {
		t.Fatal(err)
	}
	for _, e := range eps {
		if w, _ := s.watchedOf(pid, e); !w {
			t.Fatalf("episode %d not watched", e)
		}
	}
	if _, row := s.watchedOf(pid, ep2); row {
		t.Fatal("other season touched")
	}
	if err := c.SetWatched(ctx, pid, season1, false); err != nil {
		t.Fatal(err)
	}
	for _, e := range eps {
		if _, row := s.watchedOf(pid, e); row {
			t.Fatalf("episode %d still has progress", e)
		}
	}
}

func TestSetWatchedSeriesAllSeasonsIncludingSpecials(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	ser, eps := s.series("Show", 2)
	special := s.item("season", ser, "Specials", 0, nil)
	sp := s.item("episode", special, "Special", 0, 1)
	s.file(sp, "/media/series/Show/sp.mkv", probeH264, "")
	// An episode without a usable file is not playable and stays alone.
	noFile := s.item("episode", special, "Broken", 0, 2)
	s.progress(c, pid, eps[0], 100, 3000)

	if err := c.SetWatched(ctx, pid, ser, true); err != nil {
		t.Fatal(err)
	}
	for _, e := range append(eps, sp) {
		if w, _ := s.watchedOf(pid, e); !w {
			t.Fatalf("episode %d not watched", e)
		}
	}
	if _, row := s.watchedOf(pid, noFile); row {
		t.Fatal("unplayable episode got a row")
	}
	d, err := c.Detail(ctx, pid, ser)
	if err != nil {
		t.Fatal(err)
	}
	if d.NextEpisode != nil {
		t.Fatalf("nextEpisode = %+v, want none", d.NextEpisode)
	}
	if err := c.SetWatched(ctx, pid, ser, false); err != nil {
		t.Fatal(err)
	}
	for _, e := range append(eps, sp) {
		if _, row := s.watchedOf(pid, e); row {
			t.Fatalf("episode %d still has progress", e)
		}
	}
}

func TestSetWatchedAgeAndUnknown(t *testing.T) {
	f := newAgeFixture(t)
	ctx := t.Context()
	// The limited profile (max 12) may not touch the 16 movie.
	if err := f.c.SetWatched(ctx, f.limited, f.m12, true); err != nil {
		t.Fatal(err)
	}
	if err := f.c.SetWatched(ctx, f.limited, f.m16, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if err := f.c.SetWatched(ctx, f.limited, f.serNull, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("series: err = %v, want ErrNotFound", err)
	}
	if err := f.c.SetWatched(ctx, f.limited, 99999, true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	// The unwatch of a hidden item did not delete the limited profile's old row.
	if _, row := f.s.watchedOf(f.limited, f.serNullEps[0]); !row {
		t.Fatal("hidden progress removed")
	}
}
