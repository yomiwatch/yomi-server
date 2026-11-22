package scan

import "testing"

func TestParseMoviePath(t *testing.T) {
	tests := []struct {
		rel   string
		title string
		year  int
	}{
		{"Dune (2021)/Dune.2021.2160p.UHD.BluRay.x265-GROUP.mkv", "Dune", 2021},
		{"Dune (2021)\\Dune.2021.2160p.UHD.BluRay.x265-GROUP.mkv", "Dune", 2021},
		{"The.Odyssey.2026.1080p.WEB-DL.mkv", "The Odyssey", 2026},
		{"2001 A Space Odyssey (1968).mkv", "2001 A Space Odyssey", 1968},
		{"Amélie (2001).mkv", "Amélie", 2001},
		{"loosefile.mkv", "loosefile", 0},
		{"Movies/Blade_Runner_2049_2017_1080p_BluRay_DDP5.1_x264-GRP.mkv", "Blade Runner 2049", 2017},
		{"Movies/Dune (2021)/movie.mkv", "Dune", 2021},
		{"Some.Movie.1080p.BluRay.x264-GRP.mkv", "Some Movie", 0},
		{"1917.mkv", "1917", 0},
		{"  Spaced   Out  (1999) .mkv", "Spaced Out", 1999},
		{"Dune.2021.1080p.AMZN.WEB-DL.DDP5.1.H.264-GRP.mkv", "Dune", 2021},
		{"Dune.2021.1080p.BluRay.DTS-HD.MA.5.1.x264-GRP.mkv", "Dune", 2021},
		{"Dune.2021.EXTENDED.2160p.BluRay.mkv", "Dune", 2021},
		{"Movie.2019.MULTI.1080p.mkv", "Movie", 2019},
		{"1917 (2019).mkv", "1917", 2019},
		{"Blade Runner 2049 (2017).mkv", "Blade Runner 2049", 2017},
		{"The Web.mkv", "The Web", 0},
		{"The Proper Man.mkv", "The Proper Man", 0},
		{"Some.Movie.1080p.WEB-DL.mkv", "Some Movie", 0},
		{"", "", 0},
	}
	for _, tt := range tests {
		got := ParseMoviePath(tt.rel)
		if got.Title != tt.title || got.Year != tt.year || got.IsEpisode {
			t.Errorf("ParseMoviePath(%q) = %+v, want %q/%d", tt.rel, got, tt.title, tt.year)
		}
	}
}

func TestParseEpisodePath(t *testing.T) {
	tests := []struct {
		rel     string
		title   string
		season  int
		episode int
		isEp    bool
	}{
		{"MobLand/Season 01/MobLand - S01E04 - Titel.mkv", "MobLand", 1, 4, true},
		{"MobLand/MobLand.S01E04.1080p.mkv", "MobLand", 1, 4, true},
		// Dutch folder name ("Seizoen" = season) is recognised too.
		{"The Rings of Power/Seizoen 2/03.mkv", "The Rings of Power", 2, 3, true},
		{"Show/s2e10.mkv", "Show", 2, 10, true},
		{"Show/Show.1x04.mkv", "Show", 1, 4, true},
		{"Flat.Show.S03E12.720p.mkv", "Flat Show", 3, 12, true},
		{"Show/S01/Show S01E01E02.mkv", "Show", 1, 1, true},
		{"Show/S02/05.mkv", "Show", 2, 5, true},
		{"Show\\Season 1\\Show.S01E02.mkv", "Show", 1, 2, true},
		{"Show/Show.1920x1080.mkv", "Show", 0, 0, false},
		{"loosefile.mkv", "loosefile", 0, 0, false},
		{"Show.S01.1080p.BluRay/Show.S01E02.mkv", "Show", 1, 2, true},
		{"Season 1/02.mkv", "", 0, 0, false},
		{"S01E04.mkv", "", 0, 0, false},
		{"Doctor Who (2005)/Season 1/Doctor.Who.S01E01.mkv", "Doctor Who", 1, 1, true},
		{"Show/S01E100.mkv", "Show", 1, 100, true},
		{"", "", 0, 0, false},
	}
	for _, tt := range tests {
		got := ParseEpisodePath(tt.rel)
		if got.Title != tt.title || got.Season != tt.season || got.Episode != tt.episode || got.IsEpisode != tt.isEp {
			t.Errorf("ParseEpisodePath(%q) = %+v, want %q S%d E%d ep=%v", tt.rel, got, tt.title, tt.season, tt.episode, tt.isEp)
		}
	}
}

func TestParseEpisodeYear(t *testing.T) {
	got := ParseEpisodePath("Doctor Who (2005)/Season 1/Doctor.Who.S01E01.mkv")
	if got.Year != 2005 {
		t.Errorf("year = %d, want 2005", got.Year)
	}
}
