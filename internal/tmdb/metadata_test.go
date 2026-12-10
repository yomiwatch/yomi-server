package tmdb

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
	"time"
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
	e.db.Exec(`UPDATE items SET original_language = ''`) // matched before it was stored
	e.unmatched = e.insert("movie", nil, "Home video", nil, nil, nil, "unrecognized")
	e.db.Exec(`UPDATE items SET rating = 12, rating_override = 6 WHERE id = ?`, e.movie)

	e.fake.set("/movie/27205", "de-DE", map[string]any{"id": 27205, "title": "Inception DE", "overview": "",
		"release_date": "2010-07-15", "poster_path": "/poster-de.jpg", "backdrop_path": "/backdrop-de.jpg", "original_language": "en",
		"genres": []map[string]any{{"id": 878, "name": "Science Fiction"}, {"id": 53, "name": ""}}})
	e.fake.set("/movie/27205", "en-US", map[string]any{"id": 27205, "title": "Inception", "overview": "EN: a thief."})
	e.fake.set("/movie/27205/images", "", map[string]any{"logos": []map[string]any{
		{"file_path": "/logo-en.png", "iso_639_1": "en", "vote_average": 5},
		{"file_path": "/logo-nl.png", "iso_639_1": "nl", "vote_average": 3},
		{"file_path": "/logo-de.png", "iso_639_1": "de", "vote_average": 1},
	}})
	e.fake.set("/tv/1399", "de-DE", map[string]any{"id": 1399, "name": "Game of Thrones DE", "overview": "DE: sieben Königreiche.",
		"first_air_date": "2011-04-17", "poster_path": "/tvposter-de.jpg", "original_language": "en"})
	e.fake.set("/tv/1399/season/1", "de-DE", map[string]any{"id": 3624, "name": "Staffel 1", "season_number": 1, "overview": "DE: erste Staffel.",
		"episodes": []map[string]any{
			{"id": 63056, "episode_number": 1, "name": "Der Winter naht", "overview": "DE 1", "still_path": "/still1-de.jpg"},
			{"id": 63057, "episode_number": 2, "name": "", "overview": ""},
		}})
	return e
}

// savePoint is one resume point RefetchMetadata saved.
type savePoint struct {
	after  int64
	failed []int64
}

func (s savePoint) String() string { return fmt.Sprintf("%d%v", s.after, s.failed) }

