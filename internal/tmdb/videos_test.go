package tmdb

import "testing"

func TestPickTrailer(t *testing.T) {
	vs := []video{
		{Key: "clip1234567", Site: "YouTube", Type: "Clip", Official: true, Lang: "nl"},
		{Key: "teaserNL123", Site: "YouTube", Type: "Teaser", Official: true, Lang: "nl"},
		{Key: "trailerEN12", Site: "YouTube", Type: "Trailer", Official: true, Lang: "en"},
		{Key: "trailerNL12", Site: "YouTube", Type: "Trailer", Official: true, Lang: "nl"},
		{Key: "fanmadeNL12", Site: "YouTube", Type: "Trailer", Official: false, Lang: "nl"},
		{Key: "vimeo123456", Site: "Vimeo", Type: "Trailer", Official: true, Lang: "nl"},
	}
	if got := pickTrailer(vs, "nl"); got != "trailerNL12" {
		t.Errorf("nl: %q", got)
	}
	if got := pickTrailer(vs, "de"); got != "trailerEN12" {
		t.Errorf("de: %q", got)
	}
	if got := pickTrailer(vs[:2], "en"); got != "teaserNL123" {
		t.Errorf("teaser only: %q", got)
	}
	if got := pickTrailer([]video{{Key: "bad key!", Site: "YouTube", Type: "Trailer"}}, "en"); got != "" {
		t.Errorf("bad key: %q", got)
	}
}

func TestTrailerKey(t *testing.T) {
	f := newFakeTMDB(t)
	f.set("/movie/42/videos", "", map[string]any{"results": []map[string]any{
		{"key": "trailerEN12", "site": "YouTube", "type": "Trailer", "official": true, "iso_639_1": "en"}}})
	f.set("/tv/7/videos", "", map[string]any{"results": []any{}})
	c := New(func() string { return testKey }, f.srv.URL, "http://x")
	if k, err := c.TrailerKey(t.Context(), "movie", 42); err != nil || k != "trailerEN12" {
		t.Fatalf("movie: %q %v", k, err)
	}
	if got := f.last("/movie/42/videos").URL.Query().Get("include_video_language"); got == "" {
		t.Error("no include_video_language")
	}
	if k, err := c.TrailerKey(t.Context(), "series", 7); err != nil || k != "" {
		t.Fatalf("series: %q %v", k, err)
	}
}
