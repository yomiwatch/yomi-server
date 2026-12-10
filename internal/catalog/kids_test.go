package catalog

import (
	"errors"
	"slices"
	"testing"
)

func (s *seed) genre(item int64, ids ...int64) {
	s.t.Helper()
	for i, g := range ids {
		if _, err := s.d.Exec(`INSERT OR IGNORE INTO genres(id, name) VALUES(?, ?)`, g, map[int64]string{16: "Animatie", 10751: "Familie", 10762: "Kids", 99: "Documentaire", 80: "Misdaad"}[g]); err != nil {
			s.t.Fatal(err)
		}
		if _, err := s.d.Exec(`INSERT INTO item_genres(item_id, genre_id, position) VALUES(?, ?, ?)`, item, g, i); err != nil {
			s.t.Fatal(err)
		}
	}
}

// A profile that sees only titles for children sees a title with a genre
// for children (Animation, Family, Kids) or one set as for children by
// hand, never one set as not for children; the age limit still applies,
// and a series is visible or hidden with its seasons and episodes.
func TestKidsOnly(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	anim, family, docu, unknown, byHand, notForKids, rated16 := s.movie("Anim"), s.movie("Family"), s.movie("Docu"),
		s.movie("Unknown"), s.movie("ByHand"), s.movie("NotForKids"), s.movie("Rated16")
	kidsShow, kidsEps := s.series("Kids show", 1)
	crime, crimeEps := s.series("Crime docu", 1)
	s.genre(anim, 16, 35)
	s.genre(family, 12, 10751)
	s.genre(docu, 99)
	s.genre(byHand, 99)
	s.genre(notForKids, 16)
	s.genre(rated16, 16)
	s.genre(kidsShow, 10762)
	s.genre(crime, 99, 80)
	for _, id := range []int64{anim, family, docu, unknown, byHand, notForKids, kidsShow, crime} {
		s.rate(id, 6)
	}
	s.rate(rated16, 16)
	if _, err := s.d.Exec(`UPDATE items SET kids_override = 1 WHERE id = ?`, byHand); err != nil {
		t.Fatal(err)
	}
	if _, err := s.d.Exec(`UPDATE items SET kids_override = 0 WHERE id = ?`, notForKids); err != nil {
		t.Fatal(err)
	}
	kid, adult := s.profile("Kid"), s.profile("Parent")
	if _, err := s.d.Exec(`UPDATE profiles SET kids_only = 1, max_age = 9 WHERE id = ?`, kid); err != nil {
		t.Fatal(err)
	}

	movies, err := c.List(ctx, kid, ListQuery{Kind: "movie"})
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, "movies for the kid", movies.Items, anim, family, byHand)
	series, err := c.List(ctx, kid, ListQuery{Kind: "series"})
	if err != nil {
		t.Fatal(err)
	}
	wantIDs(t, "series for the kid", series.Items, kidsShow)
	for id, want := range map[int64]bool{kidsEps[0]: true, crimeEps[0]: false, crime: false, docu: false} {
		ok, err := c.Allowed(ctx, kid, id)
		if err != nil {
			t.Fatal(err)
		}
		if ok != want {
			t.Errorf("Allowed(%d) = %v, want %v", id, ok, want)
		}
	}
	if _, err := c.Detail(ctx, kid, crime); !errors.Is(err, ErrNotFound) {
		t.Errorf("detail of the crime docu: %v", err)
	}

	all, err := c.List(ctx, adult, ListQuery{Kind: "movie"})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Items) != 7 {
		t.Errorf("the parent sees %d movies, want 7", len(all.Items))
	}
}

func TestScreensaverGenres(t *testing.T) {
	c, s := newSeed(t)
	pid := s.profile("Anna")
	m := s.movie("Anim")
	s.backdrop(m)
	s.genre(m, 16, 10751)
	items, err := c.Screensaver(t.Context(), pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || !slices.Equal(items[0].Genres, []string{"Animatie", "Familie"}) {
		t.Fatalf("screensaver = %+v", items)
	}
}
