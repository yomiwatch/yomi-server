package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yomiwatch/yomi-server/internal/subs"
)

type browseItemResp struct {
	adminItemResp
	Poster       string `json:"poster"`
	AddedAt      int64  `json:"addedAt"`
	EpisodeCount int    `json:"episodeCount"`

	SuggestedQuery *string `json:"suggestedQuery"`
	SuggestedYear  *int    `json:"suggestedYear"`

	DurationS float64 `json:"durationS"`
	Quality   *struct {
		Width  int    `json:"width"`
		Height int    `json:"height"`
		HDR    string `json:"hdr"`
	} `json:"quality"`
	SubtitleLanguages []string `json:"subtitleLanguages"`
	SeasonCount       int      `json:"seasonCount"`

	SubtitleStatus   map[string]string `json:"subtitleStatus"`
	SubtitleCoverage map[string]struct {
		OK      int `json:"ok"`
		Pending int `json:"pending"`
		Total   int `json:"total"`
	} `json:"subtitleCoverage"`
}

type browseResp struct {
	Items  []browseItemResp `json:"items"`
	Total  int              `json:"total"`
	Counts struct {
		KindTotal    int `json:"kindTotal"`
		All          int `json:"all"`
		Unrecognized int `json:"unrecognized"`
		Unrated      int `json:"unrated"`
		NoSubs       int `json:"noSubs"`
	} `json:"counts"`
}

func (e *env) browse(query string) browseResp {
	e.t.Helper()
	w := e.adminDo("GET", "/items?"+query, nil)
	wantStatus(e.t, w, http.StatusOK)
	return decodeBody[browseResp](e.t, w)
}

func browseIDs(r browseResp) []int64 {
	ids := []int64{}
	for _, it := range r.Items {
		ids = append(ids, it.ID)
	}
	return ids
}

