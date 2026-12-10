package tmdb

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestSearchMovie(t *testing.T) {
	f := newFakeTMDB(t)
	f.set("/search/movie", "nl-NL", map[string]any{"results": []map[string]any{
		{"id": 27205, "title": "Inception", "original_title": "Inception", "release_date": "2010-07-15", "popularity": 80.5},
		{"id": 1, "title": "Something", "release_date": "", "popularity": 1},
	}})
	c := newTestClient(f, nil)
	res, err := c.SearchMovie(context.Background(), "Inception", 2010)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 || res[0].ID != 27205 || res[0].Title != "Inception" || res[0].Year != 2010 || res[0].Popularity != 80.5 || res[1].Year != 0 {
		t.Fatalf("results %+v", res)
	}
	q := f.last("/search/movie").URL.Query()
	if q.Get("query") != "Inception" || q.Get("year") != "2010" || q.Get("language") != "nl-NL" {
		t.Fatalf("query %v", q)
	}
}

func TestSearchTV(t *testing.T) {
	f := newFakeTMDB(t)
	f.set("/search/tv", "", map[string]any{"results": []map[string]any{
		{"id": 1399, "name": "Game of Thrones", "original_name": "Game of Thrones", "first_air_date": "2011-04-17", "popularity": 300},
	}})
	c := newTestClient(f, nil)
	res, err := c.SearchTV(context.Background(), "Game of Thrones", 2011)
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].ID != 1399 || res[0].Title != "Game of Thrones" || res[0].Year != 2011 {
		t.Fatalf("results %+v", res)
	}
	if q := f.last("/search/tv").URL.Query(); q.Get("first_air_date_year") != "2011" {
		t.Fatalf("query %v", q)
	}
}

func TestMovieEnglishOverviewFallback(t *testing.T) {
	f := newFakeTMDB(t)
	f.set("/movie/5", "nl-NL", map[string]any{"id": 5, "title": "NL Four Rooms", "overview": "", "release_date": "1995-12-09", "poster_path": "/p.jpg", "backdrop_path": "/b.jpg"})
	f.set("/movie/5", "en-US", map[string]any{"id": 5, "title": "Four Rooms", "overview": "English overview", "release_date": "1995-12-09"})
	c := newTestClient(f, nil)
	m, err := c.Movie(context.Background(), 5)
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "NL Four Rooms" || m.Overview != "English overview" || m.Year != 1995 || m.PosterPath != "/p.jpg" || m.BackdropPath != "/b.jpg" {
		t.Fatalf("details %+v", m)
	}
}

func TestMovieDutchOverviewNoFallback(t *testing.T) {
	f := newFakeTMDB(t)
	f.set("/movie/5", "nl-NL", map[string]any{"id": 5, "title": "NL Four Rooms", "overview": "Dutch overview"})
	c := newTestClient(f, nil)
	m, err := c.Movie(context.Background(), 5)
	if err != nil || m.Overview != "Dutch overview" {
		t.Fatalf("%+v %v", m, err)
	}
	if f.count("/movie/5") != 1 {
		t.Fatalf("expected 1 request, got %d", f.count("/movie/5"))
	}
}

func TestSeasonEnglishFallbackPerEpisode(t *testing.T) {
	f := newFakeTMDB(t)
	f.set("/tv/7/season/1", "nl-NL", map[string]any{"id": 70, "name": "NL season 1", "season_number": 1, "episodes": []map[string]any{
		{"id": 701, "episode_number": 1, "name": "NL start", "overview": "NL one", "still_path": "/s1.jpg"},
		{"id": 702, "episode_number": 2, "name": "NL episode 2", "overview": ""},
	}})
	f.set("/tv/7/season/1", "en-US", map[string]any{"id": 70, "name": "Season 1", "season_number": 1, "episodes": []map[string]any{
		{"id": 701, "episode_number": 1, "name": "The start", "overview": "EN one"},
		{"id": 702, "episode_number": 2, "name": "Two", "overview": "EN two"},
	}})
	c := newTestClient(f, nil)
	s, err := c.Season(context.Background(), 7, 1)
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != 70 || len(s.Episodes) != 2 || s.Episodes[0].Overview != "NL one" || s.Episodes[1].Overview != "EN two" || s.Episodes[0].StillPath != "/s1.jpg" || s.Episodes[1].Name != "NL episode 2" {
		t.Fatalf("season %+v", s)
	}
}

