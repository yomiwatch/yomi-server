package tmdb

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
)

// metaEnv has Inception and Game of Thrones (season 1, episodes 1 and 2,
// and an unmatched episode 3) matched in Dutch, and German answers.
type metaEnv struct {
	*menv
	lang                                 string
	movie, series, season, ep1, ep2, ep3 int64
	unmatched                            int64
}

func newMetaEnv(t *testing.T) *metaEnv {
	e := &metaEnv{menv: newMenv(t), lang: "nl-NL"}
	e.m.c.SetLanguage(func() string { return e.lang })
	e.setInception()
	e.setSeries()
	e.movie = e.insert("movie", nil, "Inception", 2010, nil, nil, "ok")
	e.series = e.insert("series", nil, "Game of Thrones", 2011, nil, nil, "ok")
	e.season = e.insert("season", e.series, "Season 1", nil, 1, nil, "ok")
	e.ep1 = e.insert("episode", e.season, "Episode 1", nil, 1, 1, "ok")
	e.ep2 = e.insert("episode", e.season, "Episode 2", nil, 1, 2, "ok")
	e.ep3 = e.insert("episode", e.season, "Episode 3", nil, 1, 3, "ok") // not on TMDB: stays unmatched
	e.enrich(false)
	e.unmatched = e.insert("movie", nil, "Home video", nil, nil, nil, "unrecognized")
	e.db.Exec(`UPDATE items SET rating = 12, rating_override = 6 WHERE id = ?`, e.movie)

	e.fake.set("/movie/27205", "de-DE", map[string]any{"id": 27205, "title": "Inception DE", "overview": "",
		"release_date": "2010-07-15", "poster_path": "/poster-de.jpg", "backdrop_path": "/backdrop-de.jpg"})
	e.fake.set("/movie/27205", "en-US", map[string]any{"id": 27205, "title": "Inception", "overview": "EN: a thief."})
	e.fake.set("/movie/27205/images", "", map[string]any{"logos": []map[string]any{
		{"file_path": "/logo-en.png", "iso_639_1": "en", "vote_average": 5},
		{"file_path": "/logo-nl.png", "iso_639_1": "nl", "vote_average": 3},
		{"file_path": "/logo-de.png", "iso_639_1": "de", "vote_average": 1},
	}})
	e.fake.set("/tv/1399", "de-DE", map[string]any{"id": 1399, "name": "Game of Thrones DE", "overview": "DE: sieben Königreiche.",
		"first_air_date": "2011-04-17", "poster_path": "/tvposter-de.jpg"})
	e.fake.set("/tv/1399/season/1", "de-DE", map[string]any{"id": 3624, "name": "Staffel 1", "season_number": 1, "overview": "DE: erste Staffel.",
		"episodes": []map[string]any{
			{"id": 63056, "episode_number": 1, "name": "Der Winter naht", "overview": "DE 1", "still_path": "/still1-de.jpg"},
			{"id": 63057, "episode_number": 2, "name": "", "overview": ""},
		}})
	return e
}

func (e *metaEnv) refetch(after int64) (int, []int64, error) {
	var saved []int64
	n, err := e.m.RefetchMetadata(context.Background(), after, func(a int64) error { saved = append(saved, a); return nil })
	return n, saved, err
}

func TestRefetchMetadata(t *testing.T) {
	e := newMetaEnv(t)
	before := map[int64]row{}
	for _, id := range []int64{e.movie, e.series, e.season, e.ep1, e.ep2, e.ep3, e.unmatched} {
		before[id] = e.item(id)
	}
	e.lang = "de-DE"
	n, saved, err := e.refetch(0)
	if err != nil || n != 2 {
		t.Fatalf("RefetchMetadata = %d, %v; want 2", n, err)
	}
	if fmt.Sprint(saved) != fmt.Sprint([]int64{e.series}) {
		t.Fatalf("saved %v, want [%d]", saved, e.series)
	}

	mv := e.item(e.movie)
	if mv.title != "Inception DE" || mv.sortTitle != "inception de" || mv.overview != "EN: a thief." ||
		mv.tmdbID.Int64 != 27205 || mv.year.Int64 != 2010 || mv.status != "ok" {
		t.Fatalf("movie %+v", mv)
	}
	e.image(mv.poster, "/w780/poster-de.jpg")
	e.image(mv.logo, "/original/logo-de.png")
	if mv.backdrop != before[e.movie].backdrop {
		t.Fatal("the backdrop was replaced")
	}
	if r, o := e.rating(e.movie); r != 12 || o != 6 {
		t.Fatalf("rating %d override %d; want 12 and 6 unchanged", r, o)
	}
	if _, ok := e.store.Path(before[e.movie].logo); ok {
		t.Fatal("the old logo was not removed")
	}

	sr := e.item(e.series)
	if sr.title != "Game of Thrones DE" || sr.overview != "DE: sieben Königreiche." || sr.tmdbID.Int64 != 1399 {
		t.Fatalf("series %+v", sr)
	}
	e.image(sr.poster, "/w780/tvposter-de.jpg")
	e.image(sr.logo, "/original/tvlogo.png") // only a language-neutral one
	sz := e.item(e.season)
	if sz.title != "Staffel 1" || sz.overview != "DE: erste Staffel." || sz.tmdbID.Int64 != 3624 || sz.poster != before[e.season].poster {
		t.Fatalf("season %+v", sz)
	}
	a1, a2 := e.item(e.ep1), e.item(e.ep2)
	if a1.title != "Der Winter naht" || a1.overview != "DE 1" || a1.tmdbID.Int64 != 63056 || a1.still != before[e.ep1].still {
		t.Fatalf("episode 1 %+v", a1)
	}
	// Missing in German: from en-US.
	if a2.title != "The Kingsroad" || a2.overview != "EN 2" || a2.tmdbID.Int64 != 63057 {
		t.Fatalf("episode 2 %+v", a2)
	}
	for _, id := range []int64{e.ep3, e.unmatched} {
		if got := e.item(id); got != before[id] {
			t.Fatalf("item %d changed: %+v, was %+v", id, got, before[id])
		}
	}
	if done, total, running := e.m.MetadataRefetchProgress(); done != 2 || total != 2 || running {
		t.Fatalf("progress %d/%d running %v", done, total, running)
	}
	if done, total, _ := e.m.RefetchProgress(); done != 0 || total != 0 {
		t.Fatalf("rating re-fetch progress touched: %d/%d", done, total)
	}

	// Resuming after the movie only fetches the series.
	e.db.Exec(`UPDATE items SET title = 'old' WHERE id = ?`, e.movie)
	if n, _, err := e.refetch(e.movie); err != nil || n != 1 {
		t.Fatalf("resumed = %d, %v; want 1", n, err)
	}
	if e.item(e.movie).title != "old" {
		t.Fatal("the movie was fetched again when resuming after it")
	}
}