func (e *metaEnv) refetch(after int64, retry ...int64) (int, []savePoint, error) {
	var out []savePoint
	n, err := e.m.RefetchMetadata(context.Background(), after, retry, func(a int64, failed []int64) error {
		out = append(out, savePoint{a, append([]int64(nil), failed...)})
		return nil
	})
	return n, out, err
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
	if fmt.Sprint(saved) != fmt.Sprintf("[%d[]]", e.series) {
		t.Fatalf("saved %v, want [%d[]]", saved, e.series)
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
	// The original language, also of titles matched before it was stored.
	if mo, so := e.originalLanguage(e.movie), e.originalLanguage(e.series); mo != "en" || so != "en" {
		t.Fatalf("original languages %q %q, want en", mo, so)
	}
	if g := e.genres(e.movie); g != "878 Science Fiction,53 " {
		t.Fatalf("movie genres %q", g)
	}
	if so := e.originalLanguage(e.season); so != "" {
		t.Fatalf("season original language %q, want none", so)
	}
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

// A transient failure keeps the old text and images; the pass goes on,
// remembers the failed item apart from the resume point and reports
// ErrMetadataRefetchIncomplete. The retry fetches only that item.
func TestRefetchMetadataTransientKeepsText(t *testing.T) {
	e := newMetaEnv(t)
	e.lang = "de-DE"
	old := e.item(e.movie)
	e.fake.status["/movie/27205"] = []int{http.StatusInternalServerError}
	n, saves, err := e.refetch(0)
	if !errors.Is(err, ErrMetadataRefetchIncomplete) || n != 2 {
		t.Fatalf("RefetchMetadata = %d, %v; want 2 and ErrMetadataRefetchIncomplete", n, err)
	}
	if fmt.Sprint(saves) != fmt.Sprintf("[%d[%d]]", e.series, e.movie) {
		t.Fatalf("saved %v, want after the series with the movie failed", saves)
	}
	if got := e.item(e.movie); got != old {
		t.Fatalf("movie changed after a failure: %+v", got)
	}
	if e.item(e.series).title != "Game of Thrones DE" {
		t.Fatal("the series after the failed movie was not fetched")
	}
	// The retry: only the failed movie, not the series after it.
	e.db.Exec(`UPDATE items SET title = 'kept' WHERE id = ?`, e.series)
	n, saves, err = e.refetch(e.series, e.movie)
	if err != nil || n != 1 {
		t.Fatalf("retry = %d, %v; want 1", n, err)
	}
	if fmt.Sprint(saves) != fmt.Sprintf("[%d[]]", e.series) {
		t.Fatalf("saved %v after the retry", saves)
	}
	if e.item(e.movie).title != "Inception DE" || e.item(e.series).title != "kept" {
		t.Fatalf("after the retry: movie %q, series %q", e.item(e.movie).title, e.item(e.series).title)
	}

	// A failing season keeps its texts and marks its series failed.
	e.fake.status["/tv/1399/season/1"] = []int{http.StatusBadGateway}
	e.db.Exec(`UPDATE items SET title = 'old' WHERE id = ?`, e.ep1)
	if _, saves, err := e.refetch(e.movie); !errors.Is(err, ErrMetadataRefetchIncomplete) || fmt.Sprint(saves) != fmt.Sprintf("[%d[%d]]", e.series, e.series) {
		t.Fatalf("err %v saved %v", err, saves)
	}
	if e.item(e.ep1).title != "old" {
		t.Fatal("episode changed after its season failed")
	}
	if _, _, err := e.refetch(e.series, e.series); err != nil {
		t.Fatal(err)
	}
	if e.item(e.ep1).title != "Der Winter naht" {
		t.Fatal("not filled in by the retry")
	}
}

// Failed items are capped: at the cap the pass stops with the resume
// point at the last failed item, so nothing is skipped.
func TestRefetchMetadataFailedCap(t *testing.T) {
	e := newMenv(t)
	old := maxRefetchFailed
	maxRefetchFailed = 2
	t.Cleanup(func() { maxRefetchFailed = old })
	var ids []int64
	for i := range 5 {
		id := e.insert("movie", nil, fmt.Sprint("M", i), nil, nil, nil, "ok")
		e.db.Exec(`UPDATE items SET tmdb_id = 1000 + id WHERE id = ?`, id)
		e.fake.status[fmt.Sprintf("/movie/%d", 1000+id)] = []int{500}
		ids = append(ids, id)
	}
	var saves []savePoint
	n, err := e.m.RefetchMetadata(context.Background(), 0, nil, func(a int64, f []int64) error {
		saves = append(saves, savePoint{a, append([]int64(nil), f...)})
		return nil
	})
	if !errors.Is(err, ErrMetadataRefetchIncomplete) || n != 2 {
		t.Fatalf("RefetchMetadata = %d, %v; want 2 and incomplete", n, err)
	}
	if fmt.Sprint(saves) != fmt.Sprintf("[%d[%d %d]]", ids[1], ids[0], ids[1]) {
		t.Fatalf("saved %v", saves)
	}
}

// Unchanged TMDB images are not downloaded again: same keys, no requests.
func TestRefetchMetadataKeepsUnchangedImages(t *testing.T) {
	e := newMetaEnv(t)
	before, beforeSeries := e.item(e.movie), e.item(e.series)
	requests := len(e.img.requested())
	if _, _, err := e.refetch(0); err != nil { // the same language
		t.Fatal(err)
	}
	if got := e.item(e.movie); got.poster != before.poster || got.logo != before.logo {
		t.Fatalf("images replaced: %+v, was %+v", got, before)
	}
	if n := len(e.img.requested()); n != requests {
		t.Fatalf("%d image downloads for unchanged images", n-requests)
	}
	// A new language with another poster: only that one is downloaded.
	e.lang = "de-DE"
	if _, _, err := e.refetch(0); err != nil {
		t.Fatal(err)
	}
	if got := e.item(e.series); got.logo != beforeSeries.logo || got.poster == beforeSeries.poster {
		t.Fatalf("series %+v, was %+v", got, beforeSeries)
	}
	got := append([]string(nil), e.img.requested()[requests:]...)
	slices.Sort(got)
	if fmt.Sprint(got) != "[/original/logo-de.png /w780/poster-de.jpg /w780/tvposter-de.jpg]" {
		t.Fatalf("downloads %v", got)
	}
}

// A season that times out is a transient failure of its series, not a
// fatal error: the other seasons and items are still fetched.
func TestRefetchMetadataSeasonTimeout(t *testing.T) {
	e := newMetaEnv(t)
	e.lang = "de-DE"
	season2 := e.insert("season", e.series, "Season 2", nil, 2, nil, "ok")
	e.db.Exec(`UPDATE items SET tmdb_id = 3625 WHERE id = ?`, season2)
	e.fake.set("/tv/1399/season/2", "de-DE", map[string]any{"id": 3625, "name": "Staffel 2", "season_number": 2, "overview": "DE 2"})
	e.m.c.http.Timeout = 300 * time.Millisecond
	e.fake.hook = func(r *http.Request) {
		if r.URL.Path == "/tv/1399/season/1" {
			time.Sleep(600 * time.Millisecond)
		}
	}
	_, saves, err := e.refetch(0)
	if !errors.Is(err, ErrMetadataRefetchIncomplete) || fmt.Sprint(saves) != fmt.Sprintf("[%d[%d]]", e.series, e.series) {
		t.Fatalf("err %v saved %v", err, saves)
	}
	if e.item(season2).title != "Staffel 2" {
		t.Fatal("the season after the slow one was not fetched")
	}
}

// Match manually does not wait for a whole metadata round: the Matcher's
// lock is taken per item.
func TestAssignDuringMetadataRefetch(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	for i := range 30 {
		id := e.insert("movie", nil, fmt.Sprint("M", i), nil, nil, nil, "ok")
		e.db.Exec(`UPDATE items SET tmdb_id = 1000 + id WHERE id = ?`, id)
		e.fake.set(fmt.Sprintf("/movie/%d", 1000+id), "", map[string]any{"id": 1000 + id, "title": fmt.Sprint("T", i), "overview": "o"})
	}
	target := e.insert("movie", nil, "Inception", 2010, nil, nil, "unrecognized")
	e.fake.hook = func(r *http.Request) { time.Sleep(15 * time.Millisecond) }
	var finished atomic.Bool
	done := make(chan error, 1)
	go func() {
		_, err := e.m.RefetchMetadata(context.Background(), 0, nil, func(int64, []int64) error { return nil })
		finished.Store(true)
		done <- err
	}()
	for {
		if d, _, _ := e.m.MetadataRefetchProgress(); d >= 2 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := e.m.Assign(context.Background(), target, 27205); err != nil {
		t.Fatal(err)
	}
	if finished.Load() {
		t.Fatal("Assign waited for the whole metadata round")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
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