func TestLogoPreference(t *testing.T) {
	cases := []struct {
		name  string
		logos []map[string]any
		want  string
	}{
		{"nl wins", []map[string]any{
			{"file_path": "/null.png", "iso_639_1": nil, "vote_average": 9},
			{"file_path": "/en.png", "iso_639_1": "en", "vote_average": 8},
			{"file_path": "/nl-low.png", "iso_639_1": "nl", "vote_average": 1},
			{"file_path": "/nl.png", "iso_639_1": "nl", "vote_average": 5},
		}, "/nl.png"},
		{"then en", []map[string]any{
			{"file_path": "/null.png", "iso_639_1": nil, "vote_average": 9},
			{"file_path": "/en.png", "iso_639_1": "en", "vote_average": 2},
			{"file_path": "/de.png", "iso_639_1": "de", "vote_average": 10},
		}, "/en.png"},
		{"then no language", []map[string]any{
			{"file_path": "/de.png", "iso_639_1": "de", "vote_average": 10},
			{"file_path": "/null.png", "iso_639_1": nil, "vote_average": 1},
		}, "/null.png"},
		{"otherwise nothing", []map[string]any{{"file_path": "/de.png", "iso_639_1": "de"}}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeTMDB(t)
			f.set("/movie/9/images", "", map[string]any{"logos": tc.logos})
			c := newTestClient(f, nil)
			im, err := c.Images(context.Background(), "movie", 9)
			if err != nil {
				t.Fatal(err)
			}
			if got := im.Logo("nl-NL"); got != tc.want {
				t.Fatalf("logo %q, want %q", got, tc.want)
			}
			if q := f.last("/movie/9/images").URL.Query(); q.Get("include_image_language") != "nl,en,null" {
				t.Fatalf("query %v", q)
			}
		})
	}
}

