package catalog

import (
	"errors"
	"slices"
	"testing"
)

// libFixture: a shown movie and series in the household's library, and a
// movie and a series in a second library that the household had (with a
// favourite and progress on both) until it was taken away.
type libFixture struct {
	c                      *Catalog
	pid                    int64
	shown, hidden          int64
	hiddenSeries, hiddenEp int64
	hiddenSeason           int64
}

func newLibFixture(t *testing.T) *libFixture {
	t.Helper()
	c, s := newSeed(t)
	f := &libFixture{c: c, pid: s.profile("Anna")}
	f.shown = s.movie("Shown")
	r, err := s.d.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', '/media/other')`)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := r.LastInsertId()
	if _, err := s.d.Exec(`INSERT INTO household_libraries(household_id, library_id) VALUES(1, ?)`, other); err != nil {
		t.Fatal(err)
	}
	s.lib = other
	f.hidden = s.movie("Hidden")
	var eps []int64
	f.hiddenSeries, eps = s.series("Hidden Series", 2)
	f.hiddenEp = eps[0]
	if err := s.d.QueryRow(`SELECT id FROM items WHERE parent_id = ? AND kind = 'season'`, f.hiddenSeries).Scan(&f.hiddenSeason); err != nil {
		t.Fatal(err)
	}
	for _, it := range []int64{f.hidden, f.hiddenSeries} {
		if err := c.AddFavorite(t.Context(), f.pid, it); err != nil {
			t.Fatal(err)
		}
	}
	s.progress(c, f.pid, f.hidden, 100, 6000)
	s.progress(c, f.pid, f.hiddenEp, 100, 6000)
	if _, err := s.d.Exec(`DELETE FROM household_libraries WHERE library_id = ?`, other); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestHiddenLibraryNotInHome(t *testing.T) {
	f := newLibFixture(t)
	h, err := f.c.Home(t.Context(), f.pid)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(h.RecentlyAdded); !slices.Equal(got, []int64{f.shown}) {
		t.Fatalf("recentlyAdded = %v, want [%d]", got, f.shown)
	}
	if len(h.ContinueWatching) != 0 {
		t.Fatalf("continueWatching = %v, want none", ids(h.ContinueWatching))
	}
}

func TestHiddenLibraryNotInContinueWatching(t *testing.T) {
	f := newLibFixture(t)
	got, err := f.c.continueWatching(t.Context(), f.pid, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("continueWatching = %v, want none", ids(got))
	}
}

func TestHiddenLibraryNotInList(t *testing.T) {
	f := newLibFixture(t)
	for kind, want := range map[string][]int64{"movie": {f.shown}, "series": nil} {
		r, err := f.c.List(t.Context(), f.pid, ListQuery{Kind: kind})
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(r.Items); !slices.Equal(got, want) || r.Total != len(want) {
			t.Fatalf("%s: items %v total %d, want %v", kind, got, r.Total, want)
		}
	}
}

func TestHiddenLibraryNotInSearch(t *testing.T) {
	f := newLibFixture(t)
	r, err := f.c.Search(t.Context(), f.pid, "hidden")
	if err != nil {
		t.Fatal(err)
	}
	if len(r) != 0 {
		t.Fatalf("search = %v, want none", ids(r))
	}
}

func TestHiddenLibraryNotInDetail(t *testing.T) {
	f := newLibFixture(t)
	for _, id := range []int64{f.hidden, f.hiddenSeries, f.hiddenSeason, f.hiddenEp} {
		if _, err := f.c.Detail(t.Context(), f.pid, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("detail %d: %v, want ErrNotFound", id, err)
		}
		if ok, err := f.c.Allowed(t.Context(), f.pid, id); err != nil || ok {
			t.Fatalf("allowed %d = %v, %v, want false", id, ok, err)
		}
	}
	if _, err := f.c.Detail(t.Context(), f.pid, f.shown); err != nil {
		t.Fatal(err)
	}
}

func TestHiddenLibraryNotInFavorites(t *testing.T) {
	f := newLibFixture(t)
	fav, err := f.c.Favorites(t.Context(), f.pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(fav) != 0 {
		t.Fatalf("favourites = %v, want none", ids(fav))
	}
	if err := f.c.AddFavorite(t.Context(), f.pid, f.hidden); !errors.Is(err, ErrNotFound) {
		t.Fatalf("AddFavorite: %v, want ErrNotFound", err)
	}
	if err := f.c.SaveProgress(t.Context(), f.pid, f.hidden, 1, 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SaveProgress: %v, want ErrNotFound", err)
	}
}
