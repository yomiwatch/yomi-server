package tmdb

import (
	"fmt"
	"testing"
)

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
	for _, c := range []struct{ lang, in, want string }{
		// Dutch metadata: Dutch and English articles.
		{"nl-NL", "De Avonden", "avonden"},
		{"nl-NL", "Het Diner", "diner"},
		{"nl-NL", "The Matrix", "matrix"},
		{"nl-NL", "A Quiet Place", "quiet place"},
		{"nl-NL", "Een Vlucht", "vlucht"},
		{"nl-NL", "Dune", "dune"},
		{"nl-NL", "Debbie", "debbie"},
		{"nl-NL", "the office", "office"},
		{"nl-NL", "Amélie", "amélie"},
		{"nl-NL", "Die Hard", "die hard"},
		{"en-US", "An American Tail", "american tail"},
		{"en-US", "I Am Legend", "i am legend"},
		{"en-US", "De Avonden", "de avonden"},
		{"de-DE", "Das Boot", "boot"},
		{"de-DE", "Die Hard", "hard"},
		{"de-DE", "Ein Herz und eine Seele", "herz und eine seele"},
		{"de-DE", "The Matrix", "matrix"},
		{"fr-FR", "Le Fabuleux Destin", "fabuleux destin"},
		{"fr-FR", "Les Choristes", "choristes"},
		{"fr-FR", "L'Odyssée", "odyssée"},
		{"fr-FR", "L’Odyssée", "odyssée"},
		{"es-ES", "El Laberinto del Fauno", "laberinto del fauno"},
		{"es-MX", "Los Otros", "otros"},
		{"it-IT", "Il Postino", "postino"},
		{"it-IT", "I Soliti Ignoti", "soliti ignoti"},
		{"it-IT", "Gli Infedeli", "infedeli"},
		{"pt-BR", "O Auto da Compadecida", "auto da compadecida"},
		{"pt-PT", "Os Maias", "maias"},
		{"ja-JP", "The Ring", "ring"},
		{"", "De Avonden", "de avonden"}, // no language: the default (English)
		{"", "The Matrix", "matrix"},
	} {
		if got := SortTitle(c.in, c.lang); got != c.want {
			t.Errorf("SortTitle(%q, %q) = %q, want %q", c.in, c.lang, got, c.want)
		}
	}
}

func TestRank(t *testing.T) {
	// TMDB's own order: the popular, loosely matching titles first.
	res := []Result{
		{ID: 1, Title: "Spring Breakers", Year: 2013},
		{ID: 2, Title: "Spring", Year: 2014},
		{ID: 3, Title: "Silent Spring", Year: 2019},
		{ID: 4, Title: "Spring", Year: 2019},
		{ID: 5, Title: "Lente", OriginalTitle: "Spring", Year: 2020},
	}
	ids := func(rs []Result) []int64 {
		var out []int64
		for _, r := range rs {
			out = append(out, r.ID)
		}
		return out
	}
	cases := []struct {
		name  string
		title string
		year  int
		want  []int64
	}{
		// Exact title and year, then title with year ±1, then the other
		// title matches; the rest keeps TMDB's order.
		{"title and year", "Spring", 2019, []int64{4, 5, 2, 1, 3}},
		{"title without year", "spring!", 0, []int64{2, 4, 5, 1, 3}},
		{"no title match keeps TMDB's order", "Breakers", 0, []int64{1, 2, 3, 4, 5}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ids(Rank(res, tc.title, tc.year))
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Fatalf("Rank(%q, %d) = %v, want %v", tc.title, tc.year, got, tc.want)
			}
		})
	}
	if ids(res)[0] != 1 {
		t.Fatal("Rank changed its input")
	}
}
