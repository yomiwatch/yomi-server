package tmdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/db"
	"github.com/yomiwatch/yomi-server/internal/images"
)

type menv struct {
	t     *testing.T
	db    *sql.DB
	fake  *fakeTMDB
	img   *imgServer
	store *images.Store
	m     *Matcher
	lib   int64
}

func newMenv(t *testing.T) *menv {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	res, err := d.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', '/media/movies')`)
	if err != nil {
		t.Fatal(err)
	}
	lib, _ := res.LastInsertId()
	f := newFakeTMDB(t)
	img := newImgServer(t)
	store := images.New(t.TempDir())
	m := NewMatcher(d, newTestClient(f, img), store)
	// The fixtures use Kijkwijzer certifications;
	// TestMatcherDefaultRatingCountry covers the default.
	m.SetRatingCountry(func() string { return "NL" })
	return &menv{t: t, db: d, fake: f, img: img, store: store, lib: lib, m: m}
}

func (e *menv) insert(kind string, parent any, title string, year, season, episode any, status string) int64 {
	e.t.Helper()
	res, err := e.db.Exec(`INSERT INTO items(kind, parent_id, library_id, title, sort_title, year, season, episode, status)
		VALUES(?, ?, ?, ?, lower(?), ?, ?, ?, ?)`, kind, parent, e.lib, title, title, year, season, episode, status)
	if err != nil {
		e.t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return id
}

type row struct {
	title, sortTitle, overview, status string
	year                               sql.NullInt64
	tmdbID                             sql.NullInt64
	poster, backdrop, logo, still      string
}

func (e *menv) item(id int64) row {
	e.t.Helper()
	var r row
	err := e.db.QueryRow(`SELECT title, sort_title, overview, status, year, tmdb_id, poster, backdrop, logo, still FROM items WHERE id = ?`, id).
		Scan(&r.title, &r.sortTitle, &r.overview, &r.status, &r.year, &r.tmdbID, &r.poster, &r.backdrop, &r.logo, &r.still)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

// genres are the genres of item id: "id name,id name" in order.
func (e *menv) genres(id int64) string {
	e.t.Helper()
	var s sql.NullString
	if err := e.db.QueryRow(`SELECT group_concat(g.id || ' ' || g.name, ',') FROM
		(SELECT ig.genre_id, ig.position FROM item_genres ig WHERE ig.item_id = ? ORDER BY ig.position) x
		JOIN genres g ON g.id = x.genre_id`, id).Scan(&s); err != nil {
		e.t.Fatal(err)
	}
	return s.String
}

func (e *menv) originalLanguage(id int64) string {
	e.t.Helper()
	var l string
	if err := e.db.QueryRow(`SELECT original_language FROM items WHERE id = ?`, id).Scan(&l); err != nil {
		e.t.Fatal(err)
	}
	return l
}

// image checks that key points to a stored image with the expected content.
func (e *menv) image(key, want string) {
	e.t.Helper()
	p, ok := e.store.Path(key)
	if !ok {
		e.t.Fatalf("image %q not found", key)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "img:"+want {
		e.t.Fatalf("image %q: content %q, want %q", key, b, "img:"+want)
	}
}

func (e *menv) enrich(force bool) EnrichResult {
	e.t.Helper()
	r, err := e.m.EnrichPending(context.Background(), force)
	if err != nil {
		e.t.Fatalf("EnrichPending: %v", err)
	}
	return r
}

func (e *menv) setInception() {
	e.fake.set("/search/movie", "", map[string]any{"results": []map[string]any{
		{"id": 99, "title": "Inception 2", "release_date": "2010-01-01", "popularity": 500},
		{"id": 27205, "title": "Inception", "release_date": "2010-07-15", "popularity": 80},
	}})
	e.fake.set("/movie/27205", "nl-NL", map[string]any{"id": 27205, "title": "Inception", "overview": "NL: a thief steals secrets.",
		"release_date": "2010-07-15", "poster_path": "/poster.jpg", "backdrop_path": "/backdrop.jpg", "original_language": "en",
		"genres": []map[string]any{{"id": 28, "name": "Actie"}, {"id": 878, "name": "Sciencefiction"}}})
	e.fake.set("/movie/27205/images", "", map[string]any{"logos": []map[string]any{
		{"file_path": "/logo-en.png", "iso_639_1": "en", "vote_average": 5},
		{"file_path": "/logo-nl.png", "iso_639_1": "nl", "vote_average": 3},
	}})
}

// A movie's poster is chosen by language from its images; TMDB's own pick
// (poster_path) is used only when none fits.
func TestMoviePosterByLanguage(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	e.fake.set("/movie/27205/images", "", map[string]any{"posters": []map[string]any{
		{"file_path": "/poster-de.jpg", "iso_639_1": "de", "vote_average": 9},
		{"file_path": "/poster-en.jpg", "iso_639_1": "en", "vote_average": 3},
	}})
	id := e.insert("movie", nil, "Inception", 2010, nil, nil, "ok")
	e.enrich(false)
	it := e.item(id)
	e.image(it.poster, "/w780/poster-en.jpg")
	e.image(it.backdrop, "/original/backdrop.jpg")
}

func TestMovieMatchedAndEnriched(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	id := e.insert("movie", nil, "Inception", 2010, nil, nil, "ok")
	r := e.enrich(false)
	if r.Matched != 1 || r.NotFound != 0 || r.Failed != 0 {
		t.Fatalf("result %+v", r)
	}
	it := e.item(id)
	if it.tmdbID.Int64 != 27205 || it.title != "Inception" || it.sortTitle != "inception" || it.overview != "NL: a thief steals secrets." || it.year.Int64 != 2010 || it.status != "ok" {
		t.Fatalf("item %+v", it)
	}
	e.image(it.poster, "/w780/poster.jpg")
	e.image(it.backdrop, "/original/backdrop.jpg")
	e.image(it.logo, "/original/logo-nl.png")
	if got := e.originalLanguage(id); got != "en" {
		t.Fatalf("original language %q, want en", got)
	}
	if got := e.genres(id); got != "28 Actie,878 Sciencefiction" {
		t.Fatalf("genres %q", got)
	}
	if q := e.fake.last("/search/movie").URL.Query(); q.Get("query") != "Inception" || q.Get("year") != "2010" {
		t.Fatalf("search %v", q)
	}
	// Second round: nothing left to do.
	before := e.fake.count("/")
	if r := e.enrich(false); r.Matched != 0 || e.fake.count("/") != before {
		t.Fatalf("second round %+v, requests %d → %d", r, before, e.fake.count("/"))
	}
}

func TestMovieDutchTitleAndSortTitle(t *testing.T) {
	e := newMenv(t)
	e.fake.set("/search/movie", "", map[string]any{"results": []map[string]any{
		{"id": 5, "title": "De Grote Vlucht", "original_title": "The Great Escape", "release_date": "1963-07-04", "popularity": 10},
	}})
	e.fake.set("/movie/5", "nl-NL", map[string]any{"id": 5, "title": "De Grote Vlucht", "overview": "", "release_date": "1963-07-04"})
	e.fake.set("/movie/5", "en-US", map[string]any{"id": 5, "title": "The Great Escape", "overview": "English overview"})
	e.fake.set("/movie/5/images", "", map[string]any{"logos": []any{}})
	id := e.insert("movie", nil, "The Great Escape", 1963, nil, nil, "ok")
	e.enrich(false)
	it := e.item(id)
	if it.title != "De Grote Vlucht" || it.sortTitle != "grote vlucht" || it.overview != "English overview" {
		t.Fatalf("item %+v", it)
	}
	if it.poster != "" || it.backdrop != "" || it.logo != "" {
		t.Fatalf("expected no images: %+v", it)
	}
}

func TestSearchRetriedWithoutYear(t *testing.T) {
	e := newMenv(t)
	e.fake.set("/search/movie", "", map[string]any{"results": []any{}})
	id := e.insert("movie", nil, "Inception", 2011, nil, nil, "ok")
	r := e.enrich(false)
	if r.NotFound != 1 || e.fake.count("/search/movie") != 2 {
		t.Fatalf("result %+v, search requests %d", r, e.fake.count("/search/movie"))
	}
	if q := e.fake.last("/search/movie").URL.Query(); q.Has("year") {
		t.Fatalf("second search must be without year: %v", q)
	}
	if it := e.item(id); it.status != "unrecognized" {
		t.Fatalf("item %+v", it)
	}
}

func TestNoResultIsNotRecognised(t *testing.T) {
	e := newMenv(t)
	e.fake.set("/search/movie", "", map[string]any{"results": []any{}})
	id := e.insert("movie", nil, "Nonexistent Movie", 2020, nil, nil, "ok")
	r := e.enrich(false)
	if r.NotFound != 1 || r.Matched != 0 {
		t.Fatalf("result %+v", r)
	}
	if it := e.item(id); it.status != "unrecognized" || it.tmdbID.Valid || it.title != "Nonexistent Movie" {
		t.Fatalf("item %+v", it)
	}
	// Do not retry on every scan.
	before := e.fake.count("/")
	e.enrich(false)
	if e.fake.count("/") != before {
		t.Fatal("unrecognized item searched again without force")
	}
	// With force it is.
	e.setInception()
	e.db.Exec(`UPDATE items SET title = 'Inception', year = 2010 WHERE id = ?`, id)
	if r := e.enrich(true); r.Matched != 1 {
		t.Fatalf("force: %+v", r)
	}
	if it := e.item(id); it.status != "ok" || it.tmdbID.Int64 != 27205 {
		t.Fatalf("item after force %+v", it)
	}
}

func TestProblemItemsSkipped(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	e.insert("movie", nil, "Inception", 2010, nil, nil, "problem")
	if r := e.enrich(true); r.Matched != 0 || e.fake.count("/") != 0 {
		t.Fatalf("problem item not skipped: %+v", r)
	}
}

func (e *menv) setSeries() {
	e.fake.set("/search/tv", "", map[string]any{"results": []map[string]any{
		{"id": 1399, "name": "Game of Thrones", "first_air_date": "2011-04-17", "popularity": 300},
	}})
	e.fake.set("/tv/1399", "nl-NL", map[string]any{"id": 1399, "name": "Game of Thrones", "overview": "NL: seven kingdoms.",
		"first_air_date": "2011-04-17", "poster_path": "/tvposter.jpg", "backdrop_path": "/tvbackdrop.jpg"})
	e.fake.set("/tv/1399/images", "", map[string]any{"logos": []map[string]any{
		{"file_path": "/tvlogo.png", "iso_639_1": nil},
	}})
	e.fake.set("/tv/1399/season/1", "nl-NL", map[string]any{"id": 3624, "name": "Season 1", "season_number": 1, "overview": "NL: the first season.",
		"air_date": "2011-04-17", "poster_path": "/s1poster.jpg", "episodes": []map[string]any{
			{"id": 63056, "episode_number": 1, "name": "NL Winter Is Coming", "overview": "Ned Stark.", "still_path": "/still1.jpg"},
			{"id": 63057, "episode_number": 2, "name": "NL The Kingsroad", "overview": "", "still_path": "/still2.jpg"},
		}})
	e.fake.set("/tv/1399/season/1", "en-US", map[string]any{"id": 3624, "name": "Season 1", "season_number": 1, "episodes": []map[string]any{
		{"id": 63056, "episode_number": 1, "name": "Winter Is Coming", "overview": "EN 1"},
		{"id": 63057, "episode_number": 2, "name": "The Kingsroad", "overview": "EN 2"},
	}})
}

func TestSeriesWithSeasonAndEpisodes(t *testing.T) {
	e := newMenv(t)
	e.setSeries()
	series := e.insert("series", nil, "Game of Thrones", 2011, nil, nil, "ok")
	season := e.insert("season", series, "Season 1", nil, 1, nil, "ok")
	ep1 := e.insert("episode", season, "Episode 1", nil, 1, 1, "ok")
	ep2 := e.insert("episode", season, "Episode 2", nil, 1, 2, "problem")
	r := e.enrich(false)
	if r.Matched != 1 || r.Failed != 0 || r.Episodes != 2 {
		t.Fatalf("result %+v", r)
	}
	s := e.item(series)
	if s.tmdbID.Int64 != 1399 || s.title != "Game of Thrones" || s.overview != "NL: seven kingdoms." || s.year.Int64 != 2011 {
		t.Fatalf("series %+v", s)
	}
	e.image(s.poster, "/w780/tvposter.jpg")
	e.image(s.backdrop, "/original/tvbackdrop.jpg")
	e.image(s.logo, "/original/tvlogo.png")
	if q := e.fake.last("/search/tv").URL.Query(); q.Get("query") != "Game of Thrones" || q.Get("first_air_date_year") != "2011" {
		t.Fatalf("search %v", q)
	}
	sz := e.item(season)
	if sz.tmdbID.Int64 != 3624 || sz.title != "Season 1" || sz.overview != "NL: the first season." {
		t.Fatalf("season %+v", sz)
	}
	e.image(sz.poster, "/w780/s1poster.jpg")
	a1, a2 := e.item(ep1), e.item(ep2)
	if a1.tmdbID.Int64 != 63056 || a1.title != "NL Winter Is Coming" || a1.overview != "Ned Stark." || a1.status != "ok" {
		t.Fatalf("episode 1 %+v", a1)
	}
	if a2.tmdbID.Int64 != 63057 || a2.title != "NL The Kingsroad" || a2.overview != "EN 2" || a2.status != "problem" {
		t.Fatalf("episode 2 %+v", a2)
	}
	e.image(a1.still, "/original/still1.jpg")
	e.image(a2.still, "/original/still2.jpg")

	// A new episode of an already matched series is filled in on the next round.
	e.fake.set("/tv/1399/season/1", "nl-NL", map[string]any{"id": 3624, "name": "Season 1", "season_number": 1, "episodes": []map[string]any{
		{"id": 63056, "episode_number": 1, "name": "NL Winter Is Coming", "overview": "Ned Stark.", "still_path": "/still1.jpg"},
		{"id": 63057, "episode_number": 2, "name": "NL The Kingsroad", "overview": "x", "still_path": "/still2.jpg"},
		{"id": 63058, "episode_number": 3, "name": "NL Lord Snow", "overview": "y", "still_path": "/still3.jpg"},
	}})
	ep3 := e.insert("episode", season, "Episode 3", nil, 1, 3, "ok")
	searches := e.fake.count("/search")
	r = e.enrich(false)
	if r.Episodes != 1 || e.fake.count("/search") != searches {
		t.Fatalf("second round %+v", r)
	}
	if a3 := e.item(ep3); a3.title != "NL Lord Snow" || a3.tmdbID.Int64 != 63058 {
		t.Fatalf("episode 3 %+v", a3)
	}
	// Existing episodes keep their stills (not downloaded again).
	if e.item(ep1).still != a1.still {
		t.Fatal("still of episode 1 was replaced")
	}
}

func TestEpisodeMissingOnTMDB(t *testing.T) {
	e := newMenv(t)
	e.setSeries()
	series := e.insert("series", nil, "Game of Thrones", 2011, nil, nil, "ok")
	season := e.insert("season", series, "Season 1", nil, 1, nil, "ok")
	ep9 := e.insert("episode", season, "Episode 9", nil, 1, 9, "ok")
	e.enrich(false)
	if it := e.item(ep9); it.status != "unrecognized" || it.tmdbID.Valid || it.title != "Episode 9" {
		t.Fatalf("episode 9 %+v", it)
	}
	before := e.fake.count("/")
	e.enrich(false)
	if e.fake.count("/") != before {
		t.Fatal("unknown episode requested again without force")
	}
	e.fake.set("/tv/1399/season/1", "nl-NL", map[string]any{"id": 3624, "name": "Season 1", "overview": "o", "episodes": []map[string]any{
		{"id": 63064, "episode_number": 9, "name": "Baelor", "overview": "o9"},
	}})
	if r := e.enrich(true); r.Episodes != 1 {
		t.Fatalf("force: %+v", r)
	}
	if it := e.item(ep9); it.status != "ok" || it.title != "Baelor" || it.tmdbID.Int64 != 63064 || it.still != "" {
		t.Fatalf("episode 9 after force %+v", it)
	}
}

func TestAssignMovie(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	e.fake.set("/search/movie", "", map[string]any{"results": []any{}})
	id := e.insert("movie", nil, "Inceptoin", nil, nil, nil, "ok")
	e.enrich(false)
	if e.item(id).status != "unrecognized" {
		t.Fatal("expected unrecognized")
	}
	if err := e.m.Assign(context.Background(), id, 27205); err != nil {
		t.Fatalf("Assign: %v", err)
	}
	it := e.item(id)
	if it.status != "ok" || it.tmdbID.Int64 != 27205 || it.title != "Inception" || it.year.Int64 != 2010 {
		t.Fatalf("item %+v", it)
	}
	e.image(it.poster, "/w780/poster.jpg")

	// Matching again replaces the images and removes the old ones.
	oldPoster := it.poster
	if err := e.m.Assign(context.Background(), id, 27205); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.store.Path(oldPoster); ok {
		t.Fatal("old poster not removed")
	}
	e.image(e.item(id).poster, "/w780/poster.jpg")
}

func TestAssignSeriesRefreshesEpisodes(t *testing.T) {
	e := newMenv(t)
	e.setSeries()
	series := e.insert("series", nil, "GoT", nil, nil, nil, "unrecognized")
	season := e.insert("season", series, "Season 1", nil, 1, nil, "ok")
	ep1 := e.insert("episode", season, "Episode 1", nil, 1, 1, "ok")
	if err := e.m.Assign(context.Background(), series, 1399); err != nil {
		t.Fatalf("Assign: %v", err)
	}
	if s := e.item(series); s.status != "ok" || s.tmdbID.Int64 != 1399 || s.title != "Game of Thrones" {
		t.Fatalf("series %+v", s)
	}
	if a := e.item(ep1); a.title != "NL Winter Is Coming" || a.still == "" {
		t.Fatalf("episode %+v", a)
	}
}

// lookups counts the segment lookups of the files of item id.
func (e *menv) lookups(id int64) int {
	e.t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM segment_lookups l JOIN files f ON f.id = l.file_id WHERE f.item_id = ?`, id).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// withLookup gives item id a file with a stored TheIntroDB lookup.
func (e *menv) withLookup(id int64) {
	e.t.Helper()
	var f int64
	if e.db.QueryRow(`SELECT id FROM files WHERE item_id = ?`, id).Scan(&f) != nil {
		res, err := e.db.Exec(`INSERT INTO files(item_id, path, size, mtime) VALUES(?, ?, 1, 1)`, id, fmt.Sprintf("/media/%d.mkv", id))
		if err != nil {
			e.t.Fatal(err)
		}
		f, _ = res.LastInsertId()
	}
	if _, err := e.db.Exec(`INSERT INTO segment_lookups(file_id, source, checked_at, result) VALUES(?, 'theintrodb', 1, 'gone')`, f); err != nil {
		e.t.Fatal(err)
	}
}

// Segments are looked up by the TMDB match: a new match forgets them, the
// same one keeps them.
func TestMatchForgetsSegments(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	movie := e.insert("movie", nil, "Inception", nil, nil, nil, "ok")
	e.withLookup(movie)
	if err := e.m.Assign(context.Background(), movie, 27205); err != nil {
		t.Fatal(err)
	}
	if n := e.lookups(movie); n != 0 {
		t.Fatalf("matched movie kept %d lookups", n)
	}
	e.withLookup(movie)
	if err := e.m.Assign(context.Background(), movie, 27205); err != nil {
		t.Fatal(err)
	}
	if n := e.lookups(movie); n != 1 {
		t.Fatalf("same match: lookups = %d", n)
	}

	e.setSeries()
	series := e.insert("series", nil, "GoT", nil, nil, nil, "ok")
	season := e.insert("season", series, "Season 1", nil, 1, nil, "ok")
	ep1 := e.insert("episode", season, "Episode 1", nil, 1, 1, "ok")
	e.withLookup(ep1)
	if err := e.m.Assign(context.Background(), series, 1399); err != nil {
		t.Fatal(err)
	}
	if n := e.lookups(ep1); n != 0 {
		t.Fatalf("episode of a re-matched series kept %d lookups", n)
	}
}

func TestAssignErrors(t *testing.T) {
	e := newMenv(t)
	e.setSeries()
	series := e.insert("series", nil, "GoT", nil, nil, nil, "ok")
	season := e.insert("season", series, "Season 1", nil, 1, nil, "ok")
	if err := e.m.Assign(context.Background(), season, 1); err == nil {
		t.Fatal("matching a season must fail")
	}
	if err := e.m.Assign(context.Background(), 12345, 1); err == nil {
		t.Fatal("unknown item must fail")
	}
	movie := e.insert("movie", nil, "X", nil, nil, nil, "unrecognized")
	if err := e.m.Assign(context.Background(), movie, 404); err == nil {
		t.Fatal("unknown TMDB id must fail")
	}
	if it := e.item(movie); it.status != "unrecognized" || it.tmdbID.Valid {
		t.Fatalf("item changed after failed match: %+v", it)
	}
}

func TestEnrichWithoutKey(t *testing.T) {
	e := newMenv(t)
	e.m = NewMatcher(e.db, New(func() string { return "" }, e.fake.srv.URL, e.img.srv.URL), e.store)
	e.insert("movie", nil, "Inception", 2010, nil, nil, "ok")
	if _, err := e.m.EnrichPending(context.Background(), false); err == nil {
		t.Fatal("expected an error without a key")
	}
}

func TestImageSizesRequested(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	e.insert("movie", nil, "Inception", 2010, nil, nil, "ok")
	e.enrich(false)
	got := e.img.requested()
	for _, want := range []string{"/w780/poster.jpg", "/original/backdrop.jpg", "/original/logo-nl.png"} {
		if !slices.Contains(got, want) {
			t.Errorf("%s not requested: %v", want, got)
		}
	}
}

// rating returns items.rating and items.rating_override of id (-1 = NULL).
func (e *menv) rating(id int64) (rating, override int) {
	e.t.Helper()
	var r, o sql.NullInt64
	if err := e.db.QueryRow(`SELECT rating, rating_override FROM items WHERE id = ?`, id).Scan(&r, &o); err != nil {
		e.t.Fatal(err)
	}
	rating, override = -1, -1
	if r.Valid {
		rating = int(r.Int64)
	}
	if o.Valid {
		override = int(o.Int64)
	}
	return rating, override
}

func (e *menv) setMovieRating(id int64, cert string) {
	e.fake.set(fmt.Sprintf("/movie/%d/release_dates", id), "", map[string]any{"results": []any{
		map[string]any{"iso_3166_1": "NL", "release_dates": []any{map[string]any{"certification": cert, "type": 3}}},
	}})
}

func TestEnrichStoresRating(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	e.setMovieRating(27205, "12")
	e.setSeries()
	e.fake.set("/tv/1399/content_ratings", "", map[string]any{"results": []any{
		map[string]any{"iso_3166_1": "US", "rating": "TV-MA"},
	}})
	movie := e.insert("movie", nil, "Inception", 2010, nil, nil, "ok")
	series := e.insert("series", nil, "Game of Thrones", 2011, nil, nil, "ok")
	season := e.insert("season", series, "Season 1", nil, 1, nil, "ok")
	ep := e.insert("episode", season, "Episode 1", nil, 1, 1, "ok")
	if r := e.enrich(false); r.Matched != 2 || r.Failed != 0 {
		t.Fatalf("result %+v", r)
	}
	if r, _ := e.rating(movie); r != 12 {
		t.Fatalf("movie rating = %d, want 12", r)
	}
	if r, _ := e.rating(series); r != 18 { // US TV-MA (17) in Kijkwijzer
		t.Fatalf("series rating = %d, want 18", r)
	}
	if r, _ := e.rating(season); r != -1 {
		t.Fatalf("season rating = %d, want NULL", r)
	}
	if r, _ := e.rating(ep); r != -1 {
		t.Fatalf("episode rating = %d, want NULL", r)
	}
	if n := e.fake.count("/movie/27205/release_dates"); n != 1 {
		t.Fatalf("%d rating requests for the movie", n)
	}
}

func TestEnrichRatingFailureKeepsItem(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	e.setMovieRating(27205, "12")
	e.fake.status["/movie/27205/release_dates"] = []int{http.StatusInternalServerError}
	movie := e.insert("movie", nil, "Inception", 2010, nil, nil, "ok")
	if r := e.enrich(false); r.Matched != 1 || r.Failed != 0 {
		t.Fatalf("result %+v", r)
	}
	if it := e.item(movie); it.tmdbID.Int64 != 27205 {
		t.Fatalf("item %+v", it)
	}
	if r, _ := e.rating(movie); r != -1 {
		t.Fatalf("rating = %d, want NULL after a failed rating request", r)
	}
	// The backfill picks it up later.
	n, err := e.m.BackfillRatings(context.Background(), 50)
	if err != nil || n != 1 {
		t.Fatalf("BackfillRatings = %d, %v", n, err)
	}
	if r, _ := e.rating(movie); r != 12 {
		t.Fatalf("rating after backfill = %d, want 12", r)
	}
}

func TestBackfillRatings(t *testing.T) {
	e := newMenv(t)
	ctx := context.Background()
	a := e.insert("movie", nil, "A", nil, nil, nil, "ok")
	b := e.insert("movie", nil, "B", nil, nil, nil, "ok")
	s := e.insert("series", nil, "S", nil, nil, nil, "ok")
	unmatched := e.insert("movie", nil, "U", nil, nil, nil, "unrecognized")
	rated := e.insert("movie", nil, "R", nil, nil, nil, "ok")
	e.db.Exec(`UPDATE items SET tmdb_id = 100 + id WHERE id IN (?, ?, ?, ?)`, a, b, s, rated)
	e.db.Exec(`UPDATE items SET rating = 18 WHERE id = ?`, rated)
	e.setMovieRating(100+a, "6")
	e.setMovieRating(100+b, "AL")
	e.fake.set(fmt.Sprintf("/tv/%d/content_ratings", 100+s), "", map[string]any{"results": []any{
		map[string]any{"iso_3166_1": "NL", "rating": "14"},
	}})

	n, err := e.m.BackfillRatings(ctx, 2)
	if err != nil || n != 2 {
		t.Fatalf("first run = %d, %v; want 2", n, err)
	}
	if ra, _ := e.rating(a); ra != 6 {
		t.Fatalf("A = %d", ra)
	}
	if rb, _ := e.rating(b); rb != 0 {
		t.Fatalf("B = %d", rb)
	}
	if rs, _ := e.rating(s); rs != -1 {
		t.Fatalf("S filled beyond the limit: %d", rs)
	}
	n, err = e.m.BackfillRatings(ctx, 2)
	if err != nil || n != 1 {
		t.Fatalf("second run = %d, %v; want 1", n, err)
	}
	if rs, _ := e.rating(s); rs != 14 {
		t.Fatalf("S = %d", rs)
	}
	if ru, _ := e.rating(unmatched); ru != -1 {
		t.Fatalf("unmatched item got a rating: %d", ru)
	}
	if rr, _ := e.rating(rated); rr != 18 {
		t.Fatalf("rated item changed: %d", rr)
	}
	if n := e.fake.count(fmt.Sprintf("/movie/%d/release_dates", 100+rated)); n != 0 {
		t.Fatalf("an item with a rating was looked up %d times", n)
	}
	if n, err := e.m.BackfillRatings(ctx, 2); err != nil || n != 0 {
		t.Fatalf("third run = %d, %v; want 0", n, err)
	}
}

// After an upgrade many items have no rating yet: one call goes through
// all of them in batches instead of stopping after the first batch.
func TestBackfillRatingsAllBatchesInOneCall(t *testing.T) {
	e := newMenv(t)
	var ids []int64
	for i := range 120 {
		id := e.insert("movie", nil, fmt.Sprint("M", i), nil, nil, nil, "ok")
		e.db.Exec(`UPDATE items SET tmdb_id = 1000 + id WHERE id = ?`, id)
		e.setMovieRating(1000+id, "12")
		ids = append(ids, id)
	}
	n, err := e.m.BackfillRatings(context.Background(), BackfillLimit)
	if err != nil || n != 120 {
		t.Fatalf("BackfillRatings = %d, %v; want 120", n, err)
	}
	for _, id := range ids {
		if r, _ := e.rating(id); r != 12 {
			t.Fatalf("item %d rating = %d, want 12", id, r)
		}
	}
}

// A cap that ends inside a batch: the next call continues after the last
// item looked up.
func TestBackfillRatingsCapAcrossBatches(t *testing.T) {
	e := newMenv(t)
	ctx := context.Background()
	for i := range 60 {
		id := e.insert("movie", nil, fmt.Sprint("M", i), nil, nil, nil, "ok")
		e.db.Exec(`UPDATE items SET tmdb_id = 1000 + id WHERE id = ?`, id)
		e.setMovieRating(1000+id, "") // no usable rating: stays unrated
	}
	if n, err := e.m.BackfillRatings(ctx, 55); err != nil || n != 55 {
		t.Fatalf("first call = %d, %v; want 55", n, err)
	}
	if n, err := e.m.BackfillRatings(ctx, BackfillLimit); err != nil || n != 5 {
		t.Fatalf("second call = %d, %v; want the remaining 5", n, err)
	}
}

func TestBackfillDoesNotRetryInOneRun(t *testing.T) {
	e := newMenv(t)
	ctx := context.Background()
	a := e.insert("movie", nil, "A", nil, nil, nil, "ok")
	b := e.insert("movie", nil, "B", nil, nil, nil, "ok")
	e.db.Exec(`UPDATE items SET tmdb_id = 100 + id WHERE id IN (?, ?)`, a, b)
	// A has no certification at TMDB; B has one.
	e.setMovieRating(100+a, "")
	e.setMovieRating(100+b, "16")
	if n, err := e.m.BackfillRatings(ctx, 1); err != nil || n != 1 {
		t.Fatalf("first run = %d, %v", n, err)
	}
	if n, err := e.m.BackfillRatings(ctx, 1); err != nil || n != 1 {
		t.Fatalf("second run = %d, %v", n, err)
	}
	if rb, _ := e.rating(b); rb != 16 {
		t.Fatalf("B = %d: the second run retried A instead of moving on", rb)
	}
	if n := e.fake.count(fmt.Sprintf("/movie/%d/release_dates", 100+a)); n != 1 {
		t.Fatalf("A looked up %d times", n)
	}
}

func TestOverrideSurvivesReEnrich(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	e.setMovieRating(27205, "16")
	movie := e.insert("movie", nil, "Inception", 2010, nil, nil, "ok")
	e.db.Exec(`UPDATE items SET rating_override = 6 WHERE id = ?`, movie)
	if err := e.m.Assign(context.Background(), movie, 27205); err != nil {
		t.Fatalf("Assign: %v", err)
	}
	r, o := e.rating(movie)
	if r != 16 || o != 6 {
		t.Fatalf("rating %d, override %d; want 16 and 6", r, o)
	}
	var eff int
	e.db.QueryRow(`SELECT COALESCE(rating_override, rating) FROM items WHERE id = ?`, movie).Scan(&eff)
	if eff != 6 {
		t.Fatalf("effective rating = %d, want 6", eff)
	}
}

func TestEnrichProgress(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	e.insert("movie", nil, "Inception", 2010, nil, nil, "ok")
	e.insert("movie", nil, "Inception", 2010, nil, nil, "ok")
	if done, total, running := e.m.Progress(); done != 0 || total != 0 || running {
		t.Fatalf("before: %d/%d running %v", done, total, running)
	}
	type prog struct {
		done, total int
		running     bool
	}
	var mu sync.Mutex
	var seen []prog
	e.fake.hook = func(r *http.Request) {
		if r.URL.Path == "/search/movie" {
			d, n, run := e.m.Progress()
			mu.Lock()
			seen = append(seen, prog{d, n, run})
			mu.Unlock()
		}
	}
	e.enrich(false)
	mu.Lock()
	defer mu.Unlock()
	want := []prog{{0, 2, true}, {1, 2, true}}
	if !slices.Equal(seen, want) {
		t.Fatalf("progress during the run %v, want %v", seen, want)
	}
	if done, total, running := e.m.Progress(); done != 2 || total != 2 || running {
		t.Fatalf("after: %d/%d running %v", done, total, running)
	}
}

// Changing the rating country: RefetchRatings looks up every matched movie
// and series again with the new country; manual ratings stay, and an item
// for which TMDB answers without a usable certification becomes unrated.
func TestRefetchRatings(t *testing.T) {
	e := newMenv(t)
	ctx := context.Background()
	country := "NL"
	e.m.SetRatingCountry(func() string { return country })
	a := e.insert("movie", nil, "A", nil, nil, nil, "ok")
	b := e.insert("movie", nil, "B", nil, nil, nil, "ok")
	s := e.insert("series", nil, "S", nil, nil, nil, "ok")
	manual := e.insert("movie", nil, "M", nil, nil, nil, "ok")
	unmatched := e.insert("movie", nil, "U", nil, nil, nil, "unrecognized")
	e.db.Exec(`UPDATE items SET tmdb_id = 100 + id WHERE id IN (?, ?, ?, ?)`, a, b, s, manual)
	e.db.Exec(`UPDATE items SET rating = 12`)
	e.db.Exec(`UPDATE items SET rating_override = 6 WHERE id = ?`, manual)
	dates := func(id int64, cs ...map[string]any) {
		e.fake.set(fmt.Sprintf("/movie/%d/release_dates", 100+id), "", map[string]any{"results": cs})
	}
	cert := func(country, c string) map[string]any {
		return map[string]any{"iso_3166_1": country, "release_dates": []any{map[string]any{"certification": c, "type": 3}}}
	}
	dates(a, cert("NL", "12"), cert("DE", "16"))
	dates(b, cert("NL", "9")) // nothing for DE and US: unrated in DE
	dates(manual, cert("DE", "18"))
	e.fake.set(fmt.Sprintf("/tv/%d/content_ratings", 100+s), "", map[string]any{"results": []any{
		map[string]any{"iso_3166_1": "DE", "rating": "6"},
	}})

	country = "DE"
	var saved []int64
	save := func(after int64, failed []int64) error { saved = append(saved, after); return nil }
	n, err := e.m.RefetchRatings(ctx, 0, nil, save)
	if err != nil || n != 4 {
		t.Fatalf("RefetchRatings = %d, %v; want 4", n, err)
	}
	for _, c := range []struct {
		id, rating, override int64
	}{{a, 16, -1}, {b, -1, -1}, {s, 6, -1}, {manual, 18, 6}, {unmatched, 12, -1}} {
		r, o := e.rating(c.id)
		if int64(r) != c.rating || int64(o) != c.override {
			t.Errorf("item %d: rating %d override %d; want %d %d", c.id, r, o, c.rating, c.override)
		}
	}
	if fmt.Sprint(saved) != fmt.Sprint([]int64{manual}) {
		t.Fatalf("saved %v, want [%d] (the last item of the only batch)", saved, manual)
	}
	if done, total, running := e.m.RefetchProgress(); done != 4 || total != 4 || running {
		t.Fatalf("progress after the refetch: %d/%d running %v", done, total, running)
	}
	// The re-fetch has its own progress: EnrichPending's is untouched.
	if done, total, running := e.m.Progress(); done != 0 || total != 0 || running {
		t.Fatalf("enrichment progress %d/%d running %v", done, total, running)
	}

	// Resuming after an item only looks up the items after it.
	e.db.Exec(`UPDATE items SET rating = 12 WHERE id = ?`, a)
	if n, err := e.m.RefetchRatings(ctx, a, nil, save); err != nil || n != 3 {
		t.Fatalf("resumed RefetchRatings = %d, %v; want 3", n, err)
	}
	if r, _ := e.rating(a); r != 12 {
		t.Fatalf("A looked up again when resuming after it: %d", r)
	}
}

// A lookup that fails (5xx, transport) keeps the old rating; the pass goes
// on, but reports an error and saves the failed item apart from the resume
// point, so the retry looks up only that one.
func TestRefetchRatingsFailureKeepsRating(t *testing.T) {
	e := newMenv(t)
	ctx := context.Background()
	var ids []int64
	for i := range 3 {
		id := e.insert("movie", nil, fmt.Sprint("M", i), nil, nil, nil, "ok")
		e.db.Exec(`UPDATE items SET tmdb_id = 1000 + id, rating = 9 WHERE id = ?`, id)
		e.setMovieRating(1000+id, "16")
		ids = append(ids, id)
	}
	e.fake.status[fmt.Sprintf("/movie/%d/release_dates", 1000+ids[1])] = []int{http.StatusInternalServerError}
	var saved []string
	n, err := e.m.RefetchRatings(ctx, 0, nil, func(after int64, failed []int64) error {
		saved = append(saved, fmt.Sprint(after, failed))
		return nil
	})
	if !errors.Is(err, ErrRefetchIncomplete) || n != 3 {
		t.Fatalf("RefetchRatings = %d, %v; want 3 and ErrRefetchIncomplete", n, err)
	}
	if want := fmt.Sprint(ids[2], []int64{ids[1]}); fmt.Sprint(saved) != "["+want+"]" {
		t.Fatalf("saved %v, want [%s]", saved, want)
	}
	for i, want := range []int{16, 9, 16} {
		if r, _ := e.rating(ids[i]); r != want {
			t.Errorf("item %d rating %d, want %d", i, r, want)
		}
	}
	// Only the failed item is retried.
	e.setMovieRating(1000+ids[2], "6")
	if n, err := e.m.RefetchRatings(ctx, ids[2], []int64{ids[1]}, func(int64, []int64) error { return nil }); err != nil || n != 1 {
		t.Fatalf("retry = %d, %v", n, err)
	}
	if r, _ := e.rating(ids[1]); r != 16 {
		t.Fatalf("after the retry: %d", r)
	}
	if r, _ := e.rating(ids[2]); r != 16 {
		t.Fatalf("an item that did not fail was looked up again: %d", r)
	}
}

// A fatal error (no key, unauthorised) stops the pass with the resume
// point of the last finished batch.
func TestRefetchRatingsFatalStops(t *testing.T) {
	e := newMenv(t)
	for i := range 60 {
		id := e.insert("movie", nil, fmt.Sprint("M", i), nil, nil, nil, "ok")
		e.db.Exec(`UPDATE items SET tmdb_id = 1000 + id WHERE id = ?`, id)
		e.setMovieRating(1000+id, "12")
	}
	// The 55th item: unauthorised.
	e.fake.status["/movie/1055/release_dates"] = []int{http.StatusUnauthorized}
	var saved []int64
	_, err := e.m.RefetchRatings(context.Background(), 0, nil, func(after int64, _ []int64) error { saved = append(saved, after); return nil })
	if err == nil {
		t.Fatal("expected an error")
	}
	if fmt.Sprint(saved) != "[50]" {
		t.Fatalf("saved %v, want [50]", saved)
	}
	if _, _, running := e.m.RefetchProgress(); running {
		t.Fatal("still running")
	}
}

func TestRefetchRatingsStopsWhenCancelled(t *testing.T) {
	e := newMenv(t)
	for i := range 3 {
		id := e.insert("movie", nil, fmt.Sprint("M", i), nil, nil, nil, "ok")
		e.db.Exec(`UPDATE items SET tmdb_id = 1000 + id WHERE id = ?`, id)
		e.setMovieRating(1000+id, "12")
	}
	ctx, cancel := context.WithCancel(context.Background())
	e.fake.hook = func(r *http.Request) { cancel() }
	if _, err := e.m.RefetchRatings(ctx, 0, nil, func(int64, []int64) error { return nil }); err == nil {
		t.Fatal("expected an error after cancelling")
	}
	e.fake.mu.Lock()
	n := len(e.fake.requests)
	e.fake.mu.Unlock()
	if n > 1 {
		t.Fatalf("%d requests after cancelling", n)
	}
}

// A cancelled re-fetch that ends after a newer one started does not touch
// the newer one's progress.
func TestRefetchProgressOfNewerRunStays(t *testing.T) {
	e := newMenv(t)
	var ids []int64
	for i := range 3 {
		id := e.insert("movie", nil, fmt.Sprint("M", i), nil, nil, nil, "ok")
		e.db.Exec(`UPDATE items SET tmdb_id = 1000 + id WHERE id = ?`, id)
		e.setMovieRating(1000+id, "12")
		ids = append(ids, id)
	}
	ctxA, cancelA := context.WithCancel(context.Background())
	release := make(chan struct{})
	bDone := make(chan error, 1)
	var mu sync.Mutex
	n := 0
	e.fake.hook = func(r *http.Request) {
		mu.Lock()
		n++
		call := n
		mu.Unlock()
		switch call {
		case 1: // run A's first lookup: run B starts, then A is cancelled
			go func() {
				_, err := e.m.RefetchRatings(context.Background(), ids[1], nil, func(int64, []int64) error { return nil })
				bDone <- err
			}()
			for {
				if _, total, running := e.m.RefetchProgress(); running && total == 1 {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			cancelA()
		case 2: // run B's lookup
			<-release
		}
	}
	if _, err := e.m.RefetchRatings(ctxA, 0, nil, func(int64, []int64) error { return nil }); err == nil {
		t.Fatal("run A: expected an error")
	}
	if done, total, running := e.m.RefetchProgress(); !running || total != 1 || done != 0 {
		t.Fatalf("after run A ended: %d/%d running %v; want run B's 0/1 running", done, total, running)
	}
	close(release)
	if err := <-bDone; err != nil {
		t.Fatal(err)
	}
	if done, total, running := e.m.RefetchProgress(); running || total != 1 || done != 1 {
		t.Fatalf("after run B: %d/%d running %v", done, total, running)
	}
}

// A single lookup that times out is transient: the rating stays and is
// retried; the pass goes on.
func TestRefetchRatingsTimeoutIsTransient(t *testing.T) {
	e := newMenv(t)
	e.m.c.http.Timeout = 300 * time.Millisecond
	var ids []int64
	for i := range 2 {
		id := e.insert("movie", nil, fmt.Sprint("M", i), nil, nil, nil, "ok")
		e.db.Exec(`UPDATE items SET tmdb_id = 1000 + id, rating = 9 WHERE id = ?`, id)
		e.setMovieRating(1000+id, "16")
		ids = append(ids, id)
	}
	slow := fmt.Sprintf("/movie/%d/release_dates", 1000+ids[0])
	e.fake.hook = func(r *http.Request) {
		if r.URL.Path == slow {
			time.Sleep(600 * time.Millisecond)
		}
	}
	_, err := e.m.RefetchRatings(context.Background(), 0, nil, func(int64, []int64) error { return nil })
	if !errors.Is(err, ErrRefetchIncomplete) {
		t.Fatalf("err %v, want ErrRefetchIncomplete", err)
	}
	if r, _ := e.rating(ids[0]); r != 9 {
		t.Fatalf("timed-out item rating %d, want the old 9", r)
	}
	if r, _ := e.rating(ids[1]); r != 16 {
		t.Fatalf("next item rating %d, want 16", r)
	}
}

// Without SetRatingCountry, or with an unsupported country, the rating
// country is the default: US.
func TestMatcherDefaultRatingCountry(t *testing.T) {
	m := NewMatcher(nil, nil, nil)
	if got := m.ratingCountry(); got != DefaultRatingCountry || DefaultRatingCountry != "US" {
		t.Fatalf("ratingCountry() = %q, want US", got)
	}
	m.SetRatingCountry(func() string { return "XX" })
	if got := m.ratingCountry(); got != "US" {
		t.Fatalf("unsupported country: %q, want US", got)
	}
	m.SetRatingCountry(func() string { return "NL" })
	if got := m.ratingCountry(); got != "NL" {
		t.Fatalf("NL: %q", got)
	}
}

// A still made from the video stays while TMDB has none; a TMDB still
// replaces it.
func TestFrameStillKeptUntilTMDBHasOne(t *testing.T) {
	e := newMenv(t)
	e.setSeries()
	e.fake.set("/tv/1399/season/1", "nl-NL", map[string]any{"id": 3624, "name": "Season 1", "season_number": 1,
		"episodes": []map[string]any{{"id": 63056, "episode_number": 1, "name": "NL Winter Is Coming"}}})
	series := e.insert("series", nil, "Game of Thrones", 2011, nil, nil, "ok")
	season := e.insert("season", series, "Season 1", nil, 1, nil, "ok")
	ep1 := e.insert("episode", season, "Episode 1", nil, 1, 1, "ok")
	frame, err := e.store.Create(".jpg", func(dst string) error { return os.WriteFile(dst, []byte("frame"), 0o644) })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE items SET still = ?, still_src = 'frame' WHERE id = ?`, frame, ep1); err != nil {
		t.Fatal(err)
	}
	e.enrich(false)
	if a := e.item(ep1); a.tmdbID.Int64 != 63056 || a.still != frame {
		t.Fatalf("episode %+v, want still %s", a, frame)
	}

	e.setSeries() // now with a still
	if err := e.m.Assign(context.Background(), series, 1399); err != nil {
		t.Fatal(err)
	}
	a := e.item(ep1)
	e.image(a.still, "/original/still1.jpg")
	if _, ok := e.store.Path(frame); ok {
		t.Fatal("still from the video not removed")
	}
}
