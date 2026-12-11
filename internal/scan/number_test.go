package scan

import (
	"context"
	"errors"
	"os"
	"testing"
)

// hawkeyeBug builds the state the old scanner left: the series "Hawkeye"
// (matched) with S01E01, and a second, matched series that holds the
// unrecognised file of the same folder in season 0. It returns the
// library, the right series and the placeholder episode.
func hawkeyeBug(e *env) (lib, series, placeholder int64) {
	e.t.Helper()
	lib = e.library("series", "tv")
	e.write("tv/Hawkeye (2021)/Season 1/Hawkeye.S01E01.mkv", "a")
	e.scan(lib)
	series = e.seriesOfFile("Hawkeye.S01E01.mkv")
	p := e.write("tv/Hawkeye (2021)/Season 1/"+randomName, "a")
	fi, err := os.Stat(p)
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE items SET title = 'Marvel''s Hawkeye', tmdb_id = 88329 WHERE id = ?3;
		INSERT INTO items(id, kind, library_id, title, status, tmdb_id) VALUES(100, 'series', ?1, 'Hawkeye', 'ok', 88329);
		INSERT INTO items(id, kind, parent_id, library_id, title, season) VALUES(101, 'season', 100, ?1, 'Season 0', 0);
		INSERT INTO items(id, kind, parent_id, library_id, title, season, episode, status) VALUES(102, 'episode', 101, ?1, 'random', 0, 0, 'unrecognized');
		INSERT INTO files(item_id, path, size, mtime, probe_json) VALUES(102, ?2, ?4, ?5, '{}')`,
		lib, p, series, fi.Size(), fi.ModTime().Unix()); err != nil {
		e.t.Fatal(err)
	}
	return lib, series, 102
}

func (e *env) setNumber(ep int64, season, episode int) (int64, int64) {
	e.t.Helper()
	s, n, err := e.s.SetEpisodeNumber(context.Background(), ep, season, episode)
	if err != nil {
		e.t.Fatalf("SetEpisodeNumber: %v", err)
	}
	return s, n
}

func TestSetEpisodeNumberMovesToFolderSeries(t *testing.T) {
	e := newEnv(t)
	lib, series, placeholder := hawkeyeBug(e)

	gotSeries, gotEp := e.setNumber(placeholder, 1, 5)
	if gotSeries != series {
		t.Errorf("series = %d, want %d", gotSeries, series)
	}
	ep := e.episodeOfFile(randomName)
	if ep.id != gotEp || ep.season.Int64 != 1 || ep.ep.Int64 != 5 || ep.status != "ok" || ep.title != "Episode 5" {
		t.Errorf("episode %+v (returned %d)", ep, gotEp)
	}
	if e.seriesOfFile(randomName) != series {
		t.Errorf("file not in the folder's series")
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE kind = 'series'`); c != 1 {
		t.Errorf("series = %d, want 1 (the empty duplicate removed)", c)
	}
	if c := e.count(`SELECT COUNT(*) FROM episode_numbers WHERE season = 1 AND episode = 5`); c != 1 {
		t.Errorf("stored numbers = %d", c)
	}

	// A rescan keeps it; so does removing the file and adding it again.
	if r := e.scan(lib); r != (Result{}) {
		t.Fatalf("rescan: %+v", r)
	}
	p := e.root + "/tv/Hawkeye (2021)/Season 1/" + randomName
	os.Remove(p)
	e.scan(lib)
	e.write("tv/Hawkeye (2021)/Season 1/"+randomName, "b")
	e.scan(lib)
	ep = e.episodeOfFile(randomName)
	if ep.season.Int64 != 1 || ep.ep.Int64 != 5 || ep.status != "ok" || e.seriesOfFile(randomName) != series {
		t.Errorf("re-added: %+v", ep)
	}
}

func TestSetEpisodeNumberOntoExistingEpisode(t *testing.T) {
	e := newEnv(t)
	_, series, placeholder := hawkeyeBug(e)
	first := e.episodeOfFile("Hawkeye.S01E01.mkv").id
	gotSeries, gotEp := e.setNumber(placeholder, 1, 1)
	if gotSeries != series || gotEp != first {
		t.Fatalf("got %d/%d, want %d/%d", gotSeries, gotEp, series, first)
	}
	if c := e.count(`SELECT COUNT(*) FROM files WHERE item_id = ?`, first); c != 2 {
		t.Errorf("files of S01E01 = %d, want 2 (versions)", c)
	}
}

