package catalog

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/flowan/yomi-server/internal/db"
)

const probeH264 = `{"format":{"format_name":"matroska,webm","duration":"6000.0","bit_rate":"5000000"},
"streams":[{"index":0,"codec_type":"video","codec_name":"h264","profile":"High","width":1920,"height":1080,"bits_per_raw_sample":"8","r_frame_rate":"24/1"},
{"index":1,"codec_type":"audio","codec_name":"aac","channels":2,"tags":{"language":"nld"},"disposition":{"default":1}},
{"index":2,"codec_type":"subtitle","codec_name":"subrip","tags":{"language":"nld"}},
{"index":3,"codec_type":"subtitle","codec_name":"hdmv_pgs_subtitle","tags":{"language":"eng"}}]}`

const probe4K = `{"format":{"format_name":"matroska,webm","duration":"6000.0"},
"streams":[{"index":0,"codec_type":"video","codec_name":"hevc","profile":"Main 10","width":3840,"height":2160,"r_frame_rate":"24/1"},
{"index":1,"codec_type":"audio","codec_name":"eac3","channels":6}]}`

type seed struct {
	t     *testing.T
	d     *sql.DB
	lib   int64
	now   int64
	clock *time.Time
}

// tick zet de klok van de catalogus een minuut verder.
func (s *seed) tick() { *s.clock = s.clock.Add(time.Minute) }

func newSeed(t *testing.T) (*Catalog, *seed) {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	r, err := d.Exec(`INSERT INTO libraries(kind, path) VALUES('films', '/media/films')`)
	if err != nil {
		t.Fatal(err)
	}
	lib, _ := r.LastInsertId()
	clock := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	return New(d, func() time.Time { return clock }), &seed{t: t, d: d, lib: lib, now: 1000, clock: &clock}
}

