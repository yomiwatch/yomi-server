package catalog

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/db"
	"github.com/yomiwatch/yomi-server/internal/segments"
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

// tick moves the catalogue's clock forward one minute.
func (s *seed) tick() { *s.clock = s.clock.Add(time.Minute) }

func newSeed(t *testing.T) (*Catalog, *seed) {
	t.Helper()
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	r, err := d.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', '/media/movies')`)
	if err != nil {
		t.Fatal(err)
	}
	lib, _ := r.LastInsertId()
	if _, err := d.Exec(`INSERT INTO household_libraries(household_id, library_id) SELECT id, ? FROM households`, lib); err != nil {
		t.Fatal(err)
	}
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
	if kind == "movie" || kind == "series" {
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

func (s *seed) movie(title string) int64 {
	id := s.item("movie", 0, title, nil, nil)
	s.file(id, "/media/movies/"+title+".mkv", probeH264, "")
	return id
}

// series creates a series with season 1 and n episodes.
func (s *seed) series(title string, n int) (series int64, eps []int64) {
	series = s.item("series", 0, title, nil, nil)
	season := s.item("season", series, "Season 1", 1, nil)
	for i := 1; i <= n; i++ {
		ep := s.item("episode", season, title+" ep", 1, i)
		s.file(ep, "/media/series/"+title+"/"+string(rune('a'+i))+".mkv", probeH264, "")
		eps = append(eps, ep)
	}
	return series, eps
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
	f := s.movie("Alpha")

	if err := c.SaveProgress(ctx, pid, f, 600, 6000); err != nil {
		t.Fatal(err)
	}
	h, err := c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(h.ContinueWatching); len(got) != 1 || got[0] != f {
		t.Fatalf("continueWatching = %v, want [%d]", got, f)
	}
	if p := h.ContinueWatching[0].Progress; p == nil || p.PositionS != 600 || p.Watched {
		t.Fatalf("progress = %+v", p)
	}

	if err := c.SaveProgress(ctx, pid, f, 5400, 6000); err != nil { // 90 %
		t.Fatal(err)
	}
	h, _ = c.Home(ctx, pid)
	if len(h.ContinueWatching) != 0 {
		t.Fatalf("watched item still in continueWatching: %v", ids(h.ContinueWatching))
	}
	d, err := c.Detail(ctx, pid, f)
	if err != nil {
		t.Fatal(err)
	}
	if d.Progress == nil || !d.Progress.Watched {
		t.Fatalf("not marked as watched: %+v", d.Progress)
	}
	// Another profile sees nothing.
	other := s.profile("Bob")
	h, _ = c.Home(ctx, other)
	if len(h.ContinueWatching) != 0 {
		t.Fatal("progress leaks to another profile")
	}
}

func TestSaveProgressValidates(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	series, _ := s.series("Show", 1)
	if err := c.SaveProgress(ctx, pid, series, 10, 100); !errors.Is(err, ErrNotPlayable) {
		t.Fatalf("series: err = %v", err)
	}
	if err := c.SaveProgress(ctx, pid, 9999, 10, 100); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: err = %v", err)
	}
	f := s.movie("Alpha")
	if err := c.SaveProgress(ctx, pid, f, 10, 0); !errors.Is(err, ErrInvalidProgress) {
		t.Fatalf("duration 0: err = %v", err)
	}
}

func TestHomeEpisodeShowsSeries(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	series, eps := s.series("Show", 3)
	if err := c.SaveProgress(ctx, pid, eps[1], 100, 2000); err != nil {
		t.Fatal(err)
	}
	h, err := c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.ContinueWatching) != 1 {
		t.Fatalf("continueWatching = %v", ids(h.ContinueWatching))
	}
	it := h.ContinueWatching[0]
	if it.ID != eps[1] || it.SeriesID != series || it.SeriesTitle != "Show" || it.Season == nil || *it.Season != 1 || *it.Episode != 2 {
		t.Fatalf("episode = %+v", it)
	}
	if it.Images.Logo != "/api/v1/images/lShow" {
		t.Fatalf("expected the series logo, got %q", it.Images.Logo)
	}
	// recentlyAdded holds movies and series, no episodes.
	for _, r := range h.RecentlyAdded {
		if r.Kind != "movie" && r.Kind != "series" {
			t.Fatalf("recent contains %s", r.Kind)
		}
	}
}

