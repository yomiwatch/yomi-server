package catalog

import (
	"context"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/subs"
)

func (s *seed) sub(file int64, kind, path, lang, status string, origin int64) int64 {
	s.t.Helper()
	var o any
	if origin != 0 {
		o = origin
	}
	r, err := s.d.Exec(`INSERT INTO subtitles(file_id, kind, path, language, status, origin_id, created_at) VALUES(?, ?, ?, ?, ?, ?, 1)`,
		file, kind, path, lang, status, o)
	if err != nil {
		s.t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	return id
}

func indexes(d Detail) map[int]SubtitleTrack {
	m := map[int]SubtitleTrack{}
	for _, t := range d.Subtitles {
		m[t.Index] = t
	}
	return m
}

func TestDetailListsExternalTracks(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	m := s.item("movie", 0, "Big", nil, nil)
	f := s.file(m, "/media/movies/Big.mkv", probeH264, "")
	unchecked := s.sub(f, "sidecar", "/media/movies/Big.en.srt", "en", "unchecked", 0)
	nl := s.sub(f, "sidecar", "/media/movies/Big.nl.ass", "nl", "in_sync", 0)
	d, err := c.Detail(ctx, pid, m)
	if err != nil {
		t.Fatal(err)
	}
	got := indexes(d)
	if len(d.Subtitles) != 4 || got[2].Codec != "subrip" || got[3].Codec != "hdmv_pgs_subtitle" {
		t.Fatalf("embedded tracks changed: %+v", d.Subtitles)
	}
	en := got[ExternalBase+int(unchecked)]
	if en.Language != "eng" || en.Codec != "subrip" || en.Title != "Not checked" || en.Image {
		t.Fatalf("unchecked = %+v", en)
	}
	if x := got[ExternalBase+int(nl)]; x.Language != "nld" || x.Codec != "ass" || x.Title != "" {
		t.Fatalf("in_sync = %+v", x)
	}

	// No embedded track in this language: the canonical 3-letter code.
	de := s.sub(f, "sidecar", "/media/movies/Big.de.srt", "de", "in_sync", 0)
	d, _ = c.Detail(ctx, pid, m)
	if got := indexes(d)[ExternalBase+int(de)].Language; got != "deu" {
		t.Fatalf("language = %q, want deu", got)
	}

	c.MetadataLanguage = func(context.Context) string { return "nl-NL" }
	d, _ = c.Detail(ctx, pid, m)
	if got := indexes(d)[ExternalBase+int(unchecked)].Title; got != "Niet gecontroleerd" {
		t.Fatalf("dutch label = %q", got)
	}
}

func TestOfferedSubtitlesRules(t *testing.T) {
	c, s := newSeed(t)
	ctx := t.Context()
	pid := s.profile("Anna")
	m := s.item("movie", 0, "Big", nil, nil)
	f := s.file(m, "/media/movies/Big.mkv", probe4K, "")
	orig := s.sub(f, "sidecar", "/m/a.nl.srt", "nl", "out_of_sync", 0)
	fixed := s.sub(f, "corrected", "/cfg/a.nl.srt", "nl", "corrected", orig)
	rej := s.sub(f, "download", "/m/b.en.srt", "en", "rejected", 0)
	oos := s.sub(f, "sidecar", "/m/c.de.srt", "de", "out_of_sync", 0)
	side := s.sub(f, "sidecar", "/m/d.fr.srt", "fr", "unchecked", 0)
	dl := s.sub(f, "download", "/m/d.fr.dl.srt", "fr", "in_sync", 0)
	orig2 := s.sub(f, "sidecar", "/m/e.es.srt", "es", "unchecked", 0)
	fixed2 := s.sub(f, "corrected", "/cfg/e.es.srt", "es", "corrected", orig2)
	d, err := c.Detail(ctx, pid, m)
	if err != nil {
		t.Fatal(err)
	}
	got := indexes(d)
	for _, id := range []int64{fixed, dl, fixed2, oos} {
		if _, ok := got[ExternalBase+int(id)]; !ok {
			t.Errorf("record %d not offered", id)
		}
	}
	for _, id := range []int64{orig, rej, side, orig2} {
		if _, ok := got[ExternalBase+int(id)]; ok {
			t.Errorf("record %d offered", id)
		}
	}
	if len(d.Subtitles) != 4 {
		t.Fatalf("tracks = %+v", d.Subtitles)
	}
	// An out-of-sync sidecar without anything better is still offered,
	// labelled as not in sync.
	if x := got[ExternalBase+int(oos)]; x.Title != "Not in sync" || !x.Unchecked {
		t.Errorf("out of sync = %+v", x)
	}
	// Once a download in its language passes, it is hidden.
	dlDE := s.sub(f, "download", "/m/c.de.dl.srt", "de", "in_sync", 0)
	d, _ = c.Detail(ctx, pid, m)
	got = indexes(d)
	if _, ok := got[ExternalBase+int(oos)]; ok {
		t.Error("out of sync sidecar offered next to a passing download")
	}
	if _, ok := got[ExternalBase+int(dlDE)]; !ok {
		t.Error("passing download not offered")
	}
}

// An out-of-sync sidecar loses to anything else in its language, also to
// an unchecked download: one track per language.
func TestOutOfSyncSidecarIsTheLastResort(t *testing.T) {
	oos := subs.Subtitle{ID: 1, Kind: "sidecar", Language: "de", Status: "out_of_sync"}
	dl := subs.Subtitle{ID: 2, Kind: "download", Language: "de", Status: "unchecked"}
	if got := OfferedSubtitles([]subs.Subtitle{oos, dl}); len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("offered %+v", got)
	}
	if got := OfferedSubtitles([]subs.Subtitle{oos}); len(got) != 1 || got[0].ID != 1 {
		t.Fatalf("offered %+v", got)
	}
}