func TestRetryAfter429(t *testing.T) {
	f := newFakeTMDB(t)
	f.set("/movie/1", "", map[string]any{"id": 1, "title": "X", "overview": "o"})
	f.status["/movie/1"] = []int{http.StatusTooManyRequests, http.StatusTooManyRequests}
	c := newTestClient(f, nil)
	var waits []time.Duration
	c.sleep = func(ctx context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	m, err := c.Movie(context.Background(), 1)
	if err != nil {
		t.Fatalf("Movie: %v", err)
	}
	if m.Title != "X" || f.count("/movie/1") != 3 {
		t.Fatalf("%+v, requests %d", m, f.count("/movie/1"))
	}
	if len(waits) != 2 || waits[0] != time.Second || waits[1] != time.Second {
		t.Fatalf("waits %v", waits)
	}
}

func TestRetryGivesUp(t *testing.T) {
	f := newFakeTMDB(t)
	f.set("/movie/1", "", map[string]any{"id": 1})
	f.status["/movie/1"] = []int{429, 429, 429, 429, 429}
	c := newTestClient(f, nil)
	c.sleep = func(ctx context.Context, d time.Duration) error { return nil }
	if _, err := c.Movie(context.Background(), 1); err == nil {
		t.Fatal("expected an error after 3 retries")
	}
	if n := f.count("/movie/1"); n != 4 {
		t.Fatalf("expected 4 requests (1 + 3 retries), got %d", n)
	}
}

func TestErrorsDoNotLeakKey(t *testing.T) {
	f := newFakeTMDB(t)
	c := newTestClient(f, nil)
	_, err := c.Movie(context.Background(), 404)
	if err == nil || strings.Contains(err.Error(), testKey) || !strings.Contains(err.Error(), "404") {
		t.Fatalf("err %v", err)
	}
	// Network error: the URL with the key must not be in the error.
	c2 := New(func() string { return testKey }, "http://127.0.0.1:1", "http://x")
	_, err = c2.Movie(context.Background(), 1)
	if err == nil || strings.Contains(err.Error(), testKey) {
		t.Fatalf("err %v", err)
	}
}

func TestNoKey(t *testing.T) {
	f := newFakeTMDB(t)
	c := New(func() string { return "" }, f.srv.URL, "http://x")
	if _, err := c.Movie(context.Background(), 1); err == nil {
		t.Fatal("expected an error without a key")
	}
	if f.count("/") != 0 {
		t.Fatal("expected no request without a key")
	}
}

func TestRateLimit(t *testing.T) {
	f := newFakeTMDB(t)
	f.set("/movie/1", "", map[string]any{"id": 1, "overview": "o"})
	c := newTestClient(f, nil)
	start := time.Now()
	for range 6 {
		if _, err := c.Movie(context.Background(), 1); err != nil {
			t.Fatal(err)
		}
	}
	// 6 requests at max 20/s: at least 5 × 50 ms.
	if el := time.Since(start); el < 250*time.Millisecond {
		t.Fatalf("6 requests in %v: limit not enforced", el)
	}
}

func TestImageURL(t *testing.T) {
	c := New(func() string { return "" }, "http://api", "https://image.tmdb.org/t/p/")
	if got := c.ImageURL("w780", "/abc.jpg"); got != "https://image.tmdb.org/t/p/w780/abc.jpg" {
		t.Fatal(got)
	}
	if c.ImageURL("w780", "") != "" {
		t.Fatal("empty path must give an empty URL")
	}
}

func TestDefaults(t *testing.T) {
	c := New(func() string { return "" }, "", "")
	if c.baseURL != "https://api.themoviedb.org/3" || c.imageBaseURL != "https://image.tmdb.org/t/p" {
		t.Fatalf("%q %q", c.baseURL, c.imageBaseURL)
	}
}

// Posters: the metadata language, then English, then without language;
// backdrops: without text first. Within a language the highest rated.
func TestPosterAndBackdropByLanguage(t *testing.T) {
	lang := func(s string) *string { return &s }
	im := Images{
		Posters: []Image{
			{FilePath: "/de.jpg", Lang: lang("de"), VoteAverage: 9},
			{FilePath: "/en-low.jpg", Lang: lang("en"), VoteAverage: 2},
			{FilePath: "/en.jpg", Lang: lang("en"), VoteAverage: 5},
			{FilePath: "/none.jpg", VoteAverage: 8},
		},
		Backdrops: []Image{
			{FilePath: "/bd-nl.jpg", Lang: lang("nl"), VoteAverage: 9},
			{FilePath: "/bd-clean.jpg", VoteAverage: 1},
		},
	}
	if got := im.Poster("nl-NL"); got != "/en.jpg" {
		t.Fatalf("poster %q, want the best English one (no Dutch)", got)
	}
	im.Posters = append(im.Posters, Image{FilePath: "/nl.jpg", Lang: lang("nl"), VoteAverage: 1})
	if got := im.Poster("nl-NL"); got != "/nl.jpg" {
		t.Fatalf("poster %q, want the Dutch one", got)
	}
	if got := im.Backdrop("nl-NL"); got != "/bd-clean.jpg" {
		t.Fatalf("backdrop %q, want the one without text", got)
	}
	if got := (Images{Posters: []Image{{FilePath: "/de.jpg", Lang: lang("de")}}}).Poster("nl-NL"); got != "" {
		t.Fatalf("poster %q, want none: the caller keeps TMDB's pick", got)
	}
}

func TestOriginalLanguage(t *testing.T) {
	for in, want := range map[string]string{"en": "en", "ja": "ja", "cn": "zh", "xx": "", "": ""} {
		if got := originalLanguage(in); got != want {
			t.Errorf("originalLanguage(%q) = %q, want %q", in, got, want)
		}
	}
}