func TestDetailSeriesNextEpisode(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	series, eps := s.series("Show", 3)

	d, err := c.Detail(ctx, pid, series)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Seasons) != 1 || d.Seasons[0].EpisodeCount != 3 {
		t.Fatalf("seasons = %+v", d.Seasons)
	}
	if d.NextEpisode == nil || d.NextEpisode.ID != eps[0] {
		t.Fatalf("next without progress = %+v, want %d", d.NextEpisode, eps[0])
	}
	c.SaveProgress(ctx, pid, eps[0], 1900, 2000) // watched
	d, _ = c.Detail(ctx, pid, series)
	if d.NextEpisode == nil || d.NextEpisode.ID != eps[1] {
		t.Fatalf("next after watched = %+v, want %d", d.NextEpisode, eps[1])
	}
	if d.Seasons[0].WatchedCount != 1 {
		t.Fatalf("watchedCount = %d", d.Seasons[0].WatchedCount)
	}

	season, err := c.Detail(ctx, pid, d.Seasons[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(season.Episodes); len(got) != 3 || got[0] != eps[0] || got[2] != eps[2] {
		t.Fatalf("episodes = %v", got)
	}

	ep, err := c.Detail(ctx, pid, eps[1])
	if err != nil {
		t.Fatal(err)
	}
	if ep.NextEpisode == nil || ep.NextEpisode.ID != eps[2] {
		t.Fatalf("next after episode 2 = %+v", ep.NextEpisode)
	}
	if ep.DurationS != 6000 || len(ep.Audio) != 1 || len(ep.Subtitles) != 2 || !ep.Subtitles[1].Image {
		t.Fatalf("tracks = %+v / %+v / %v", ep.Audio, ep.Subtitles, ep.DurationS)
	}
}

func TestListFilterSortPage(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	b := s.movie("Bravo")
	a := s.movie("Alpha")
	ch := s.movie("Charlie")
	s.series("Show", 1)
	// A movie with only a problem file is not visible.
	broken := s.item("movie", 0, "Broken", nil, nil)
	s.file(broken, "/media/movies/broken.mkv", "", "ffprobe failed")

	r, err := c.List(ctx, pid, ListQuery{Kind: "movie", Sort: "title"})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(r.Items); r.Total != 3 || len(got) != 3 || got[0] != a || got[1] != b || got[2] != ch {
		t.Fatalf("title: total=%d items=%v", r.Total, got)
	}
	r, _ = c.List(ctx, pid, ListQuery{Kind: "movie", Sort: "recent", Limit: 1, Offset: 1})
	if got := ids(r.Items); r.Total != 3 || len(got) != 1 || got[0] != a {
		t.Fatalf("recent page: %v", got)
	}
	c.SaveProgress(ctx, pid, a, 100, 100)
	r, _ = c.List(ctx, pid, ListQuery{Kind: "movie", Filter: "unwatched", Sort: "title"})
	if got := ids(r.Items); r.Total != 2 || got[0] != b {
		t.Fatalf("unwatched: %v", got)
	}
	r, _ = c.List(ctx, pid, ListQuery{Kind: "series"})
	if r.Total != 1 || r.Items[0].SeasonCount != 1 {
		t.Fatalf("series: %+v", r)
	}
	if _, err := c.List(ctx, pid, ListQuery{Kind: "episode"}); !errors.Is(err, ErrInvalidQuery) {
		t.Fatalf("invalid kind: %v", err)
	}
}

func TestSearchAndFavorites(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	a := s.movie("Alpha")
	s.movie("Bravo")
	s.movie("100%")

	r, err := c.Search(ctx, pid, "alp")
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(r); len(got) != 1 || got[0] != a {
		t.Fatalf("search: %v", got)
	}
	r, _ = c.Search(ctx, pid, "%")
	if len(r) != 1 || r[0].Title != "100%" {
		t.Fatalf("%% must search literally: %v", r)
	}

	if err := c.AddFavorite(ctx, pid, a); err != nil {
		t.Fatal(err)
	}
	if err := c.AddFavorite(ctx, pid, a); err != nil {
		t.Fatal("adding twice must be allowed:", err)
	}
	fav, _ := c.Favorites(ctx, pid)
	if len(fav) != 1 || fav[0].ID != a || !fav[0].Favorite {
		t.Fatalf("favourites: %+v", fav)
	}
	if err := c.AddFavorite(ctx, pid, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	c.RemoveFavorite(ctx, pid, a)
	fav, _ = c.Favorites(ctx, pid)
	if len(fav) != 0 {
		t.Fatal("not removed")
	}
}

func TestPlayableFileChoosesWidestGoodFile(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	f := s.item("movie", 0, "Multi", nil, nil)
	s.file(f, "/m/hd.mkv", probeH264, "")
	uhd := s.file(f, "/m/uhd.mkv", probe4K, "")
	s.file(f, "/m/broken.mkv", "", "broken")

	pf, err := c.PlayableFile(ctx, f)
	if err != nil {
		t.Fatal(err)
	}
	if pf.ID != uhd || pf.Problem != "" || pf.Info.Video.Width != 3840 {
		t.Fatalf("chosen = %+v", pf)
	}

	only := s.item("movie", 0, "Broken", nil, nil)
	s.file(only, "/m/k2.mkv", "", "ffprobe failed")
	pf, err = c.PlayableFile(ctx, only)
	if err != nil {
		t.Fatal(err)
	}
	if pf.Problem == "" {
		t.Fatal("problem file must come back with its problem")
	}
	if _, err := c.PlayableFile(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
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
	movie := s.movie("Movie")
	_, eps := s.series("Show", 3)

	// Two episodes half watched: one entry, the most recently touched.
	s.progress(c, pid, eps[0], 100, 2000)
	s.progress(c, pid, movie, 100, 6000)
	s.progress(c, pid, eps[1], 100, 2000)
	h, err := c.Home(ctx, pid)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(h.ContinueWatching); len(got) != 2 || got[0] != eps[1] || got[1] != movie {
		t.Fatalf("continueWatching = %v, want [%d %d]", got, eps[1], movie)
	}

	// E1 and E2 watched, E3 not: the series stays with E3.
	s.progress(c, pid, eps[0], 1950, 2000)
	s.progress(c, pid, eps[1], 1950, 2000)
	h, _ = c.Home(ctx, pid)
	if got := ids(h.ContinueWatching); len(got) != 2 || got[0] != eps[2] {
		t.Fatalf("after E1+E2 watched = %v, want E3 (%d) first", got, eps[2])
	}

	// Everything watched: no entry for the series.
	s.progress(c, pid, eps[2], 1950, 2000)
	h, _ = c.Home(ctx, pid)
	if got := ids(h.ContinueWatching); len(got) != 1 || got[0] != movie {
		t.Fatalf("everything watched = %v, want only the movie", got)
	}
}

func TestUpNextSkipsSeasonZero(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	series, eps := s.series("Show", 1)
	sp := s.item("season", series, "Specials", 0, nil)
	special := s.item("episode", sp, "Special", 0, 1)
	s.file(special, "/media/series/special.mkv", probeH264, "")

	d, _ := c.Detail(ctx, pid, series)
	if d.NextEpisode == nil || d.NextEpisode.ID != eps[0] {
		t.Fatalf("next = %+v, want S1E1", d.NextEpisode)
	}
	s.progress(c, pid, eps[0], 1950, 2000)
	d, _ = c.Detail(ctx, pid, series)
	if d.NextEpisode != nil {
		t.Fatalf("expected no next after the last episode, got %+v", d.NextEpisode)
	}
	h, _ := c.Home(ctx, pid)
	if len(h.ContinueWatching) != 0 {
		t.Fatalf("special must not be next in continueWatching: %v", ids(h.ContinueWatching))
	}

	// A series with only season 0 (unrecognised files): those do count.
	only := s.item("series", 0, "Loose", nil, nil)
	s0 := s.item("season", only, "Season 0", 0, nil)
	p1 := s.item("episode", s0, "loose1", 0, 0)
	s.file(p1, "/media/series/loose1.mkv", probeH264, "")
	d, _ = c.Detail(ctx, pid, only)
	if d.NextEpisode == nil || d.NextEpisode.ID != p1 {
		t.Fatalf("only season 0: next = %+v", d.NextEpisode)
	}
}

func TestSeriesWithoutPlayableEpisodesHidden(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	broken := s.item("series", 0, "Broken", nil, nil)
	bs := s.item("season", broken, "Season 1", 1, nil)
	be := s.item("episode", bs, "broken ep", 1, 1)
	s.file(be, "/media/series/broken.mkv", "", "ffprobe failed")

	good, _ := s.series("Good", 2)
	gs := s.item("season", good, "Season 2", 2, nil)
	ge := s.item("episode", gs, "good broken", 2, 1)
	s.file(ge, "/media/series/good-broken.mkv", "", "broken")

	r, err := c.List(ctx, pid, ListQuery{Kind: "series"})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(r.Items); r.Total != 1 || len(got) != 1 || got[0] != good {
		t.Fatalf("series = total %d %v, want only %d", r.Total, got, good)
	}
	if r.Items[0].EpisodeCount != 2 || r.Items[0].SeasonCount != 1 {
		t.Fatalf("counts = %d episodes, %d seasons; want 2 and 1", r.Items[0].EpisodeCount, r.Items[0].SeasonCount)
	}
	d, _ := c.Detail(ctx, pid, good)
	if len(d.Seasons) != 1 {
		t.Fatalf("season without playable episodes visible: %v", ids(d.Seasons))
	}
	h, _ := c.Home(ctx, pid)
	for _, it := range h.RecentlyAdded {
		if it.ID == broken {
			t.Fatal("broken series in recently added")
		}
	}
}

func TestDetailVideoAndRating(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	m := s.item("movie", 0, "Big", nil, nil)
	s.file(m, "/media/movies/Big.mkv", probe4K, "")
	s.rate(m, 12)
	d, err := c.Detail(ctx, pid, m)
	if err != nil {
		t.Fatal(err)
	}
	if d.Video == nil || d.Video.Width != 3840 || d.Video.Height != 2160 {
		t.Fatalf("video = %+v", d.Video)
	}
	if d.Rating == nil || *d.Rating != 12 {
		t.Fatalf("rating = %v", d.Rating)
	}

	series, eps := s.series("Show", 2)
	s.rate(series, 16)
	d, err = c.Detail(ctx, pid, series)
	if err != nil {
		t.Fatal(err)
	}
	if d.Video == nil || d.Video.Height != 1080 || d.Rating == nil || *d.Rating != 16 {
		t.Fatalf("series video %+v, rating %v", d.Video, d.Rating)
	}
	ep, err := c.Detail(ctx, pid, eps[0])
	if err != nil {
		t.Fatal(err)
	}
	if ep.Rating == nil || *ep.Rating != 16 {
		t.Fatalf("episode rating = %v, want the series'", ep.Rating)
	}

	plain := s.movie("Plain")
	if d, _ := c.Detail(ctx, pid, plain); d.Rating != nil {
		t.Fatalf("unrated movie rating = %v", *d.Rating)
	}
}

func TestItemFiles(t *testing.T) {
	c, s := newSeed(t)
	m := s.item("movie", 0, "Two", nil, nil)
	good := s.file(m, "/m/good.mkv", probeH264, "")
	bad := s.file(m, "/m/bad.mkv", "", "ffprobe failed")
	if _, err := s.d.Exec(`UPDATE files SET size = 1234 WHERE id = ?`, good); err != nil {
		t.Fatal(err)
	}
	files, err := c.ItemFiles(t.Context(), m)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].ID != good || files[1].ID != bad {
		t.Fatalf("files = %+v", files)
	}
	if files[0].Size != 1234 || files[0].Problem != "" || files[0].Info.Video.Width != 1920 || files[0].Path != "/m/good.mkv" {
		t.Fatalf("good = %+v", files[0])
	}
	if files[1].Problem != "ffprobe failed" || files[1].Info.Video.Width != 0 {
		t.Fatalf("bad = %+v", files[1])
	}
	if none, err := c.ItemFiles(t.Context(), 9999); err != nil || len(none) != 0 {
		t.Fatalf("unknown = %v, %v", none, err)
	}
}

func TestPickPlayable(t *testing.T) {
	good := func(id int64, w int) File {
		f := File{ID: id}
		f.Info.Video.Width = w
		return f
	}
	bad := func(id int64) File { return File{ID: id, Problem: "broken"} }
	for _, tc := range []struct {
		name  string
		files []File
		want  int64
		ok    bool
	}{
		{"widest good", []File{good(1, 1920), good(2, 3840)}, 2, true},
		{"good beats bad", []File{bad(1), good(2, 1280)}, 2, true},
		{"first bad", []File{bad(1), bad(2)}, 1, true},
		{"none", nil, 0, false},
	} {
		f, ok := PickPlayable(tc.files)
		if ok != tc.ok || f.ID != tc.want {
			t.Errorf("%s: got %d, %v", tc.name, f.ID, ok)
		}
	}
}

func TestFilesOf(t *testing.T) {
	c, s := newSeed(t)
	a := s.item("movie", 0, "A", nil, nil)
	b := s.item("movie", 0, "B", nil, nil)
	none := s.item("movie", 0, "C", nil, nil)
	a1 := s.file(a, "/m/a1.mkv", probeH264, "")
	a2 := s.file(a, "/m/a2.mkv", probe4K, "")
	s.file(b, "/m/b.mkv", "", "broken")
	got, err := c.FilesOf(t.Context(), []int64{a, b, none})
	if err != nil {
		t.Fatal(err)
	}
	if len(got[a]) != 2 || got[a][0].ID != a1 || got[a][1].ID != a2 || got[a][1].Info.Video.Width != 3840 ||
		len(got[b]) != 1 || got[b][0].Problem == "" || len(got[none]) != 0 {
		t.Fatalf("got %+v", got)
	}
	if m, err := c.FilesOf(t.Context(), nil); err != nil || len(m) != 0 {
		t.Fatalf("empty: %v %v", m, err)
	}
}

func (s *seed) segment(file int64, source, kind string, start float64, end *float64, certain int) {
	s.t.Helper()
	if _, err := s.d.Exec(`INSERT INTO segments(file_id, source, kind, start_s, end_s, certain) VALUES(?, ?, ?, ?, ?, ?)`,
		file, source, kind, start, end, certain); err != nil {
		s.t.Fatal(err)
	}
}

func chaptersOnly(context.Context) []segments.Source {
	return []segments.Source{{ID: segments.SourceChapters, Enabled: true}}
}

var probe4000 = strings.Replace(probeH264, `"duration":"6000.0"`, `"duration":"4000.0"`, 1)

func TestDetailSegments(t *testing.T) {
	c, s := newSeed(t)
	c.SetSegmentSources(chaptersOnly)
	ctx := t.Context()
	pid := s.profile("Anna")
	series, eps := s.series("Show", 1)
	var f int64
	if err := s.d.QueryRow(`SELECT id FROM files WHERE item_id = ?`, eps[0]).Scan(&f); err != nil {
		t.Fatal(err)
	}
	end := 90.0
	s.segment(f, "chapters", "intro", 10, &end, 0)
	s.segment(f, "chapters", "credits", 3500, nil, 1)

	d, err := c.Detail(ctx, pid, eps[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Segments) != 2 || d.Segments[0].Kind != "intro" || d.Segments[0].Auto ||
		d.Segments[1].Kind != "credits" || !d.Segments[1].Auto || d.Segments[1].EndS != nil {
		t.Fatalf("segments = %+v", d.Segments)
	}
	if d, err = c.Detail(ctx, pid, series); err != nil || len(d.Segments) != 0 {
		t.Fatalf("series segments = %+v, %v", d.Segments, err)
	}
	c.SetSegmentSources(nil)
	if d, _ = c.Detail(ctx, pid, eps[0]); len(d.Segments) != 0 {
		t.Fatalf("no sources: %+v", d.Segments)
	}
}

func TestSaveProgressWatchedAtCertainCredits(t *testing.T) {
	c, s := newSeed(t)
	c.SetSegmentSources(chaptersOnly)
	ctx := t.Context()
	pid := s.profile("Anna")
	certain := s.item("movie", 0, "Certain", nil, nil)
	s.segment(s.file(certain, "/m/a.mkv", probe4000, ""), "chapters", "credits", 3500, nil, 1)
	unsure := s.item("movie", 0, "Unsure", nil, nil)
	s.segment(s.file(unsure, "/m/b.mkv", probe4000, ""), "chapters", "credits", 3500, nil, 0)
	// Certain credits before 80 % of the duration are not the end credits
	// (as the players' Next card has it).
	early := s.item("movie", 0, "Early", nil, nil)
	s.segment(s.file(early, "/m/c.mkv", probe4000, ""), "chapters", "credits", 3100, nil, 1)

	for _, tc := range []struct {
		id      int64
		pos     float64
		watched bool
	}{{certain, 3490, false}, {certain, 3510, true}, {unsure, 3510, false}, {unsure, 3600, true}, {early, 3150, false}, {early, 3600, true}} {
		if err := c.SaveProgress(ctx, pid, tc.id, tc.pos, 4000); err != nil {
			t.Fatal(err)
		}
		d, err := c.Detail(ctx, pid, tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if got := d.Progress != nil && d.Progress.Watched; got != tc.watched {
			t.Fatalf("item %d at %v: watched = %v, want %v", tc.id, tc.pos, got, tc.watched)
		}
	}
}
