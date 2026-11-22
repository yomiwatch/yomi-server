package tmdb

import "testing"

func TestPick(t *testing.T) {
	res := []Result{
		{ID: 1, Title: "Dune", Year: 1984, Popularity: 20},
		{ID: 2, Title: "Dune", Year: 2021, Popularity: 90},
		{ID: 3, Title: "Dune: Part Two", Year: 2024, Popularity: 150},
		{ID: 4, Title: "Duin", OriginalTitle: "Dune", Year: 2000, Popularity: 5},
	}
	cases := []struct {
		name  string
		title string
		year  int
		want  int64
		ok    bool
	}{
		{"exact title and year", "Dune", 1984, 1, true},
		{"case and punctuation", "dune.", 2021, 2, true},
		{"year plus one", "Dune", 2022, 2, true},
		{"year minus one", "Dune", 1983, 1, true},
		{"original title", "Dune", 2000, 4, true},
		{"without year: most popular with title", "Dune", 0, 2, true},
		{"no title match: most popular", "Something else", 1990, 3, true},
		{"title matches, year far off: most popular with title", "Dune", 1950, 2, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Pick(res, tc.title, tc.year)
			if ok != tc.ok || got.ID != tc.want {
				t.Fatalf("Pick = %d %v, want %d %v", got.ID, ok, tc.want, tc.ok)
			}
		})
	}
	if _, ok := Pick(nil, "Dune", 2021); ok {
		t.Fatal("no results must give unrecognized")
	}
}

func TestSortTitle(t *testing.T) {
	// Dutch titles: Dutch articles are stripped too (metadata is nl-NL).
	for in, want := range map[string]string{
		"De Avonden":    "avonden",
		"Het Diner":     "diner",
		"The Matrix":    "matrix",
		"A Quiet Place": "quiet place",
		"Een Vlucht":    "vlucht",
		"Dune":          "dune",
		"Debbie":        "debbie",
		"the office":    "office",
		"Amélie":        "amélie",
	} {
		if got := SortTitle(in); got != want {
			t.Errorf("SortTitle(%q) = %q, want %q", in, got, want)
		}
	}
}
