package trackpref

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/db"
)

type fixture struct {
	t                                    *testing.T
	d                                    *sql.DB
	s                                    Store
	profile                              int64
	movie, series, season, ep1, ep2, ep3 int64
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	path := filepath.Join(t.TempDir(), "yomi.db")
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	rd, err := db.OpenReader(path, 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rd.Close() })
	f := &fixture{t: t, d: d, s: Store{DB: d, RD: rd, Now: func() time.Time { return time.Unix(1000, 0) }}}
	f.exec(`INSERT INTO libraries(kind, path) VALUES('movies', '/m')`)
	f.profile = f.insert(`INSERT INTO profiles(name, audio_language, subtitle_mode, subtitle_language) VALUES('Anna', 'en', 'foreign', 'nl')`)
	item := func(kind string, parent any) int64 {
		return f.insert(`INSERT INTO items(kind, parent_id, library_id, title, sort_title, added_at) VALUES(?, ?, 1, 't', 't', 1)`, kind, parent)
	}
	f.movie = item("movie", nil)
	f.series = item("series", nil)
	f.season = item("season", f.series)
	f.ep1 = item("episode", f.season)
	f.ep2 = item("episode", f.season)
	f.ep3 = item("episode", f.series) // an episode without a season
	return f
}

func (f *fixture) exec(q string, args ...any) {
	f.t.Helper()
	if _, err := f.d.Exec(q, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) insert(q string, args ...any) int64 {
	f.t.Helper()
	r, err := f.d.Exec(q, args...)
	if err != nil {
		f.t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

func (f *fixture) rows() int {
	f.t.Helper()
	var n int
	if err := f.d.QueryRow(`SELECT COUNT(*) FROM track_choices`).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func TestTitleOf(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, c := range []struct {
		name     string
		id, want int64
	}{
		{"movie", f.movie, f.movie},
		{"series", f.series, f.series},
		{"season", f.season, f.series},
		{"episode", f.ep1, f.series},
		{"episode without season", f.ep3, f.series},
	} {
		got, err := f.s.TitleOf(ctx, c.id)
		if err != nil || got != c.want {
			t.Errorf("%s: TitleOf = %d, %v; want %d", c.name, got, err, c.want)
		}
	}
	if _, err := f.s.TitleOf(ctx, 9999); !errors.Is(err, catalog.ErrNotFound) {
		t.Errorf("unknown item: err = %v", err)
	}
}

func TestPrefAndChoice(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	pref := func(id int64) (Pref, string) {
		t.Helper()
		p, src, err := f.s.Pref(ctx, f.profile, id)
		if err != nil {
			t.Fatal(err)
		}
		return p, src
	}
	profile := Pref{AudioLanguage: "en", SubtitleMode: "foreign", SubtitleLanguage: "nl"}
	if p, src := pref(f.ep2); p != profile || src != "profile" {
		t.Fatalf("before = %+v %s", p, src)
	}
	// A choice on episode 1 applies to the whole series.
	if err := f.s.SetChoice(ctx, f.profile, f.ep1, "ja", "en"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{f.ep1, f.ep2, f.ep3, f.season, f.series} {
		if p, src := pref(id); p != (Pref{AudioLanguage: "ja", SubtitleMode: "always", SubtitleLanguage: "en"}) || src != "title" {
			t.Fatalf("item %d = %+v %s", id, p, src)
		}
	}
	if p, src := pref(f.movie); p != profile || src != "profile" {
		t.Fatalf("movie = %+v %s", p, src)
	}
	// Overwrite; no subtitles = mode off.
	if err := f.s.SetChoice(ctx, f.profile, f.season, "", ""); err != nil {
		t.Fatal(err)
	}
	if p, src := pref(f.ep2); p != (Pref{SubtitleMode: "off"}) || src != "title" {
		t.Fatalf("after overwrite = %+v %s", p, src)
	}
	if n := f.rows(); n != 1 {
		t.Fatalf("rows = %d", n)
	}
	if err := f.s.ClearChoice(ctx, f.profile, f.ep2); err != nil {
		t.Fatal(err)
	}
	if p, src := pref(f.ep1); p != profile || src != "profile" {
		t.Fatalf("after clear = %+v %s", p, src)
	}
	if err := f.s.ClearChoice(ctx, f.profile, f.ep2); err != nil {
		t.Fatalf("second clear: %v", err)
	}
	if err := f.s.SetChoice(ctx, f.profile, 9999, "en", ""); !errors.Is(err, catalog.ErrNotFound) {
		t.Fatalf("unknown item: err = %v", err)
	}
}

func TestChoiceCascades(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	other := f.insert(`INSERT INTO profiles(name) VALUES('Bo')`)
	for _, c := range []struct {
		p, item int64
	}{{f.profile, f.ep1}, {f.profile, f.movie}, {other, f.movie}} {
		if err := f.s.SetChoice(ctx, c.p, c.item, "en", "nl"); err != nil {
			t.Fatal(err)
		}
	}
	if n := f.rows(); n != 3 {
		t.Fatalf("rows = %d", n)
	}
	f.exec(`DELETE FROM items WHERE id = ?`, f.series)
	if n := f.rows(); n != 2 {
		t.Fatalf("after deleting the series: rows = %d", n)
	}
	f.exec(`DELETE FROM profiles WHERE id = ?`, other)
	if n := f.rows(); n != 1 {
		t.Fatalf("after deleting the profile: rows = %d", n)
	}
}

func TestPrefOriginalLanguage(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.exec(`UPDATE items SET original_language = 'en' WHERE id = ?`, f.movie)
	f.exec(`UPDATE items SET original_language = 'ja' WHERE id = ?`, f.series)
	// Episodes and seasons have the series' original language, also with a
	// per-title choice.
	if err := f.s.SetChoice(ctx, f.profile, f.ep3, "", "en"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		item int64
		want string
	}{{f.movie, "en"}, {f.series, "ja"}, {f.season, "ja"}, {f.ep1, "ja"}, {f.ep3, "ja"}} {
		p, _, err := f.s.Pref(ctx, f.profile, c.item)
		if err != nil {
			t.Fatal(err)
		}
		if p.Original != c.want {
			t.Errorf("item %d: original = %q, want %q", c.item, p.Original, c.want)
		}
	}
}