func TestSetEpisodeNumberRenumbersRecognisedEpisode(t *testing.T) {
	e := newEnv(t)
	lib := e.library("series", "tv")
	e.write("tv/Show/Season 1/Show.S01E01.mkv", "a")
	e.write("tv/Show/Season 1/Show.S01E02.mkv", "a")
	e.scan(lib)
	ep := e.episodeOfFile("Show.S01E01.mkv")
	series, newEp := e.setNumber(ep.id, 2, 3)
	got := e.episodeOfFile("Show.S01E01.mkv")
	if got.id != newEp || got.season.Int64 != 2 || got.ep.Int64 != 3 || e.seriesOfFile("Show.S01E01.mkv") != series {
		t.Fatalf("episode %+v", got)
	}
	if series != e.seriesOfFile("Show.S01E02.mkv") {
		t.Errorf("moved to another series")
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE id = ?`, ep.id); c != 0 {
		t.Errorf("old episode kept")
	}
	// Setting the number it has keeps the episode.
	if _, again := e.setNumber(newEp, 2, 3); again != newEp {
		t.Errorf("episode %d, want %d", again, newEp)
	}
	if r := e.scan(lib); r != (Result{}) {
		t.Fatalf("rescan: %+v", r)
	}
	if got := e.episodeOfFile("Show.S01E01.mkv"); got.season.Int64 != 2 || got.ep.Int64 != 3 {
		t.Fatalf("after rescan %+v", got)
	}
}

func TestClearEpisodeNumber(t *testing.T) {
	e := newEnv(t)
	_, series, placeholder := hawkeyeBug(e)
	_, ep := e.setNumber(placeholder, 1, 5)
	gotSeries, gotEp, err := e.s.ClearEpisodeNumber(context.Background(), ep)
	if err != nil {
		t.Fatal(err)
	}
	if gotSeries != series {
		t.Errorf("series = %d, want %d", gotSeries, series)
	}
	got := e.episodeOfFile(randomName)
	if got.id != gotEp || got.season.Int64 != 1 || got.ep.Int64 != 0 || got.status != "unrecognized" {
		t.Errorf("placeholder %+v", got)
	}
	if c := e.count(`SELECT COUNT(*) FROM episode_numbers`); c != 0 {
		t.Errorf("stored numbers = %d", c)
	}
	// Nothing stored: not an error, the file is placed by its name again.
	if _, _, err := e.s.ClearEpisodeNumber(context.Background(), e.episodeOfFile("Hawkeye.S01E01.mkv").id); err != nil {
		t.Fatal(err)
	}
	if got := e.episodeOfFile("Hawkeye.S01E01.mkv"); got.season.Int64 != 1 || got.ep.Int64 != 1 {
		t.Errorf("S01E01 %+v", got)
	}
}

func TestEpisodeNumberErrors(t *testing.T) {
	e := newEnv(t)
	lib := e.library("series", "tv")
	e.write("tv/Show/Show.S01E01.mkv", "a")
	e.scan(lib)
	series := e.seriesOfFile("Show.S01E01.mkv")
	ep := e.episodeOfFile("Show.S01E01.mkv").id
	ctx := context.Background()
	if _, _, err := e.s.SetEpisodeNumber(ctx, series, 1, 1); !errors.Is(err, ErrNotEpisode) {
		t.Errorf("series: %v", err)
	}
	if _, _, err := e.s.ClearEpisodeNumber(ctx, 999); !errors.Is(err, ErrNotEpisode) {
		t.Errorf("missing: %v", err)
	}
	if _, _, err := e.s.SetEpisodeNumber(ctx, ep, 1, 0); err == nil {
		t.Errorf("episode 0 accepted")
	}
	e.s.scanMu.Lock()
	_, _, err := e.s.SetEpisodeNumber(ctx, ep, 1, 2)
	e.s.scanMu.Unlock()
	if !errors.Is(err, ErrBusy) {
		t.Errorf("during a scan: %v", err)
	}
}

// Segments are looked up by the episode's number: a file moved to another
// episode loses the ones of its old number.
func TestSetEpisodeNumberForgetsSegments(t *testing.T) {
	e := newEnv(t)
	lib := e.library("series", "tv")
	e.write("tv/Show/Season 1/Show.S01E01.mkv", "a")
	e.write("tv/Show/Season 1/Show.S01E02.mkv", "a")
	e.scan(lib)
	if _, err := e.db.Exec(`INSERT INTO segments(file_id, source, kind, start_s, end_s, certain)
			SELECT id, 'theintrodb', 'intro', 10, 60, 1 FROM files;
		INSERT INTO segment_lookups(file_id, source, checked_at, result) SELECT id, 'theintrodb', 1, 'found' FROM files`); err != nil {
		t.Fatal(err)
	}
	e.setNumber(e.episodeOfFile("Show.S01E01.mkv").id, 2, 3)
	if n := e.count(`SELECT COUNT(*) FROM segment_lookups l JOIN files f ON f.id = l.file_id WHERE f.path LIKE '%S01E01.mkv'`); n != 0 {
		t.Errorf("moved file kept its lookup")
	}
	if n := e.count(`SELECT COUNT(*) FROM segments s JOIN files f ON f.id = s.file_id WHERE f.path LIKE '%S01E01.mkv'`); n != 0 {
		t.Errorf("moved file kept its segments")
	}
	if n := e.count(`SELECT COUNT(*) FROM segment_lookups l JOIN files f ON f.id = l.file_id WHERE f.path LIKE '%S01E02.mkv'`); n != 1 {
		t.Errorf("the other file lost its lookup")
	}
}