// A transient failure keeps the old text and images; the pass goes on but
// reports ErrMetadataRefetchIncomplete with a resume point before the item.
func TestRefetchMetadataTransientKeepsText(t *testing.T) {
	e := newMetaEnv(t)
	e.lang = "de-DE"
	old := e.item(e.movie)
	e.fake.status["/movie/27205"] = []int{http.StatusInternalServerError}
	n, saved, err := e.refetch(0)
	if !errors.Is(err, ErrMetadataRefetchIncomplete) || n != 2 {
		t.Fatalf("RefetchMetadata = %d, %v; want 2 and ErrMetadataRefetchIncomplete", n, err)
	}
	if fmt.Sprint(saved) != fmt.Sprint([]int64{e.movie - 1}) {
		t.Fatalf("saved %v, want [%d]", saved, e.movie-1)
	}
	if got := e.item(e.movie); got != old {
		t.Fatalf("movie changed after a failure: %+v", got)
	}
	if e.item(e.series).title != "Game of Thrones DE" {
		t.Fatal("the series after the failed movie was not fetched")
	}
	// A failing season keeps its texts too.
	e.fake.status["/tv/1399/season/1"] = []int{http.StatusBadGateway}
	e.db.Exec(`UPDATE items SET title = 'old' WHERE id = ?`, e.ep1)
	if _, _, err := e.refetch(e.movie); !errors.Is(err, ErrMetadataRefetchIncomplete) {
		t.Fatalf("err %v, want ErrMetadataRefetchIncomplete", err)
	}
	if e.item(e.ep1).title != "old" {
		t.Fatal("episode changed after its season failed")
	}
	// The retry fills everything in.
	if _, _, err := e.refetch(0); err != nil {
		t.Fatal(err)
	}
	if e.item(e.movie).title != "Inception DE" || e.item(e.ep1).title != "Der Winter naht" {
		t.Fatal("not filled in by the retry")
	}
}

// A title TMDB no longer knows (404) is left alone and keeps its match.
func TestRefetchMetadataNotFoundKeepsMatch(t *testing.T) {
	e := newMetaEnv(t)
	e.lang = "de-DE"
	old := e.item(e.movie)
	e.fake.status["/movie/27205"] = []int{http.StatusNotFound}
	if _, _, err := e.refetch(0); err != nil {
		t.Fatal(err)
	}
	if got := e.item(e.movie); got != old {
		t.Fatalf("movie changed: %+v", got)
	}
}

// Unauthorised stops the pass.
func TestRefetchMetadataFatalStops(t *testing.T) {
	e := newMetaEnv(t)
	e.lang = "de-DE"
	e.fake.status["/movie/27205"] = []int{http.StatusUnauthorized}
	if _, saved, err := e.refetch(0); err == nil || errors.Is(err, ErrMetadataRefetchIncomplete) || len(saved) != 0 {
		t.Fatalf("err %v saved %v; want a fatal error and no resume point", err, saved)
	}
	if e.item(e.series).title != "Game of Thrones" {
		t.Fatal("continued after a fatal error")
	}
	if _, _, running := e.m.MetadataRefetchProgress(); running {
		t.Fatal("still running")
	}
}

// The item is matched to another title meanwhile: nothing is stored and
// the new downloads are removed.
func TestRefetchMetadataRematchedMeanwhile(t *testing.T) {
	e := newMetaEnv(t)
	e.lang = "de-DE"
	e.fake.hook = func(r *http.Request) {
		if r.URL.Path == "/movie/27205/images" {
			e.db.Exec(`UPDATE items SET tmdb_id = 1 WHERE id = ?`, e.movie)
		}
	}
	if _, _, err := e.refetch(0); err != nil {
		t.Fatal(err)
	}
	if got := e.item(e.movie); got.title != "Inception" || got.tmdbID.Int64 != 1 {
		t.Fatalf("movie %+v", got)
	}
}