func wantIDs(t *testing.T, what string, r browseResp, want ...int64) {
	t.Helper()
	got := browseIDs(r)
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestBrowseMoviesSortsAndPages(t *testing.T) {
	e := newEnv(t)
	alpha, _ := e.movie("Alpha", probeH264, "")
	beta, _ := e.movie("beta", probeH264, "")
	gamma, _ := e.movie("Gamma", probeH264, "")
	zz, _ := e.movie("zz.mkv", probeH264, "")
	e.mustExec(`UPDATE items SET added_at = 1 WHERE id = ?`, alpha)
	e.mustExec(`UPDATE items SET added_at = 3 WHERE id = ?`, beta)
	e.mustExec(`UPDATE items SET added_at = 2, year = 1999 WHERE id = ?`, gamma)
	e.mustExec(`UPDATE items SET added_at = 0, status = 'unrecognized' WHERE id = ?`, zz)

	r := e.browse("kind=movie")
	if r.Total != 4 {
		t.Fatalf("total = %d", r.Total)
	}
	wantIDs(t, "recent", r, beta, gamma, alpha, zz)
	wantIDs(t, "title", e.browse("kind=movie&sort=title"), alpha, beta, gamma, zz)
	e.mustExec(`UPDATE items SET year = 1999 WHERE id = ?`, alpha)
	e.mustExec(`UPDATE items SET year = 2020 WHERE id = ?`, zz)
	// 2020 zz, then 1999 ties by sort_title (alpha, gamma), unknown year last.
	wantIDs(t, "year", e.browse("kind=movie&sort=year"), zz, alpha, gamma, beta)

	r = e.browse("kind=movie&offset=1&limit=2")
	if len(r.Items) != 2 || r.Total != 4 {
		t.Fatalf("page = %+v", r)
	}
}

func TestBrowseIncludesUnrecognizedAndPosterless(t *testing.T) {
	e := newEnv(t)
	zz, _ := e.movie("zz.mkv", probeH264, "")
	p, _ := e.movie("Poster", probeH264, "")
	e.mustExec(`UPDATE items SET status = 'unrecognized' WHERE id = ?`, zz)
	e.mustExec(`UPDATE items SET poster = 'p1' WHERE id = ?`, p)
	for _, it := range e.browse("kind=movie").Items {
		switch it.ID {
		case zz:
			if it.Status != "unrecognized" || it.Poster != "" {
				t.Fatalf("unrecognized = %+v", it)
			}
		case p:
			if it.Poster != "/api/v1/images/p1" {
				t.Fatalf("poster = %q", it.Poster)
			}
		}
	}
}

func TestBrowseSeries(t *testing.T) {
	e := newEnv(t)
	s, season1, _ := e.series("Show")
	var season2 int64
	res, err := e.db.Exec(`INSERT INTO items(kind, parent_id, library_id, title, sort_title, season, added_at)
		VALUES('season', ?, ?, 'Season 2', 'season 2', 2, 1)`, s, e.lib)
	if err != nil {
		t.Fatal(err)
	}
	season2, _ = res.LastInsertId()
	for i, p := range []int64{season1, season2} {
		if _, err := e.db.Exec(`INSERT INTO items(kind, parent_id, library_id, title, sort_title, season, episode, added_at)
			VALUES('episode', ?, ?, 'Ep', 'ep', 2, ?, ?)`, p, e.lib, i+5, 10+i*5); err != nil {
			t.Fatal(err)
		}
	}
	r := e.browse("kind=series")
	if r.Total != 1 || len(r.Items) != 1 {
		t.Fatalf("series = %+v", r)
	}
	if it := r.Items[0]; it.ID != s || it.Kind != "series" || it.EpisodeCount != 3 || it.AddedAt != 15 {
		t.Fatalf("series item = %+v", it)
	}
}

func TestBrowseSearchLiteral(t *testing.T) {
	e := newEnv(t)
	w, _ := e.movie("100% Wolf", probeH264, "")
	u, _ := e.movie("under_score", probeH264, "")
	e.movie("Plain", probeH264, "")
	b, _ := e.movie(`back\slash`, probeH264, "")
	wantIDs(t, "100%", e.browse("kind=movie&q=100%25"), w)
	wantIDs(t, "_", e.browse("kind=movie&q=_"), u)
	wantIDs(t, "WOLF", e.browse("kind=movie&q=WOLF"), w)
	wantIDs(t, "backslash", e.browse("kind=movie&q=%5C"), b)
}

func TestBrowseLibraryFilter(t *testing.T) {
	e := newEnv(t)
	a, _ := e.movie("Alpha", probeH264, "")
	res, err := e.db.Exec(`INSERT INTO libraries(kind, path) VALUES('movies', ?)`, e.media+"/other")
	if err != nil {
		t.Fatal(err)
	}
	lib2, _ := res.LastInsertId()
	res, err = e.db.Exec(`INSERT INTO items(kind, library_id, title, sort_title, added_at) VALUES('movie', ?, 'Other', 'other', 1)`, lib2)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := res.LastInsertId()
	wantIDs(t, "lib1", e.browse("kind=movie&library="+itoa(e.lib)), a)
	wantIDs(t, "lib2", e.browse("kind=movie&library="+itoa(lib2)), b)
}

func TestBrowseBadParams(t *testing.T) {
	e := newEnv(t)
	for q, code := range map[string]string{
		"kind=season":           "invalid_query",
		"kind=movie&sort=size":  "invalid_query",
		"kind=movie&limit=-1":   "invalid_paging",
		"kind=movie&offset=abc": "invalid_paging",
	} {
		w := e.adminDo("GET", "/items?"+q, nil)
		wantStatus(t, w, http.StatusBadRequest)
		if !strings.Contains(w.Body.String(), code) {
			t.Fatalf("%s: body = %s, want %s", q, w.Body, code)
		}
	}
	tx, err := e.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 250; i++ {
		if _, err := tx.Exec(`INSERT INTO items(kind, library_id, title, sort_title, added_at) VALUES('movie', ?, 'm', 'm', 1)`, e.lib); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if r := e.browse("kind=movie&limit=500"); len(r.Items) != 200 || r.Total != 250 {
		t.Fatalf("limit=500 gave %d items, total %d", len(r.Items), r.Total)
	}
}

func TestBrowseUnratedUnchanged(t *testing.T) {
	e := newEnv(t)
	id, _ := e.movie("Alpha", probeH264, "")
	w := e.adminDo("GET", "/items?unrated=true", nil)
	wantStatus(t, w, http.StatusOK)
	got := decodeBody[unratedResp](t, w)
	if got.Total != 1 || len(got.Items) != 1 || got.Items[0].ID != id || got.Items[0].Title != "Alpha" || got.Items[0].Kind != "movie" {
		t.Fatalf("unrated = %s", w.Body)
	}
}

func TestBrowseLargeLibrary(t *testing.T) {
	e := newEnv(t)
	tx, err := e.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2000; i++ {
		if _, err := tx.Exec(`INSERT INTO items(kind, library_id, title, sort_title, added_at) VALUES('movie', ?, ?, ?, ?)`,
			e.lib, fmt.Sprintf("Movie %d", i), fmt.Sprintf("movie %d", i), i); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	e.adminDo("GET", "/items?kind=movie", nil) // sets up the admin session
	start := time.Now()
	w := e.adminDo("GET", "/items?kind=movie&sort=recent&limit=60", nil)
	wantStatus(t, w, http.StatusOK)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("took %v", d)
	}
	if r := decodeBody[browseResp](t, w); len(r.Items) != 60 || r.Total != 2000 {
		t.Fatalf("got %d items, total %d", len(r.Items), r.Total)
	}
}

func readProbe(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../probe/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type detailFile struct {
	ID         int64   `json:"id"`
	Path       string  `json:"path"`
	Size       int64   `json:"size"`
	Playable   bool    `json:"playable"`
	Problem    string  `json:"problem"`
	DurationS  float64 `json:"durationS"`
	Container  string  `json:"container"`
	VideoCodec string  `json:"videoCodec"`
	Video      *struct {
		Width  int    `json:"width"`
		Height int    `json:"height"`
		HDR    string `json:"hdr"`
	} `json:"video"`
	Audio []struct {
		Codec    string `json:"codec"`
		Language string `json:"language"`
	} `json:"audio"`
	Subtitles []struct {
		Codec    string `json:"codec"`
		Language string `json:"language"`
	} `json:"subtitles"`
}

type detailResp struct {
	adminItemResp
	Overview    string       `json:"overview"`
	Poster      string       `json:"poster"`
	Backdrop    string       `json:"backdrop"`
	LibraryName string       `json:"libraryName"`
	AddedAt     int64        `json:"addedAt"`
	DurationS   float64      `json:"durationS"`
	Files       []detailFile `json:"files"`
	Seasons     []struct {
		ID       int64 `json:"id"`
		Season   int   `json:"season"`
		Episodes []struct {
			ID        int64        `json:"id"`
			Episode   *int         `json:"episode"`
			Title     string       `json:"title"`
			Still     string       `json:"still"`
			Status    string       `json:"status"`
			DurationS float64      `json:"durationS"`
			AddedAt   int64        `json:"addedAt"`
			Files     []detailFile `json:"files"`
		} `json:"episodes"`
	} `json:"seasons"`
}

func (e *env) detail(id int64) detailResp {
	e.t.Helper()
	w := e.adminDo("GET", "/items/"+itoa(id), nil)
	wantStatus(e.t, w, http.StatusOK)
	return decodeBody[detailResp](e.t, w)
}

func (e *env) addEpisode(season int64, seasonNo int, episode any, title, probe, problem string) (int64, int64) {
	e.t.Helper()
	res, err := e.db.Exec(`INSERT INTO items(kind, parent_id, library_id, title, sort_title, season, episode, added_at, still)
		VALUES('episode', ?, ?, ?, lower(?), ?, ?, 1, ?)`, season, e.lib, title, title, seasonNo, episode, "")
	if err != nil {
		e.t.Fatal(err)
	}
	ep, _ := res.LastInsertId()
	langs, width := subs.ProbeColumns(probe)
	res, err = e.db.Exec(`INSERT INTO files(item_id, path, probe_json, problem, sub_langs, video_width) VALUES(?, ?, ?, ?, ?, ?)`,
		ep, e.media+"/"+title+".mkv", probe, problem, langs, width)
	if err != nil {
		e.t.Fatal(err)
	}
	f, _ := res.LastInsertId()
	return ep, f
}

func TestAdminDetailMovie(t *testing.T) {
	e := newEnv(t)
	id, hd := e.movie("Film", readProbe(t, "h264_aac_srt.json"), "")
	res, err := e.db.Exec(`INSERT INTO files(item_id, path, probe_json, size) VALUES(?, ?, ?, 5000)`,
		id, e.media+"/movies/Film-4k.mkv", readProbe(t, "hevc_hdr10_truehd_pgs.json"))
	if err != nil {
		t.Fatal(err)
	}
	uhd, _ := res.LastInsertId()
	e.mustExec(`UPDATE items SET overview = 'A film.', poster = 'pp', backdrop = 'bb', year = 2001, rating = 12 WHERE id = ?`, id)

	d := e.detail(id)
	if d.ID != id || d.Kind != "movie" || d.Year != 2001 || d.Title != "Film" || d.Path == "" {
		t.Fatalf("header = %+v", d.adminItemResp)
	}
	if d.Overview != "A film." || d.Poster != "/api/v1/images/pp" || d.Backdrop != "/api/v1/images/bb" {
		t.Fatalf("texts = %+v", d)
	}
	if len(d.Files) != 2 || d.Files[0].ID != hd || d.Files[1].ID != uhd || len(d.Seasons) != 0 {
		t.Fatalf("files = %+v", d.Files)
	}
	if d.Files[0].Playable || !d.Files[1].Playable {
		t.Fatalf("playable = %v, %v", d.Files[0].Playable, d.Files[1].Playable)
	}
	f := d.Files[1]
	if f.Size != 5000 || f.Video == nil || f.Video.HDR != "hdr10" || f.Video.Width != 3840 || f.DurationS <= 0 {
		t.Fatalf("uhd = %+v", f)
	}
	if len(f.Audio) != 3 || f.Audio[0].Codec != "truehd" || len(f.Subtitles) != 1 || f.Subtitles[0].Codec != "hdmv_pgs_subtitle" {
		t.Fatalf("tracks = %+v %+v", f.Audio, f.Subtitles)
	}
	if hd := d.Files[0]; hd.Video == nil || hd.Video.Height != 1080 || hd.Video.HDR != "" {
		t.Fatalf("hd = %+v", hd)
	}
}

func TestAdminDetailSeries(t *testing.T) {
	e := newEnv(t)
	s, s1, _ := e.series("Show")
	e.mustExec(`DELETE FROM items WHERE kind = 'episode'`)
	res, err := e.db.Exec(`INSERT INTO items(kind, parent_id, library_id, title, sort_title, season, added_at) VALUES('season', ?, ?, 'Season 2', 'season 2', 2, 1)`, s, e.lib)
	if err != nil {
		t.Fatal(err)
	}
	s2, _ := res.LastInsertId()
	res, err = e.db.Exec(`INSERT INTO items(kind, parent_id, library_id, title, sort_title, season, added_at) VALUES('season', ?, ?, 'Specials', 'specials', 0, 1)`, s, e.lib)
	if err != nil {
		t.Fatal(err)
	}
	s0, _ := res.LastInsertId()
	e1b, _ := e.addEpisode(s1, 1, 2, "E1x2", probeH264, "")
	e1a, _ := e.addEpisode(s1, 1, 1, "E1x1", probeH264, "")
	e.mustExec(`UPDATE items SET still = 'st' WHERE id = ?`, e1a)
	e2a, _ := e.addEpisode(s2, 2, 1, "E2x1", probeH264, "")
	sp, _ := e.addEpisode(s0, 0, nil, "Special", probeH264, "")
	e1n, _ := e.addEpisode(s1, 1, nil, "E1xNull", probeH264, "")

	d := e.detail(s)
	if d.Kind != "series" || len(d.Files) != 0 || len(d.Seasons) != 3 {
		t.Fatalf("detail = %+v", d)
	}
	var order []int
	for _, se := range d.Seasons {
		order = append(order, se.Season)
	}
	if fmt.Sprint(order) != "[1 2 0]" {
		t.Fatalf("season order = %v", order)
	}
	var got []int64
	for _, ep := range d.Seasons[0].Episodes {
		got = append(got, ep.ID)
	}
	if fmt.Sprint(got) != fmt.Sprint([]int64{e1a, e1b, e1n}) {
		t.Fatalf("season 1 episodes = %v", got)
	}
	first := d.Seasons[0].Episodes[0]
	if first.Episode == nil || *first.Episode != 1 || first.Still != "/api/v1/images/st" || first.Status != "ok" || len(first.Files) != 1 || !first.Files[0].Playable {
		t.Fatalf("first = %+v", first)
	}
	if d.Seasons[0].Episodes[1].Still != "" || d.Seasons[0].Episodes[2].Episode != nil {
		t.Fatalf("season 1 = %+v", d.Seasons[0].Episodes)
	}
	if d.Seasons[1].ID != s2 || d.Seasons[1].Episodes[0].ID != e2a || d.Seasons[2].ID != s0 || d.Seasons[2].Episodes[0].ID != sp || d.Seasons[2].Episodes[0].Episode != nil {
		t.Fatalf("seasons = %+v", d.Seasons)
	}
}

func TestAdminDetailProblemFiles(t *testing.T) {
	e := newEnv(t)
	s, s1, _ := e.series("Show")
	e.mustExec(`DELETE FROM files`)
	e.mustExec(`DELETE FROM items WHERE kind = 'episode'`)
	e.addEpisode(s1, 1, 1, "Broken", "", "ffprobe failed")
	d := e.detail(s)
	if len(d.Seasons) != 1 || len(d.Seasons[0].Episodes) != 1 {
		t.Fatalf("detail = %+v", d)
	}
	files := d.Seasons[0].Episodes[0].Files
	if len(files) != 1 || files[0].Problem != "ffprobe failed" || files[0].Playable || files[0].Video != nil {
		t.Fatalf("files = %+v", files)
	}
}

func TestAdminDetailNotFound(t *testing.T) {
	e := newEnv(t)
	_, season, ep := e.series("Show")
	for _, id := range []int64{9999, season, ep} {
		w := e.adminDo("GET", "/items/"+itoa(id), nil)
		wantStatus(t, w, http.StatusNotFound)
		if !strings.Contains(w.Body.String(), "item_not_found") {
			t.Fatalf("id %d: body = %s", id, w.Body)
		}
	}
}

func TestBrowseAndDetailSuggestUnrecognized(t *testing.T) {
	e := newEnv(t)
	zz, _ := e.movie("Some.Movie.2019.1080p", probeH264, "")
	ok, _ := e.movie("Fine", probeH264, "")
	e.mustExec(`UPDATE items SET status = 'unrecognized' WHERE id = ?`, zz)
	for _, it := range e.browse("kind=movie").Items {
		switch it.ID {
		case zz:
			if it.SuggestedQuery == nil || *it.SuggestedQuery != "Some Movie" || it.SuggestedYear == nil || *it.SuggestedYear != 2019 {
				t.Fatalf("browse suggestion = %v %v", it.SuggestedQuery, it.SuggestedYear)
			}
		case ok:
			if it.SuggestedQuery != nil || it.SuggestedYear != nil {
				t.Fatalf("recognized has a suggestion: %v", it.SuggestedQuery)
			}
		}
	}
	w := e.adminDo("GET", "/items/"+itoa(zz), nil)
	wantStatus(t, w, http.StatusOK)
	d := decodeBody[browseItemResp](t, w)
	if d.SuggestedQuery == nil || *d.SuggestedQuery != "Some Movie" || d.SuggestedYear == nil || *d.SuggestedYear != 2019 {
		t.Fatalf("detail suggestion = %v %v", d.SuggestedQuery, d.SuggestedYear)
	}
	w = e.adminDo("GET", "/items/"+itoa(ok), nil)
	if d := decodeBody[browseItemResp](t, w); d.SuggestedQuery != nil {
		t.Fatalf("recognized detail has a suggestion")
	}
}

// probeWithSubs is the 2160p HDR10 probe with its subtitle streams replaced
// by one track per language.
func probeWithSubs(t *testing.T, langs ...string) string {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(readProbe(t, "hevc_hdr10_truehd_pgs.json")), &doc); err != nil {
		t.Fatal(err)
	}
	streams := []any{}
	for _, s := range doc["streams"].([]any) {
		if s.(map[string]any)["codec_type"] != "subtitle" {
			streams = append(streams, s)
		}
	}
	for i, l := range langs {
		streams = append(streams, map[string]any{"index": 20 + i, "codec_name": "subrip", "codec_type": "subtitle",
			"disposition": map[string]any{"forced": i / 2}, "tags": map[string]any{"language": l}})
	}
	doc["streams"] = streams
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestBrowseRowDetails(t *testing.T) {
	e := newEnv(t)
	uhd, _ := e.movie("Uhd", probeWithSubs(t, "eng", "nld", "eng", ""), "")
	bad, _ := e.movie("Bad", "", "ffprobe failed")
	s, season1, _ := e.series("Show")
	var s2, s0 int64
	for n, dst := range map[int]*int64{2: &s2, 0: &s0} {
		res, err := e.db.Exec(`INSERT INTO items(kind, parent_id, library_id, title, sort_title, season, added_at)
			VALUES('season', ?, ?, 'S', 's', ?, 1)`, s, e.lib, n)
		if err != nil {
			t.Fatal(err)
		}
		*dst, _ = res.LastInsertId()
	}
	for i, p := range []int64{season1, s2, s0} {
		e.addEpisode(p, i, i+1, fmt.Sprintf("Ep%d", i), probeH264, "")
	}
	// an empty season does not count
	e.mustExec(`INSERT INTO items(kind, parent_id, library_id, title, sort_title, season, added_at)
		VALUES('season', ?, ?, 'S9', 's9', 9, 1)`, s, e.lib)

	for _, it := range e.browse("kind=movie").Items {
		switch it.ID {
		case uhd:
			if it.Quality == nil || it.Quality.Width != 3840 || it.Quality.HDR != "hdr10" || it.DurationS <= 0 ||
				fmt.Sprint(it.SubtitleLanguages) != "[en nl]" || it.SeasonCount != 0 {
				t.Fatalf("uhd = %+v", it)
			}
		case bad:
			if it.Quality != nil || it.DurationS != 0 || it.SubtitleLanguages == nil || len(it.SubtitleLanguages) != 0 {
				t.Fatalf("bad = %+v", it)
			}
		}
	}
	// a series with only specials has no seasons and no episodes
	sp, spSeason, _ := e.series("Specials only")
	e.mustExec(`UPDATE items SET season = 0 WHERE id = ?`, spSeason)
	e.addEpisode(spSeason, 0, 1, "Sp", probeH264, "")
	r := e.browse("kind=series")
	for _, it := range r.Items {
		if it.ID == sp && (it.SeasonCount != 0 || it.EpisodeCount != 0) {
			t.Fatalf("specials-only series = %+v", it)
		}
	}
	var show browseItemResp
	for _, it := range r.Items {
		if it.ID == s {
			show = it
		}
	}
	if it := show; it.SeasonCount != 2 || it.EpisodeCount != 3 || it.SubtitleLanguages == nil || len(it.SubtitleLanguages) != 0 || it.Quality != nil {
		t.Fatalf("series = %+v", it)
	}
}

func TestBrowseFilterAndCounts(t *testing.T) {
	e := newEnv(t)
	a, _ := e.movie("Alpha", probeH264, "")
	b, _ := e.movie("Alpine", probeH264, "")
	c, _ := e.movie("Gamma", probeH264, "")
	u, _ := e.movie("zz.mkv", probeH264, "")
	n, _ := e.movie("Norating", probeH264, "")
	e.mustExec(`UPDATE items SET rating = 12 WHERE id IN (?, ?, ?, ?)`, a, b, c, u)
	e.mustExec(`UPDATE items SET status = 'unrecognized' WHERE id = ?`, u)

	check := func(r browseResp, items int, all, unrec, unrated int) {
		t.Helper()
		if len(r.Items) != items || r.Total != items || r.Counts.All != all || r.Counts.Unrecognized != unrec || r.Counts.Unrated != unrated {
			t.Fatalf("got %d items, total %d, counts %+v", len(r.Items), r.Total, r.Counts)
		}
	}
	check(e.browse("kind=movie"), 5, 5, 1, 1)
	r := e.browse("kind=movie&filter=unrecognized")
	check(r, 1, 5, 1, 1)
	wantIDs(t, "unrecognized", r, u)
	r = e.browse("kind=movie&filter=unrated")
	check(r, 1, 5, 1, 1)
	wantIDs(t, "unrated", r, n)
	check(e.browse("kind=movie&filter=all&q=alp"), 2, 2, 0, 0)
	if r := e.browse("kind=movie&q=alp&library=" + fmt.Sprint(e.lib)); r.Counts.KindTotal != 5 {
		t.Fatalf("kindTotal = %d, want 5", r.Counts.KindTotal)
	}
	if r := e.browse("kind=movie&filter=unrated"); r.Counts.KindTotal != 5 {
		t.Fatalf("kindTotal = %d, want 5", r.Counts.KindTotal)
	}
	if r := e.browse("kind=series"); r.Counts.KindTotal != 0 {
		t.Fatalf("series kindTotal = %d, want 0", r.Counts.KindTotal)
	}
	e.mustExec(`UPDATE items SET rating = NULL, rating_override = 6 WHERE id = ?`, n)
	check(e.browse("kind=movie"), 5, 5, 1, 0)

	w := e.adminDo("GET", "/items?kind=movie&filter=bogus", nil)
	wantStatus(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "invalid_query") {
		t.Fatalf("body = %s", w.Body)
	}
}

func TestBrowsePageBatchesFiles(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 60; i++ {
		e.movie(fmt.Sprintf("Movie %d", i), probeH264, "")
	}
	e.adminDo("GET", "/items?kind=movie", nil) // sets up the admin session
	start := time.Now()
	w := e.adminDo("GET", "/items?kind=movie&limit=60", nil)
	wantStatus(t, w, http.StatusOK)
	if d := time.Since(start); d > time.Second {
		t.Fatalf("took %v", d)
	}
	r := decodeBody[browseResp](t, w)
	if len(r.Items) != 60 {
		t.Fatalf("got %d items", len(r.Items))
	}
	for _, it := range r.Items {
		if it.Quality == nil {
			t.Fatalf("no quality: %+v", it)
		}
	}
}

func TestAdminDetailExtras(t *testing.T) {
	e := newEnv(t)
	e.mustExec(`UPDATE libraries SET path = ? WHERE id = ?`, e.media+"/Films 4K", e.lib)

	id, hd := e.movie("Film", readProbe(t, "hevc_hdr10_truehd_pgs.json"), "")
	res, err := e.db.Exec(`INSERT INTO files(item_id, path, probe_json, problem) VALUES(?, ?, '', 'ffprobe failed')`, id, e.media+"/movies/bad.mkv")
	if err != nil {
		t.Fatal(err)
	}
	bad, _ := res.LastInsertId()
	e.mustExec(`UPDATE items SET added_at = 1700000000 WHERE id = ?`, id)
	d := e.detail(id)
	if d.LibraryName != "Films 4K" || d.AddedAt != 1700000000 || d.DurationS <= 0 {
		t.Fatalf("movie extras = %q %d %v", d.LibraryName, d.AddedAt, d.DurationS)
	}
	byID := map[int64]detailFile{}
	for _, f := range d.Files {
		byID[f.ID] = f
	}
	if f := byID[hd]; f.VideoCodec != "hevc" || f.Container == "" {
		t.Fatalf("hevc file = %+v", f)
	}
	if f := byID[bad]; f.Problem == "" || f.VideoCodec != "" || f.Container != "" {
		t.Fatalf("problem file = %+v", f)
	}
	if d.DurationS != byID[hd].DurationS {
		t.Fatalf("durationS = %v, played file %v", d.DurationS, byID[hd].DurationS)
	}

	s, s1, _ := e.series("Show")
	e.mustExec(`DELETE FROM items WHERE kind = 'episode'`)
	e1, _ := e.addEpisode(s1, 1, 1, "E1", probeH264, "")
	e2, _ := e.addEpisode(s1, 1, 2, "E2", probeH264, "")
	e.mustExec(`UPDATE items SET added_at = 1600000000 WHERE id = ?`, e1)
	e.mustExec(`UPDATE items SET added_at = 1650000000 WHERE id = ?`, e2)
	sd := e.detail(s)
	if sd.LibraryName != "Films 4K" || sd.AddedAt != 1650000000 || sd.DurationS != 0 {
		t.Fatalf("series extras = %q %d %v", sd.LibraryName, sd.AddedAt, sd.DurationS)
	}
	eps := sd.Seasons[0].Episodes
	if len(eps) != 2 || eps[0].AddedAt != 1600000000 || eps[1].AddedAt != 1650000000 ||
		eps[0].DurationS <= 0 || eps[0].DurationS != eps[0].Files[0].DurationS {
		t.Fatalf("episodes = %+v", eps)
	}
}
