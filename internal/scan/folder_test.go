package scan

import "testing"

// seriesOfFile returns the series item that holds the file whose path ends
// in name.
func (e *env) seriesOfFile(name string) int64 {
	e.t.Helper()
	var id int64
	if err := e.db.QueryRow(`SELECT sn.parent_id FROM files f JOIN items ep ON ep.id = f.item_id JOIN items sn ON sn.id = ep.parent_id
		WHERE f.path LIKE '%' || ?`, name).Scan(&id); err != nil {
		e.t.Fatalf("series of %s: %v", name, err)
	}
	return id
}

// episodeOfFile returns the episode item of the file whose path ends in name.
func (e *env) episodeOfFile(name string) itemRow {
	e.t.Helper()
	var id int64
	if err := e.db.QueryRow(`SELECT item_id FROM files WHERE path LIKE '%' || ?`, name).Scan(&id); err != nil {
		e.t.Fatalf("episode of %s: %v", name, err)
	}
	for _, it := range e.items() {
		if it.id == id {
			return it
		}
	}
	e.t.Fatalf("no item %d", id)
	return itemRow{}
}

const randomName = "5tdXv4zEzghs7NxRP40QjDiFM4AVxHGy.mkv"

// An unrecognised file in a series folder joins that folder's series,
// as a placeholder in the season of its "Season N" folder.
func TestUnrecognisedFileJoinsFolderSeries(t *testing.T) {
	e := newEnv(t)
	tv := e.library("series", "tv")
	e.write("tv/Hawkeye (2021)/Season 1/Hawkeye.S01E01.mkv", "a")
	e.write("tv/Hawkeye (2021)/Season 1/"+randomName, "a")
	e.scan(tv)

	sr := find(e.items(), "series")
	if len(sr) != 1 || sr[0].title != "Hawkeye" || sr[0].year.Int64 != 2021 {
		t.Fatalf("series: %+v", sr)
	}
	if e.seriesOfFile(randomName) != sr[0].id {
		t.Errorf("placeholder not in the folder's series")
	}
	ep := e.episodeOfFile(randomName)
	if ep.status != "unrecognized" || ep.ep.Int64 != 0 || ep.season.Int64 != 1 {
		t.Errorf("placeholder: %+v", ep)
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE kind = 'season'`); c != 1 {
		t.Errorf("seasons = %d, want 1 (the placeholder in season 1)", c)
	}
}

// The placeholder comes first: its series gets the cleaned folder title,
// and the recognised episode found later joins it.
func TestPlaceholderFirstThenEpisodeShareSeries(t *testing.T) {
	e := newEnv(t)
	tv := e.library("series", "tv")
	e.write("tv/Hawkeye (2021)/Season 1/"+randomName, "a")
	e.scan(tv)
	sr := find(e.items(), "series")
	if len(sr) != 1 || sr[0].title != "Hawkeye" || sr[0].year.Int64 != 2021 || sr[0].status != "unrecognized" {
		t.Fatalf("series: %+v", sr)
	}
	e.write("tv/Hawkeye (2021)/Season 1/Hawkeye.S01E02.mkv", "a")
	e.scan(tv)
	if n := len(find(e.items(), "series")); n != 1 {
		t.Fatalf("series = %d, want 1", n)
	}
}

// Enrichment rewrote the series title: new episodes and unrecognised files
// in its folder still join it.
func TestFolderSeriesSurvivesEnrichedTitle(t *testing.T) {
	e := newEnv(t)
	tv := e.library("series", "tv")
	e.write("tv/Hawkeye (2021)/Season 1/Hawkeye.S01E01.mkv", "a")
	e.scan(tv)
	if _, err := e.db.Exec(`UPDATE items SET title = 'Marvel''s Hawkeye', tmdb_id = 88329 WHERE kind = 'series'`); err != nil {
		t.Fatal(err)
	}
	e.write("tv/Hawkeye (2021)/Season 1/Hawkeye.S01E02.mkv", "a")
	e.write("tv/Hawkeye (2021)/Season 1/"+randomName, "a")
	e.scan(tv)
	sr := find(e.items(), "series")
	if len(sr) != 1 || sr[0].title != "Marvel's Hawkeye" {
		t.Fatalf("series: %+v", sr)
	}
	if c := e.count(`SELECT COUNT(*) FROM items WHERE kind = 'episode'`); c != 3 {
		t.Errorf("episodes = %d, want 3", c)
	}
}

// A matched series wins over an unrecognised one in the same folder.
func TestFolderSeriesPrefersRecognised(t *testing.T) {
	e := newEnv(t)
	tv := e.library("series", "tv")
	e.write("tv/Hawkeye (2021)/Season 1/Hawkeye.S01E01.mkv", "a")
	e.scan(tv)
	// The state the bug left: a second, unrecognised series that holds a
	// placeholder file of the folder, and more files than the right one.
	old := e.write("tv/Hawkeye (2021)/Season 1/old.mkv", "a")
	old2 := e.write("tv/Hawkeye (2021)/Season 1/old2.mkv", "a")
	if _, err := e.db.Exec(`INSERT INTO items(id, kind, library_id, title, status) VALUES(100, 'series', ?1, 'Hawkeye (2021)', 'unrecognized');
		INSERT INTO items(id, kind, parent_id, library_id, title, season) VALUES(101, 'season', 100, ?1, 'Season 0', 0);
		INSERT INTO items(id, kind, parent_id, library_id, title, season, episode, status) VALUES(102, 'episode', 101, ?1, 'old', 0, 0, 'unrecognized');
		INSERT INTO files(item_id, path, size, mtime) VALUES(102, ?2, 1, 0);
		INSERT INTO files(item_id, path, size, mtime) VALUES(102, ?3, 1, 0)`, tv, old, old2); err != nil {
		t.Fatal(err)
	}
	first := e.seriesOfFile("Hawkeye.S01E01.mkv")
	e.write("tv/Hawkeye (2021)/Specials/"+randomName, "a")
	e.scan(tv)
	if got := e.seriesOfFile(randomName); got != first {
		t.Errorf("placeholder in series %d, want %d", got, first)
	}
}

// Two shows in one top folder (a "Season 1" folder in the root) stay apart.
func TestSharedTopFolderKeepsSeriesApart(t *testing.T) {
	e := newEnv(t)
	tv := e.library("series", "tv")
	e.write("tv/Season 1/ShowA.S01E01.mkv", "a")
	e.write("tv/Season 1/ShowB.S01E01.mkv", "a")
	e.scan(tv)
	e.write("tv/Season 1/ShowA.S01E02.mkv", "a")
	e.scan(tv)
	if e.seriesOfFile("ShowA.S01E01.mkv") == e.seriesOfFile("ShowB.S01E01.mkv") {
		t.Fatal("two shows in one series")
	}
	if e.seriesOfFile("ShowA.S01E01.mkv") != e.seriesOfFile("ShowA.S01E02.mkv") {
		t.Fatal("ShowA split")
	}
}

func TestFolderSeriesAndSeasonFolder(t *testing.T) {
	for _, c := range []struct {
		rel, series string
		year        int
		season      int
	}{
		{"Hawkeye (2021)/Season 1/x.mkv", "Hawkeye", 2021, 1},
		{"Hawkeye (2021)/x.mkv", "Hawkeye", 2021, 0},
		{"The.Office.US.S02.1080p/extra.mkv", "The Office US", 0, 0},
		{"Show/Seizoen 3/Extras/x.mkv", "Show", 0, 3},
		{"Season 2/x.mkv", "Season 2", 0, 2},
		{"x.mkv", UnknownSeriesTitle, 0, 0},
	} {
		s, y := folderSeries(c.rel)
		if s != c.series || y != c.year {
			t.Errorf("folderSeries(%q) = %q %d, want %q %d", c.rel, s, y, c.series, c.year)
		}
		if n := seasonFolder(c.rel); n != c.season {
			t.Errorf("seasonFolder(%q) = %d, want %d", c.rel, n, c.season)
		}
	}
}
