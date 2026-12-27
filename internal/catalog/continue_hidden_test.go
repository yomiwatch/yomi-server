package catalog

import (
	"errors"
	"slices"
	"testing"
)

func (s *seed) continueRow(c *Catalog, pid int64) []int64 {
	s.t.Helper()
	h, err := c.Home(s.t.Context(), pid)
	if err != nil {
		s.t.Fatal(err)
	}
	return ids(h.ContinueWatching)
}

func (s *seed) hide(c *Catalog, pid, item int64) {
	s.t.Helper()
	if err := c.HideFromContinue(s.t.Context(), pid, item); err != nil {
		s.t.Fatal(err)
	}
}

func wantRow(t *testing.T, got []int64, want ...int64) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("continue row = %v, want %v", got, want)
	}
}

func TestHideFromContinueMovie(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Anna")
	f := s.movie("Alpha")
	s.progress(c, pid, f, 600, 6000)
	s.tick()
	s.hide(c, pid, f)
	wantRow(t, s.continueRow(c, pid))
	d, err := c.Detail(t.Context(), pid, f)
	if err != nil {
		t.Fatal(err)
	}
	if d.Progress == nil || d.Progress.PositionS != 600 {
		t.Fatalf("progress = %+v, want position kept", d.Progress)
	}
	s.tick()
	s.progress(c, pid, f, 700, 6000)
	wantRow(t, s.continueRow(c, pid), f)
}

func TestHideFromContinueSeriesByEpisode(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Anna")
	_, eps := s.series("Show", 3)
	s.progress(c, pid, eps[0], 300, 3000)
	s.tick()
	s.hide(c, pid, eps[0])
	wantRow(t, s.continueRow(c, pid))
	s.tick()
	s.progress(c, pid, eps[1], 10, 3000)
	wantRow(t, s.continueRow(c, pid), eps[1])
}

func TestHideFromContinueSeriesId(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Anna")
	ser, eps := s.series("Show", 3)
	s.progress(c, pid, eps[0], 300, 3000)
	s.tick()
	s.hide(c, pid, ser)
	wantRow(t, s.continueRow(c, pid))
	s.tick()
	s.progress(c, pid, eps[1], 10, 3000)
	wantRow(t, s.continueRow(c, pid), eps[1])
}

func TestHideFromContinueSameSecond(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Anna")
	f := s.movie("Alpha")
	s.progress(c, pid, f, 600, 6000)
	s.hide(c, pid, f)
	if err := c.SaveProgress(t.Context(), pid, f, 650, 6000); err != nil {
		t.Fatal(err)
	}
	wantRow(t, s.continueRow(c, pid))
}

func TestHideFromContinueMarkWatchedBringsBack(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Anna")
	_, eps := s.series("Show", 3)
	s.progress(c, pid, eps[0], 300, 3000)
	s.tick()
	s.hide(c, pid, eps[0])
	s.tick()
	if err := c.SetWatched(t.Context(), pid, eps[0], true); err != nil {
		t.Fatal(err)
	}
	wantRow(t, s.continueRow(c, pid), eps[1])
}

func TestHideFromContinueKeepsNewEpisodes(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Anna")
	ser, eps := s.series("Show", 2)
	s.addedAt(1000, ser, eps[0], eps[1])
	for _, e := range eps {
		if err := c.SetWatched(t.Context(), pid, e, true); err != nil {
			t.Fatal(err)
		}
	}
	s.tick()
	s.hide(c, pid, ser)
	n := s.episode(ser, "Show", 3)
	s.addedAt(s.clock.Unix()+1, n)
	h, err := c.Home(t.Context(), pid)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(ids(h.NewEpisodes), n) {
		t.Fatalf("newEpisodes = %v, want %d", ids(h.NewEpisodes), n)
	}
}

func TestHideFromContinuePerProfile(t *testing.T) {
	c, s := newSeed(t)
	anna := s.profile("Anna")
	bob := s.profile("Bob")
	f := s.movie("Alpha")
	s.progress(c, anna, f, 600, 6000)
	s.progress(c, bob, f, 100, 6000)
	s.tick()
	s.hide(c, anna, f)
	wantRow(t, s.continueRow(c, anna))
	wantRow(t, s.continueRow(c, bob), f)
}

func TestHideFromContinueFillsTheRow(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Anna")
	var movies []int64
	for i := range rowLimit + 3 {
		m := s.movie("Movie " + string(rune('A'+i)))
		s.progress(c, pid, m, 100, 6000)
		movies = append(movies, m)
	}
	s.tick()
	hidden := movies[len(movies)-3:]
	for _, m := range hidden {
		s.hide(c, pid, m)
	}
	got := s.continueRow(c, pid)
	if len(got) != rowLimit {
		t.Fatalf("row has %d items, want %d", len(got), rowLimit)
	}
	for _, m := range hidden {
		if slices.Contains(got, m) {
			t.Fatalf("hidden %d in row %v", m, got)
		}
	}
}

func TestHideFromContinueFillsTheRowWithSeries(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Anna")
	var sers []int64
	for i := range rowLimit + 3 {
		ser, eps := s.series("Show "+string(rune('A'+i)), 2)
		s.progress(c, pid, eps[0], 100, 3000)
		sers = append(sers, ser)
	}
	s.tick()
	for _, ser := range sers[len(sers)-3:] {
		s.hide(c, pid, ser)
	}
	if got := s.continueRow(c, pid); len(got) != rowLimit {
		t.Fatalf("row has %d items, want %d", len(got), rowLimit)
	}
}

func TestHideFromContinueUnknownItem(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Anna")
	want := c.SetWatched(t.Context(), pid, 999999, true)
	if want == nil {
		t.Fatal("SetWatched on an unknown item succeeded")
	}
	if err := c.HideFromContinue(t.Context(), pid, 999999); !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
}
