package tmdb

import (
	"context"
	"database/sql"
	"os"
	"slices"
	"testing"

	"github.com/flowan/yomi-server/internal/db"
	"github.com/flowan/yomi-server/internal/images"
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
	res, err := d.Exec(`INSERT INTO libraries(kind, path) VALUES('films', '/media/films')`)
	if err != nil {
		t.Fatal(err)
	}
	lib, _ := res.LastInsertId()
	f := newFakeTMDB(t)
	img := newImgServer(t)
	store := images.New(t.TempDir())
	return &menv{t: t, db: d, fake: f, img: img, store: store, lib: lib, m: NewMatcher(d, newTestClient(f, img), store)}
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

// image controleert dat key naar een opgeslagen afbeelding met de verwachte inhoud wijst.
func (e *menv) image(key, want string) {
	e.t.Helper()
	p, ok := e.store.Path(key)
	if !ok {
		e.t.Fatalf("afbeelding %q niet gevonden", key)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "img:"+want {
		e.t.Fatalf("afbeelding %q: inhoud %q, wil %q", key, b, "img:"+want)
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
	e.fake.set("/movie/27205", "nl-NL", map[string]any{"id": 27205, "title": "Inception", "overview": "Een dief steelt geheimen.",
		"release_date": "2010-07-15", "poster_path": "/poster.jpg", "backdrop_path": "/backdrop.jpg"})
	e.fake.set("/movie/27205/images", "", map[string]any{"logos": []map[string]any{
		{"file_path": "/logo-en.png", "iso_639_1": "en", "vote_average": 5},
		{"file_path": "/logo-nl.png", "iso_639_1": "nl", "vote_average": 3},
	}})
}

func TestFilmMatchedAndEnriched(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	id := e.insert("film", nil, "Inception", 2010, nil, nil, "ok")
	r := e.enrich(false)
	if r.Matched != 1 || r.NotFound != 0 || r.Failed != 0 {
		t.Fatalf("resultaat %+v", r)
	}
	it := e.item(id)
	if it.tmdbID.Int64 != 27205 || it.title != "Inception" || it.sortTitle != "inception" || it.overview != "Een dief steelt geheimen." || it.year.Int64 != 2010 || it.status != "ok" {
		t.Fatalf("item %+v", it)
	}
	e.image(it.poster, "/w780/poster.jpg")
	e.image(it.backdrop, "/original/backdrop.jpg")
	e.image(it.logo, "/w500/logo-nl.png")
	if q := e.fake.last("/search/movie").URL.Query(); q.Get("query") != "Inception" || q.Get("year") != "2010" {
		t.Fatalf("zoekopdracht %v", q)
	}
	// Tweede ronde: niets meer te doen.
	before := e.fake.count("/")
	if r := e.enrich(false); r.Matched != 0 || e.fake.count("/") != before {
		t.Fatalf("tweede ronde %+v, verzoeken %d → %d", r, before, e.fake.count("/"))
	}
}

func TestFilmDutchTitleAndSortTitle(t *testing.T) {
	e := newMenv(t)
	e.fake.set("/search/movie", "", map[string]any{"results": []map[string]any{
		{"id": 5, "title": "De Grote Vlucht", "original_title": "The Great Escape", "release_date": "1963-07-04", "popularity": 10},
	}})
	e.fake.set("/movie/5", "nl-NL", map[string]any{"id": 5, "title": "De Grote Vlucht", "overview": "", "release_date": "1963-07-04"})
	e.fake.set("/movie/5", "en-US", map[string]any{"id": 5, "title": "The Great Escape", "overview": "English overview"})
	e.fake.set("/movie/5/images", "", map[string]any{"logos": []any{}})
	id := e.insert("film", nil, "The Great Escape", 1963, nil, nil, "ok")
	e.enrich(false)
	it := e.item(id)
	if it.title != "De Grote Vlucht" || it.sortTitle != "grote vlucht" || it.overview != "English overview" {
		t.Fatalf("item %+v", it)
	}
	if it.poster != "" || it.backdrop != "" || it.logo != "" {
		t.Fatalf("geen afbeeldingen verwacht: %+v", it)
	}
}

func TestSearchRetriedWithoutYear(t *testing.T) {
	e := newMenv(t)
	e.fake.set("/search/movie", "", map[string]any{"results": []any{}})
	id := e.insert("film", nil, "Inception", 2011, nil, nil, "ok")
	r := e.enrich(false)
	if r.NotFound != 1 || e.fake.count("/search/movie") != 2 {
		t.Fatalf("resultaat %+v, zoekverzoeken %d", r, e.fake.count("/search/movie"))
	}
	if q := e.fake.last("/search/movie").URL.Query(); q.Has("year") {
		t.Fatalf("tweede zoekopdracht moet zonder jaar: %v", q)
	}
	if it := e.item(id); it.status != "niet_herkend" {
		t.Fatalf("item %+v", it)
	}
}

func TestNoResultIsNotRecognised(t *testing.T) {
	e := newMenv(t)
	e.fake.set("/search/movie", "", map[string]any{"results": []any{}})
	id := e.insert("film", nil, "Onbestaande Film", 2020, nil, nil, "ok")
	r := e.enrich(false)
	if r.NotFound != 1 || r.Matched != 0 {
		t.Fatalf("resultaat %+v", r)
	}
	if it := e.item(id); it.status != "niet_herkend" || it.tmdbID.Valid || it.title != "Onbestaande Film" {
		t.Fatalf("item %+v", it)
	}
	// Niet bij elke scan opnieuw proberen.
	before := e.fake.count("/")
	e.enrich(false)
	if e.fake.count("/") != before {
		t.Fatal("niet_herkend item opnieuw gezocht zonder force")
	}
	// Met force wel.
	e.setInception()
	e.db.Exec(`UPDATE items SET title = 'Inception', year = 2010 WHERE id = ?`, id)
	if r := e.enrich(true); r.Matched != 1 {
		t.Fatalf("force: %+v", r)
	}
	if it := e.item(id); it.status != "ok" || it.tmdbID.Int64 != 27205 {
		t.Fatalf("item na force %+v", it)
	}
}

func TestProblemItemsSkipped(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	e.insert("film", nil, "Inception", 2010, nil, nil, "probleem")
	if r := e.enrich(true); r.Matched != 0 || e.fake.count("/") != 0 {
		t.Fatalf("probleem-item niet overslaan: %+v", r)
	}
}

func (e *menv) setSeries() {
	e.fake.set("/search/tv", "", map[string]any{"results": []map[string]any{
		{"id": 1399, "name": "Game of Thrones", "first_air_date": "2011-04-17", "popularity": 300},
	}})
	e.fake.set("/tv/1399", "nl-NL", map[string]any{"id": 1399, "name": "Game of Thrones", "overview": "Zeven koninkrijken.",
		"first_air_date": "2011-04-17", "poster_path": "/tvposter.jpg", "backdrop_path": "/tvbackdrop.jpg"})
	e.fake.set("/tv/1399/images", "", map[string]any{"logos": []map[string]any{
		{"file_path": "/tvlogo.png", "iso_639_1": nil},
	}})
	e.fake.set("/tv/1399/season/1", "nl-NL", map[string]any{"id": 3624, "name": "Seizoen 1", "season_number": 1, "overview": "Het eerste seizoen.",
		"air_date": "2011-04-17", "poster_path": "/s1poster.jpg", "episodes": []map[string]any{
			{"id": 63056, "episode_number": 1, "name": "Winter komt eraan", "overview": "Ned Stark.", "still_path": "/still1.jpg"},
			{"id": 63057, "episode_number": 2, "name": "De koningsweg", "overview": "", "still_path": "/still2.jpg"},
		}})
	e.fake.set("/tv/1399/season/1", "en-US", map[string]any{"id": 3624, "name": "Season 1", "season_number": 1, "episodes": []map[string]any{
		{"id": 63056, "episode_number": 1, "name": "Winter Is Coming", "overview": "EN 1"},
		{"id": 63057, "episode_number": 2, "name": "The Kingsroad", "overview": "EN 2"},
	}})
}

func TestSeriesWithSeasonAndEpisodes(t *testing.T) {
	e := newMenv(t)
	e.setSeries()
	serie := e.insert("serie", nil, "Game of Thrones", 2011, nil, nil, "ok")
	season := e.insert("seizoen", serie, "Seizoen 1", nil, 1, nil, "ok")
	ep1 := e.insert("aflevering", season, "Aflevering 1", nil, 1, 1, "ok")
	ep2 := e.insert("aflevering", season, "Aflevering 2", nil, 1, 2, "probleem")
	r := e.enrich(false)
	if r.Matched != 1 || r.Failed != 0 || r.Episodes != 2 {
		t.Fatalf("resultaat %+v", r)
	}
	s := e.item(serie)
	if s.tmdbID.Int64 != 1399 || s.title != "Game of Thrones" || s.overview != "Zeven koninkrijken." || s.year.Int64 != 2011 {
		t.Fatalf("serie %+v", s)
	}
	e.image(s.poster, "/w780/tvposter.jpg")
	e.image(s.backdrop, "/original/tvbackdrop.jpg")
	e.image(s.logo, "/w500/tvlogo.png")
	if q := e.fake.last("/search/tv").URL.Query(); q.Get("query") != "Game of Thrones" || q.Get("first_air_date_year") != "2011" {
		t.Fatalf("zoekopdracht %v", q)
	}
	sz := e.item(season)
	if sz.tmdbID.Int64 != 3624 || sz.title != "Seizoen 1" || sz.overview != "Het eerste seizoen." {
		t.Fatalf("seizoen %+v", sz)
	}
	e.image(sz.poster, "/w780/s1poster.jpg")
	a1, a2 := e.item(ep1), e.item(ep2)
	if a1.tmdbID.Int64 != 63056 || a1.title != "Winter komt eraan" || a1.overview != "Ned Stark." || a1.status != "ok" {
		t.Fatalf("aflevering 1 %+v", a1)
	}
	if a2.tmdbID.Int64 != 63057 || a2.title != "De koningsweg" || a2.overview != "EN 2" || a2.status != "probleem" {
		t.Fatalf("aflevering 2 %+v", a2)
	}
	e.image(a1.still, "/w780/still1.jpg")
	e.image(a2.still, "/w780/still2.jpg")

	// Nieuwe aflevering bij een al gekoppelde serie wordt bij de volgende ronde aangevuld.
	e.fake.set("/tv/1399/season/1", "nl-NL", map[string]any{"id": 3624, "name": "Seizoen 1", "season_number": 1, "episodes": []map[string]any{
		{"id": 63056, "episode_number": 1, "name": "Winter komt eraan", "overview": "Ned Stark.", "still_path": "/still1.jpg"},
		{"id": 63057, "episode_number": 2, "name": "De koningsweg", "overview": "x", "still_path": "/still2.jpg"},
		{"id": 63058, "episode_number": 3, "name": "Lord Sneeuw", "overview": "y", "still_path": "/still3.jpg"},
	}})
	ep3 := e.insert("aflevering", season, "Aflevering 3", nil, 1, 3, "ok")
	searches := e.fake.count("/search")
	r = e.enrich(false)
	if r.Episodes != 1 || e.fake.count("/search") != searches {
		t.Fatalf("tweede ronde %+v", r)
	}
	if a3 := e.item(ep3); a3.title != "Lord Sneeuw" || a3.tmdbID.Int64 != 63058 {
		t.Fatalf("aflevering 3 %+v", a3)
	}
	// Bestaande afleveringen houden hun stills (niet opnieuw gedownload).
	if e.item(ep1).still != a1.still {
		t.Fatal("still van aflevering 1 is vervangen")
	}
}

func TestEpisodeMissingOnTMDB(t *testing.T) {
	e := newMenv(t)
	e.setSeries()
	serie := e.insert("serie", nil, "Game of Thrones", 2011, nil, nil, "ok")
	season := e.insert("seizoen", serie, "Seizoen 1", nil, 1, nil, "ok")
	ep9 := e.insert("aflevering", season, "Aflevering 9", nil, 1, 9, "ok")
	e.enrich(false)
	if it := e.item(ep9); it.status != "niet_herkend" || it.tmdbID.Valid || it.title != "Aflevering 9" {
		t.Fatalf("aflevering 9 %+v", it)
	}
	before := e.fake.count("/")
	e.enrich(false)
	if e.fake.count("/") != before {
		t.Fatal("onbekende aflevering opnieuw opgevraagd zonder force")
	}
	e.fake.set("/tv/1399/season/1", "nl-NL", map[string]any{"id": 3624, "name": "Seizoen 1", "overview": "o", "episodes": []map[string]any{
		{"id": 63064, "episode_number": 9, "name": "Baelor", "overview": "o9"},
	}})
	if r := e.enrich(true); r.Episodes != 1 {
		t.Fatalf("force: %+v", r)
	}
	if it := e.item(ep9); it.status != "ok" || it.title != "Baelor" || it.tmdbID.Int64 != 63064 || it.still != "" {
		t.Fatalf("aflevering 9 na force %+v", it)
	}
}

func TestAssignFilm(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	e.fake.set("/search/movie", "", map[string]any{"results": []any{}})
	id := e.insert("film", nil, "Inceptoin", nil, nil, nil, "ok")
	e.enrich(false)
	if e.item(id).status != "niet_herkend" {
		t.Fatal("verwacht niet_herkend")
	}
	if err := e.m.Assign(context.Background(), id, 27205); err != nil {
		t.Fatalf("Assign: %v", err)
	}
	it := e.item(id)
	if it.status != "ok" || it.tmdbID.Int64 != 27205 || it.title != "Inception" || it.year.Int64 != 2010 {
		t.Fatalf("item %+v", it)
	}
	e.image(it.poster, "/w780/poster.jpg")

	// Opnieuw koppelen vervangt de afbeeldingen en ruimt de oude op.
	oldPoster := it.poster
	if err := e.m.Assign(context.Background(), id, 27205); err != nil {
		t.Fatal(err)
	}
	if _, ok := e.store.Path(oldPoster); ok {
		t.Fatal("oude poster niet opgeruimd")
	}
	e.image(e.item(id).poster, "/w780/poster.jpg")
}

func TestAssignSeriesRefreshesEpisodes(t *testing.T) {
	e := newMenv(t)
	e.setSeries()
	serie := e.insert("serie", nil, "GoT", nil, nil, nil, "niet_herkend")
	season := e.insert("seizoen", serie, "Seizoen 1", nil, 1, nil, "ok")
	ep1 := e.insert("aflevering", season, "Aflevering 1", nil, 1, 1, "ok")
	if err := e.m.Assign(context.Background(), serie, 1399); err != nil {
		t.Fatalf("Assign: %v", err)
	}
	if s := e.item(serie); s.status != "ok" || s.tmdbID.Int64 != 1399 || s.title != "Game of Thrones" {
		t.Fatalf("serie %+v", s)
	}
	if a := e.item(ep1); a.title != "Winter komt eraan" || a.still == "" {
		t.Fatalf("aflevering %+v", a)
	}
}

func TestAssignErrors(t *testing.T) {
	e := newMenv(t)
	e.setSeries()
	serie := e.insert("serie", nil, "GoT", nil, nil, nil, "ok")
	season := e.insert("seizoen", serie, "Seizoen 1", nil, 1, nil, "ok")
	if err := e.m.Assign(context.Background(), season, 1); err == nil {
		t.Fatal("seizoen koppelen moet fout geven")
	}
	if err := e.m.Assign(context.Background(), 12345, 1); err == nil {
		t.Fatal("onbekend item moet fout geven")
	}
	film := e.insert("film", nil, "X", nil, nil, nil, "niet_herkend")
	if err := e.m.Assign(context.Background(), film, 404); err == nil {
		t.Fatal("onbekend TMDB-id moet fout geven")
	}
	if it := e.item(film); it.status != "niet_herkend" || it.tmdbID.Valid {
		t.Fatalf("item gewijzigd na mislukte koppeling: %+v", it)
	}
}

func TestEnrichWithoutKey(t *testing.T) {
	e := newMenv(t)
	e.m = NewMatcher(e.db, New(func() string { return "" }, e.fake.srv.URL, e.img.srv.URL), e.store)
	e.insert("film", nil, "Inception", 2010, nil, nil, "ok")
	if _, err := e.m.EnrichPending(context.Background(), false); err == nil {
		t.Fatal("verwacht fout zonder sleutel")
	}
}

func TestImageSizesRequested(t *testing.T) {
	e := newMenv(t)
	e.setInception()
	e.insert("film", nil, "Inception", 2010, nil, nil, "ok")
	e.enrich(false)
	got := e.img.requested()
	for _, want := range []string{"/w780/poster.jpg", "/original/backdrop.jpg", "/w500/logo-nl.png"} {
		if !slices.Contains(got, want) {
			t.Errorf("%s niet opgevraagd: %v", want, got)
		}
	}
}
