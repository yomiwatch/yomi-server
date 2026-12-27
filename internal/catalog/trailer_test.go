package catalog

import (
	"errors"
	"testing"
)

func (s *seed) trailer(item int64, path, probe, problem string) {
	s.t.Helper()
	if _, err := s.d.Exec(`INSERT INTO trailers(item_id, path, probe_json, problem) VALUES(?, ?, ?, ?)`, item, path, probe, problem); err != nil {
		s.t.Fatal(err)
	}
}

func TestTrailerFile(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	m := s.movie("Dune")
	s.trailer(m, "/media/movies/Dune/a-trailer.mkv", "", "File could not be probed")
	s.trailer(m, "/media/movies/Dune/b-trailer.mkv", "{", "") // unreadable probe data
	s.trailer(m, "/media/movies/Dune/d-trailer.mkv", probe4K, "")
	s.trailer(m, "/media/movies/Dune/c-trailer.mkv", probeH264, "")

	f, err := c.TrailerFile(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	if f.Path != "/media/movies/Dune/c-trailer.mkv" || f.ItemID != m || f.Problem != "" || f.Info.Video.Codec != "h264" {
		t.Fatalf("trailer = %+v", f)
	}
	if ok, err := c.HasTrailerFile(ctx, m); err != nil || !ok {
		t.Fatalf("HasTrailerFile = %v, %v; want true", ok, err)
	}

	sr, eps := s.series("Show", 1)
	s.trailer(sr, "/media/series/Show/trailer.mkv", probeH264, "")
	if f, err := c.TrailerFile(ctx, sr); err != nil || f.Path != "/media/series/Show/trailer.mkv" {
		t.Fatalf("series trailer = %+v, %v", f, err)
	}
	// Only movies and series have trailers.
	s.trailer(eps[0], "/media/series/Show/ep-trailer.mkv", probeH264, "")
	if _, err := c.TrailerFile(ctx, eps[0]); !errors.Is(err, ErrNotFound) {
		t.Fatalf("episode: %v, want ErrNotFound", err)
	}

	none := s.movie("Plain")
	if _, err := c.TrailerFile(ctx, none); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no trailer: %v, want ErrNotFound", err)
	}
	if ok, err := c.HasTrailerFile(ctx, none); err != nil || ok {
		t.Fatalf("HasTrailerFile = %v, %v; want false", ok, err)
	}
	broken := s.movie("Broken")
	s.trailer(broken, "/media/movies/Broken-trailer.mkv", "", "No video stream found")
	if ok, err := c.HasTrailerFile(ctx, broken); err != nil || ok {
		t.Fatalf("HasTrailerFile broken = %v, %v; want false", ok, err)
	}
}