func (s *seed) item(kind string, parent int64, title string, season, episode any) int64 {
	s.t.Helper()
	s.now++
	var p any
	if parent != 0 {
		p = parent
	}
	poster, logo := "", ""
	if kind == "film" || kind == "serie" {
		poster, logo = "p"+title, "l"+title
	}
	r, err := s.d.Exec(`INSERT INTO items(kind, parent_id, library_id, title, sort_title, season, episode, added_at, poster, logo)
		VALUES(?, ?, ?, ?, lower(?), ?, ?, ?, ?, ?)`, kind, p, s.lib, title, title, season, episode, s.now, poster, logo)
	if err != nil {
		s.t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

func (s *seed) file(item int64, path, probe, problem string) int64 {
	s.t.Helper()
	r, err := s.d.Exec(`INSERT INTO files(item_id, path, probe_json, problem) VALUES(?, ?, ?, ?)`, item, path, probe, problem)
	if err != nil {
		s.t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

func (s *seed) profile(name string) int64 {
	s.t.Helper()
	r, err := s.d.Exec(`INSERT INTO profiles(name) VALUES(?)`, name)
	if err != nil {
		s.t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

func (s *seed) film(title string) int64 {
	id := s.item("film", 0, title, nil, nil)
	s.file(id, "/media/films/"+title+".mkv", probeH264, "")
	return id
}

// series maakt een serie met seizoen 1 en n afleveringen.
func (s *seed) series(title string, n int) (serie int64, eps []int64) {
	serie = s.item("serie", 0, title, nil, nil)
	season := s.item("seizoen", serie, "Seizoen 1", 1, nil)
	for i := 1; i <= n; i++ {
		ep := s.item("aflevering", season, title+" ep", 1, i)
		s.file(ep, "/media/series/"+title+"/"+string(rune('a'+i))+".mkv", probeH264, "")
		eps = append(eps, ep)
	}
	return serie, eps
}

func ids(items []Item) []int64 {
	var out []int64
	for _, it := range items {
		out = append(out, it.ID)
	}
	return out
}

func TestProgressWatchedLeavesContinueWatching(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	f := s.film("Alpha")

	if err := c.SaveProgress(ctx, pid, f, 600, 6000); err != nil {
		t.Fatal(err)
	}
	h, err := c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(h.VerderKijken); len(got) != 1 || got[0] != f {
		t.Fatalf("verderKijken = %v, wil [%d]", got, f)
	}
	if p := h.VerderKijken[0].Progress; p == nil || p.PositionS != 600 || p.Watched {
		t.Fatalf("voortgang = %+v", p)
	}

	if err := c.SaveProgress(ctx, pid, f, 5400, 6000); err != nil { // 90 %
		t.Fatal(err)
	}
	h, _ = c.Home(ctx, pid)
	if len(h.VerderKijken) != 0 {
		t.Fatalf("gezien item staat nog in verderKijken: %v", ids(h.VerderKijken))
	}
	d, err := c.Detail(ctx, pid, f)
	if err != nil {
		t.Fatal(err)
	}
	if d.Progress == nil || !d.Progress.Watched {
		t.Fatalf("niet als gezien gemarkeerd: %+v", d.Progress)
	}
	// Een ander profiel ziet niets.
	other := s.profile("Bob")
	h, _ = c.Home(ctx, other)
	if len(h.VerderKijken) != 0 {
		t.Fatal("voortgang lekt naar ander profiel")
	}
}

func TestSaveProgressValidates(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	serie, _ := s.series("Show", 1)
	if err := c.SaveProgress(ctx, pid, serie, 10, 100); !errors.Is(err, ErrNotPlayable) {
		t.Fatalf("serie: err = %v", err)
	}
	if err := c.SaveProgress(ctx, pid, 9999, 10, 100); !errors.Is(err, ErrNotFound) {
		t.Fatalf("onbekend: err = %v", err)
	}
	f := s.film("Alpha")
	if err := c.SaveProgress(ctx, pid, f, 10, 0); !errors.Is(err, ErrInvalidProgress) {
		t.Fatalf("duur 0: err = %v", err)
	}
}

func TestHomeEpisodeShowsSeries(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	serie, eps := s.series("Show", 3)
	if err := c.SaveProgress(ctx, pid, eps[1], 100, 2000); err != nil {
		t.Fatal(err)
	}
	h, err := c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.VerderKijken) != 1 {
		t.Fatalf("verderKijken = %v", ids(h.VerderKijken))
	}
	it := h.VerderKijken[0]
	if it.ID != eps[1] || it.SeriesID != serie || it.SeriesTitle != "Show" || it.Season == nil || *it.Season != 1 || *it.Episode != 2 {
		t.Fatalf("aflevering = %+v", it)
	}
	if it.Images.Logo != "/api/v1/images/lShow" {
		t.Fatalf("logo van serie verwacht, kreeg %q", it.Images.Logo)
	}
	// recentToegevoegd bevat films en series, geen afleveringen.
	for _, r := range h.RecentToegevoegd {
		if r.Kind != "film" && r.Kind != "serie" {
			t.Fatalf("recent bevat %s", r.Kind)
		}
	}
}

func TestDetailSeriesNextEpisode(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	serie, eps := s.series("Show", 3)

	d, err := c.Detail(ctx, pid, serie)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Seasons) != 1 || d.Seasons[0].EpisodeCount != 3 {
		t.Fatalf("seizoenen = %+v", d.Seasons)
	}
	if d.NextEpisode == nil || d.NextEpisode.ID != eps[0] {
		t.Fatalf("volgende zonder voortgang = %+v, wil %d", d.NextEpisode, eps[0])
	}
	c.SaveProgress(ctx, pid, eps[0], 1900, 2000) // gezien
	d, _ = c.Detail(ctx, pid, serie)
	if d.NextEpisode == nil || d.NextEpisode.ID != eps[1] {
		t.Fatalf("volgende na gezien = %+v, wil %d", d.NextEpisode, eps[1])
	}
	if d.Seasons[0].WatchedCount != 1 {
		t.Fatalf("watchedCount = %d", d.Seasons[0].WatchedCount)
	}

	season, err := c.Detail(ctx, pid, d.Seasons[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(season.Episodes); len(got) != 3 || got[0] != eps[0] || got[2] != eps[2] {
		t.Fatalf("afleveringen = %v", got)
	}

	ep, err := c.Detail(ctx, pid, eps[1])
	if err != nil {
		t.Fatal(err)
	}
	if ep.NextEpisode == nil || ep.NextEpisode.ID != eps[2] {
		t.Fatalf("volgende na aflevering 2 = %+v", ep.NextEpisode)
	}
	if ep.DurationS != 6000 || len(ep.Audio) != 1 || len(ep.Subtitles) != 2 || !ep.Subtitles[1].Image {
		t.Fatalf("sporen = %+v / %+v / %v", ep.Audio, ep.Subtitles, ep.DurationS)
	}
}

func TestListFilterSortPage(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	b := s.film("Bravo")
	a := s.film("Alpha")
	ch := s.film("Charlie")
	s.series("Show", 1)
	// Film met alleen een probleembestand is niet zichtbaar.
	broken := s.item("film", 0, "Kapot", nil, nil)
	s.file(broken, "/media/films/kapot.mkv", "", "ffprobe faalde")

	r, err := c.List(ctx, pid, ListQuery{Kind: "film", Sort: "titel"})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(r.Items); r.Total != 3 || len(got) != 3 || got[0] != a || got[1] != b || got[2] != ch {
		t.Fatalf("titel: total=%d items=%v", r.Total, got)
	}
	r, _ = c.List(ctx, pid, ListQuery{Kind: "film", Sort: "recent", Limit: 1, Offset: 1})
	if got := ids(r.Items); r.Total != 3 || len(got) != 1 || got[0] != a {
		t.Fatalf("recent pagina: %v", got)
	}
	c.SaveProgress(ctx, pid, a, 100, 100)
	r, _ = c.List(ctx, pid, ListQuery{Kind: "film", Filter: "nietGezien", Sort: "titel"})
	if got := ids(r.Items); r.Total != 2 || got[0] != b {
		t.Fatalf("nietGezien: %v", got)
	}
	r, _ = c.List(ctx, pid, ListQuery{Kind: "serie"})
	if r.Total != 1 || r.Items[0].SeasonCount != 1 {
		t.Fatalf("series: %+v", r)
	}
	if _, err := c.List(ctx, pid, ListQuery{Kind: "aflevering"}); !errors.Is(err, ErrInvalidQuery) {
		t.Fatalf("ongeldige soort: %v", err)
	}
}

func TestSearchAndFavorites(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	a := s.film("Alpha")
	s.film("Bravo")
	s.film("100%")

	r, err := c.Search(ctx, pid, "alp")
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(r); len(got) != 1 || got[0] != a {
		t.Fatalf("zoeken: %v", got)
	}
	r, _ = c.Search(ctx, pid, "%")
	if len(r) != 1 || r[0].Title != "100%" {
		t.Fatalf("%% moet letterlijk zoeken: %v", r)
	}

	if err := c.AddFavorite(ctx, pid, a); err != nil {
		t.Fatal(err)
	}
	if err := c.AddFavorite(ctx, pid, a); err != nil {
		t.Fatal("dubbel toevoegen moet mogen:", err)
	}
	fav, _ := c.Favorites(ctx, pid)
	if len(fav) != 1 || fav[0].ID != a || !fav[0].Favorite {
		t.Fatalf("favorieten: %+v", fav)
	}
	if err := c.AddFavorite(ctx, pid, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("onbekend: %v", err)
	}
	c.RemoveFavorite(ctx, pid, a)
	fav, _ = c.Favorites(ctx, pid)
	if len(fav) != 0 {
		t.Fatal("niet verwijderd")
	}
}

func TestPlayableFileChoosesWidestGoodFile(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	f := s.item("film", 0, "Multi", nil, nil)
	s.file(f, "/m/hd.mkv", probeH264, "")
	uhd := s.file(f, "/m/uhd.mkv", probe4K, "")
	s.file(f, "/m/kapot.mkv", "", "kapot")

	pf, err := c.PlayableFile(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	if pf.ID != uhd || pf.Problem != "" || pf.Info.Video.Width != 3840 {
		t.Fatalf("gekozen = %+v", pf)
	}

	only := s.item("film", 0, "Kapot", nil, nil)
	s.file(only, "/m/k2.mkv", "", "ffprobe faalde")
	pf, err = c.PlayableFile(ctx, only)
	if err != nil {
		t.Fatal(err)
	}
	if pf.Problem == "" {
		t.Fatal("probleembestand moet met probleem terugkomen")
	}
	if _, err := c.PlayableFile(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("onbekend: %v", err)
	}
}

func (s *seed) progress(c *Catalog, pid, item int64, pos, dur float64) {
	s.t.Helper()
	s.tick()
	if err := c.SaveProgress(s.t.Context(), pid, item, pos, dur); err != nil {
		s.t.Fatal(err)
	}
}

func TestHomeOneEntryPerSeries(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	film := s.film("Film")
	_, eps := s.series("Show", 3)

	// Twee afleveringen half gekeken: één regel, de laatst aangeraakte.
	s.progress(c, pid, eps[0], 100, 2000)
	s.progress(c, pid, film, 100, 6000)
	s.progress(c, pid, eps[1], 100, 2000)
	h, err := c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(h.VerderKijken); len(got) != 2 || got[0] != eps[1] || got[1] != film {
		t.Fatalf("verderKijken = %v, wil [%d %d]", got, eps[1], film)
	}

	// E1 en E2 gezien, E3 niet: de serie blijft staan met E3.
	s.progress(c, pid, eps[0], 1950, 2000)
	s.progress(c, pid, eps[1], 1950, 2000)
	h, _ = c.Home(ctx, pid)
	if got := ids(h.VerderKijken); len(got) != 2 || got[0] != eps[2] {
		t.Fatalf("na E1+E2 gezien = %v, wil E3 (%d) vooraan", got, eps[2])
	}

	// Alles gezien: geen regel voor de serie.
	s.progress(c, pid, eps[2], 1950, 2000)
	h, _ = c.Home(ctx, pid)
	if got := ids(h.VerderKijken); len(got) != 1 || got[0] != film {
		t.Fatalf("alles gezien = %v, wil alleen de film", got)
	}
}

func TestUpNextSkipsSeasonZero(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	serie, eps := s.series("Show", 1)
	sp := s.item("seizoen", serie, "Specials", 0, nil)
	special := s.item("aflevering", sp, "Special", 0, 1)
	s.file(special, "/media/series/special.mkv", probeH264, "")

	d, _ := c.Detail(ctx, pid, serie)
	if d.NextEpisode == nil || d.NextEpisode.ID != eps[0] {
		t.Fatalf("volgende = %+v, wil S1E1", d.NextEpisode)
	}
	s.progress(c, pid, eps[0], 1950, 2000)
	d, _ = c.Detail(ctx, pid, serie)
	if d.NextEpisode != nil {
		t.Fatalf("na laatste aflevering geen volgende verwacht, kreeg %+v", d.NextEpisode)
	}
	h, _ := c.Home(ctx, pid)
	if len(h.VerderKijken) != 0 {
		t.Fatalf("special mag niet als volgende in verderKijken: %v", ids(h.VerderKijken))
	}

	// Serie met alleen seizoen 0 (onherkende bestanden): die tellen wel.
	only := s.item("serie", 0, "Los", nil, nil)
	s0 := s.item("seizoen", only, "Seizoen 0", 0, nil)
	p1 := s.item("aflevering", s0, "los1", 0, 0)
	s.file(p1, "/media/series/los1.mkv", probeH264, "")
	d, _ = c.Detail(ctx, pid, only)
	if d.NextEpisode == nil || d.NextEpisode.ID != p1 {
		t.Fatalf("alleen seizoen 0: volgende = %+v", d.NextEpisode)
	}
}

func TestSeriesWithoutPlayableEpisodesHidden(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	broken := s.item("serie", 0, "Kapot", nil, nil)
	bs := s.item("seizoen", broken, "Seizoen 1", 1, nil)
	be := s.item("aflevering", bs, "kapot ep", 1, 1)
	s.file(be, "/media/series/kapot.mkv", "", "ffprobe faalde")

	good, _ := s.series("Goed", 2)
	gs := s.item("seizoen", good, "Seizoen 2", 2, nil)
	ge := s.item("aflevering", gs, "goed kapot", 2, 1)
	s.file(ge, "/media/series/goed-kapot.mkv", "", "kapot")

	r, err := c.List(ctx, pid, ListQuery{Kind: "serie"})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(r.Items); r.Total != 1 || len(got) != 1 || got[0] != good {
		t.Fatalf("series = total %d %v, wil alleen %d", r.Total, got, good)
	}
	if r.Items[0].EpisodeCount != 2 || r.Items[0].SeasonCount != 1 {
		t.Fatalf("tellingen = %d afleveringen, %d seizoenen; wil 2 en 1", r.Items[0].EpisodeCount, r.Items[0].SeasonCount)
	}
	d, _ := c.Detail(ctx, pid, good)
	if len(d.Seasons) != 1 {
		t.Fatalf("seizoen zonder afspeelbare afleveringen zichtbaar: %v", ids(d.Seasons))
	}
	h, _ := c.Home(ctx, pid)
	for _, it := range h.RecentToegevoegd {
		if it.ID == broken {
			t.Fatal("kapotte serie in recent toegevoegd")
		}
	}
}
