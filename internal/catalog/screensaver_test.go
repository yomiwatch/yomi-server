package catalog

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

func (s *seed) backdrop(items ...int64) {
	s.t.Helper()
	for _, id := range items {
		if _, err := s.d.Exec(`UPDATE items SET backdrop = 'b' || id WHERE id = ?`, id); err != nil {
			s.t.Fatal(err)
		}
	}
}

// movies seeds n movies with a backdrop, added at the given time.
func (s *seed) movies(prefix string, n int, addedAt int64) []int64 {
	var out []int64
	for i := range n {
		out = append(out, s.movie(fmt.Sprintf("%s %02d", prefix, i)))
	}
	s.backdrop(out...)
	s.addedAt(addedAt, out...)
	return out
}

func TestScreensaverOnlyVisibleWithBackdrop(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Anna")
	ok := s.movie("Ok")
	s.movie("Plain") // no backdrop
	noFile := s.item("movie", 0, "No file", nil, nil)
	show, eps := s.series("Show", 1)
	s.backdrop(ok, noFile, show, eps[0])
	items, err := c.Screensaver(t.Context(), pid)
	if err != nil {
		t.Fatal(err)
	}
	got := ids(items)
	slices.Sort(got)
	if want := []int64{ok, show}; !slices.Equal(got, want) {
		t.Fatalf("screensaver = %v, want %v", got, want)
	}
}

func TestScreensaverMix(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Anna")
	recent := s.clock.Unix() - 3*86400
	newOnes := s.movies("New", 10, recent)
	old := s.movies("Old", 20, 1000)
	known := s.movies("Known", 10, 1000)
	for _, id := range known {
		s.progress(c, pid, id, 100, 6000)
	}
	items, err := c.Screensaver(t.Context(), pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 20 {
		t.Fatalf("got %d items, want 20", len(items))
	}
	var n, o, k int
	seen := map[int64]bool{}
	for _, it := range items {
		if seen[it.ID] {
			t.Fatalf("duplicate %d", it.ID)
		}
		seen[it.ID] = true
		switch {
		case slices.Contains(newOnes, it.ID):
			n++
		case slices.Contains(old, it.ID):
			o++
		case slices.Contains(known, it.ID):
			k++
		}
	}
	if n != 6 || o != 12 || k != 2 {
		t.Fatalf("new=%d old=%d started=%d, want 6, 12, 2", n, o, k)
	}
}

func TestScreensaverFillsShortPools(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Anna")
	fresh := s.movies("Fresh", 3, 1000)
	known := s.movies("Known", 30, 1000)
	for _, id := range known {
		s.progress(c, pid, id, 100, 6000)
	}
	items, err := c.Screensaver(t.Context(), pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 20 {
		t.Fatalf("got %d items, want 20", len(items))
	}
	for _, id := range fresh {
		if !slices.Contains(ids(items), id) {
			t.Fatalf("not started %d missing from %v", id, ids(items))
		}
	}
}

func TestScreensaverSeriesNewByNewestEpisode(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Anna")
	show, _ := s.series("Show", 1)
	s.backdrop(show)
	s.addedAt(1000, show)
	ep2 := s.episode(show, "Show", 2)
	s.addedAt(s.clock.Unix()-2*86400, ep2)
	s.movies("Old", 30, 1000)
	// The series counts as new by its newest episode (2 days old), not by its own old date.
	newer, fresh, known, err := c.screensaverPools(t.Context(), pid)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(newer, []int64{show}) || slices.Contains(fresh, show) || len(known) != 0 || len(fresh) != 30 {
		t.Fatalf("pools: new %v, fresh %d titles (series in it: %v), started %v; want the series as the only new one",
			newer, len(fresh), slices.Contains(fresh, show), known)
	}
}

func TestScreensaverRespectsAgeLimit(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Kid")
	show, _ := s.series("Show", 1)
	s.rate(show, 16)
	s.backdrop(show)
	if _, err := s.d.Exec(`UPDATE profiles SET max_age = 12 WHERE id = ?`, pid); err != nil {
		t.Fatal(err)
	}
	items, err := c.Screensaver(t.Context(), pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("screensaver = %v, want none for a hidden series", ids(items))
	}
}

func TestScreensaverOrderChanges(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Anna")
	s.movies("Old", 40, 1000)
	r := rand.New(rand.NewPCG(1, 2))
	c.shuffle = r.Shuffle
	a, err := c.Screensaver(t.Context(), pid)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Screensaver(t.Context(), pid)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Equal(ids(a), ids(b)) {
		t.Fatalf("two calls gave the same order: %v", ids(a))
	}
}

func TestScreensaverEmpty(t *testing.T) {
	c, s := newSeed(t)
	items, err := c.Screensaver(t.Context(), s.profile("Anna"))
	if err != nil {
		t.Fatal(err)
	}
	if items == nil || len(items) != 0 {
		t.Fatalf("items = %#v, want empty non-nil", items)
	}
}
