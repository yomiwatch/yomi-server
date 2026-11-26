package tmdb

import (
	"context"
	"testing"
)

func TestValidLanguage(t *testing.T) {
	for s, want := range map[string]bool{
		"nl-NL": true, "en-US": true, "pt-BR": true, "de-DE": true,
		"": false, "nl": false, "NL-nl": false, "nl_NL": false, "nl-NLX": false, "eng-US": false, " nl-NL": false,
	} {
		if got := ValidLanguage(s); got != want {
			t.Errorf("ValidLanguage(%q) = %v, want %v", s, got, want)
		}
	}
}

// Without SetLanguage, or with an invalid language, metadata is English.
func TestClientDefaultLanguage(t *testing.T) {
	f := newFakeTMDB(t)
	f.set("/search/movie", "", map[string]any{"results": []any{}})
	c := New(func() string { return testKey }, f.srv.URL, "http://unused")
	if got := c.Language(); got != DefaultLanguage || DefaultLanguage != "en-US" {
		t.Fatalf("Language() = %q, want en-US", got)
	}
	c.SetLanguage(func() string { return "bogus" })
	if _, err := c.SearchMovie(context.Background(), "X", 0); err != nil {
		t.Fatal(err)
	}
	if q := f.last("/search/movie").URL.Query(); q.Get("language") != "en-US" {
		t.Fatalf("language %q, want en-US", q.Get("language"))
	}
}

// The chosen language is used for searches, details, seasons and images;
// empty titles and overviews come from en-US.
func TestClientChosenLanguage(t *testing.T) {
	f := newFakeTMDB(t)
	lang := "de-DE"
	f.set("/search/tv", "de-DE", map[string]any{"results": []any{}})
	f.set("/movie/5", "de-DE", map[string]any{"id": 5, "title": "", "overview": "", "poster_path": "/de.jpg"})
	f.set("/movie/5", "en-US", map[string]any{"id": 5, "title": "Four Rooms", "overview": "English overview", "poster_path": "/en.jpg"})
	f.set("/tv/7/season/1", "de-DE", map[string]any{"id": 70, "name": "", "season_number": 1, "overview": "DE season", "episodes": []map[string]any{
		{"id": 701, "episode_number": 1, "name": "", "overview": "DE one"},
		{"id": 702, "episode_number": 2, "name": "Zwei", "overview": ""},
	}})
	f.set("/tv/7/season/1", "en-US", map[string]any{"id": 70, "name": "Season 1", "season_number": 1, "overview": "EN season", "episodes": []map[string]any{
		{"id": 701, "episode_number": 1, "name": "One", "overview": "EN one"},
		{"id": 702, "episode_number": 2, "name": "Two", "overview": "EN two"},
	}})
	f.set("/movie/5/images", "", map[string]any{"logos": []map[string]any{
		{"file_path": "/en.png", "iso_639_1": "en", "vote_average": 9},
		{"file_path": "/de.png", "iso_639_1": "de", "vote_average": 1},
	}})
	c := newTestClient(f, nil)
	c.SetLanguage(func() string { return lang })
	ctx := context.Background()

	if _, err := c.SearchTV(ctx, "X", 0); err != nil {
		t.Fatal(err)
	}
	if q := f.last("/search/tv").URL.Query(); q.Get("language") != "de-DE" {
		t.Fatalf("search language %q", q.Get("language"))
	}
	m, err := c.Movie(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "Four Rooms" || m.Overview != "English overview" || m.PosterPath != "/de.jpg" {
		t.Fatalf("details %+v", m)
	}
	s, err := c.Season(ctx, 7, 1)
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "Season 1" || s.Overview != "DE season" || s.Episodes[0].Name != "One" || s.Episodes[0].Overview != "DE one" ||
		s.Episodes[1].Name != "Zwei" || s.Episodes[1].Overview != "EN two" {
		t.Fatalf("season %+v", s)
	}
	im, err := c.Images(ctx, "movie", 5)
	if err != nil {
		t.Fatal(err)
	}
	if q := f.last("/movie/5/images").URL.Query(); q.Get("include_image_language") != "de,en,null" {
		t.Fatalf("include_image_language %q", q.Get("include_image_language"))
	}
	if got := im.Logo(c.Language()); got != "/de.png" {
		t.Fatalf("logo %q, want /de.png", got)
	}

	// English: no fallback request, and English images only once.
	lang = "en-US"
	f.set("/movie/6", "en-US", map[string]any{"id": 6, "title": "", "overview": ""})
	if _, err := c.Movie(ctx, 6); err != nil {
		t.Fatal(err)
	}
	if n := f.count("/movie/6"); n != 1 {
		t.Fatalf("%d requests for an English movie, want 1", n)
	}
	if _, err := c.Images(ctx, "movie", 5); err != nil {
		t.Fatal(err)
	}
	if q := f.last("/movie/5/images").URL.Query(); q.Get("include_image_language") != "en,null" {
		t.Fatalf("include_image_language %q", q.Get("include_image_language"))
	}
}
