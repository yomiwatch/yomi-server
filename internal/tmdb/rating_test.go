package tmdb

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/db"
)

func TestCertificationAge(t *testing.T) {
	cases := []struct {
		country, cert string
		age           int
		ok            bool
	}{
		{"NL", "AL", 0, true},
		{"NL", "6", 6, true},
		{"NL", "9", 9, true},
		{"NL", "12", 12, true},
		{"NL", "14", 14, true},
		{"NL", "16", 16, true},
		{"NL", "18", 18, true},
		{"nl", " al ", 0, true},
		{"NL", "", 0, false},
		{"NL", "NR", 0, false},
		{"NL", "PG-13", 0, false},
		{"US", "G", 0, true},
		{"US", "PG", 10, true},
		{"US", "PG-13", 13, true},
		{"US", "R", 17, true},
		{"US", "NC-17", 18, true},
		{"US", "TV-Y", 0, true},
		{"US", "TV-Y7", 7, true},
		{"US", "TV-G", 0, true},
		{"US", "TV-PG", 10, true},
		{"US", "TV-14", 14, true},
		{"US", "TV-MA", 17, true},
		{"US", "NR", 0, false},
		{"US", "", 0, false},
		{"US", "12", 0, false},
		{"GB", "U", 0, true},
		{"GB", "PG", 8, true},
		{"GB", "12A", 12, true},
		{"GB", "12", 12, true},
		{"GB", "15", 15, true},
		{"GB", "18", 18, true},
		{"GB", "R18", 18, true},
		{"DE", "0", 0, true},
		{"DE", "6", 6, true},
		{"DE", "12", 12, true},
		{"DE", "16", 16, true},
		{"DE", "18", 18, true},
		{"DE", "PG-13", 0, false},
		{"FR", "U", 0, true},
		{"FR", "TP", 0, true},
		{"FR", "10", 10, true},
		{"FR", "12", 12, true},
		{"FR", "16", 16, true},
		{"FR", "18", 18, true},
		{"FR", "-12", 12, true},
		{"BE", "AL", 0, true},
		{"BE", "KT", 0, true},
		{"BE", "6", 6, true},
		{"BE", "12", 12, true},
		{"BE", "16", 16, true},
		{"BE", "KNT", 16, true},
		{"BE", "KT/EA", 0, true},
		{"BE", "KNT/ENA", 16, true},
		{"BE", "EA", 0, true},
		{"BE", "kt / ea", 0, true},
		{"BE", "18", 18, true},
		{"SE", "15", 0, false},
	}
	for _, c := range cases {
		age, ok := CertificationAge(c.country, c.cert)
		if age != c.age || ok != c.ok {
			t.Errorf("CertificationAge(%q, %q) = %d, %v; want %d, %v", c.country, c.cert, age, ok, c.age, c.ok)
		}
	}
}

func TestRatingSystems(t *testing.T) {
	var countries []string
	for _, sys := range RatingSystems() {
		countries = append(countries, sys.Country)
		if sys.Name == "" || len(sys.Levels) < 2 {
			t.Errorf("%s: %+v", sys.Country, sys)
		}
		// Levels go up in age, one label per age, from 0 to 18.
		for i, l := range sys.Levels {
			if l.Label == "" || i > 0 && l.Age <= sys.Levels[i-1].Age {
				t.Errorf("%s: levels %+v", sys.Country, sys.Levels)
			}
		}
		if sys.Levels[0].Age != 0 || sys.Levels[len(sys.Levels)-1].Age != 18 {
			t.Errorf("%s: levels %+v", sys.Country, sys.Levels)
		}
		// Every certification maps to the age of one of the levels.
		for cert, age := range sys.certs {
			if !slices.ContainsFunc(sys.Levels, func(l RatingLevel) bool { return l.Age == age }) {
				t.Errorf("%s: certification %q has age %d without a level", sys.Country, cert, age)
			}
		}
	}
	if fmt.Sprint(countries) != "[NL US GB DE FR BE]" {
		t.Fatalf("countries %v", countries)
	}
	if got := fmt.Sprint(RatingAges()); got != "[0 6 7 8 9 10 12 13 14 15 16 17 18]" {
		t.Fatalf("RatingAges() = %s", got)
	}
	if !SupportedRatingCountry("GB") || SupportedRatingCountry("gb") || SupportedRatingCountry("SE") {
		t.Fatal("SupportedRatingCountry")
	}
	// The returned systems are copies.
	RatingSystems()[0].Levels[0].Label = "x"
	if RatingSystems()[0].Levels[0].Label != "AL" {
		t.Fatal("RatingSystems returns shared levels")
	}
}

// A certification of another country is converted to the lowest level of
// the selected system at or above its age.
func TestConvertAge(t *testing.T) {
	cases := []struct {
		country string
		age     int
		want    int
	}{
		{"NL", 0, 0}, {"NL", 7, 9}, {"NL", 10, 12}, {"NL", 13, 14}, {"NL", 17, 18}, {"NL", 18, 18},
		{"DE", 10, 12}, {"DE", 14, 16}, {"GB", 13, 15}, {"US", 9, 10}, {"US", 16, 17},
	}
	for _, c := range cases {
		sys, _ := lookupSystem(c.country)
		if got := sys.convert(c.age); got != c.want {
			t.Errorf("%s convert(%d) = %d, want %d", c.country, c.age, got, c.want)
		}
	}
}

type releaseDate struct {
	Certification string `json:"certification"`
	Type          int    `json:"type"`
}

type releaseCountry struct {
	Country string        `json:"iso_3166_1"`
	Dates   []releaseDate `json:"release_dates"`
}

func releaseDates(cs ...releaseCountry) map[string]any {
	return map[string]any{"results": cs}
}

func wantRating(t *testing.T, what string, got *int, err error, want *int) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	switch {
	case got == nil && want == nil:
	case got == nil || want == nil || *got != *want:
		t.Fatalf("%s: rating = %v, want %v", what, fmtRating(got), fmtRating(want))
	}
}

func fmtRating(p *int) any {
	if p == nil {
		return "nil"
	}
	return *p
}

func ptr(n int) *int { return &n }

func TestMovieRatingPrefersNL(t *testing.T) {
	f := newFakeTMDB(t)
	c := newTestClient(f, nil)
	ctx := context.Background()
	const path = "/movie/42/release_dates"

	f.set(path, "", releaseDates(
		releaseCountry{"US", []releaseDate{{"R", 3}}},
		releaseCountry{"NL", []releaseDate{{"16", 4}, {"12", 3}}},
	))
	r, err := c.MovieRating(ctx, 42, "NL")
	wantRating(t, "NL type 3 and US R", r, err, ptr(12))
	if q := f.last(path).URL.Query(); q.Has("language") {
		t.Fatalf("rating request has a language: %v", q)
	}

	f.set(path, "", releaseDates(
		releaseCountry{"NL", []releaseDate{{"", 3}, {"9", 5}}},
	))
	r, err = c.MovieRating(ctx, 42, "NL")
	wantRating(t, "NL without type 3 certification", r, err, ptr(9))

	f.set(path, "", releaseDates(
		releaseCountry{"DE", []releaseDate{{"12", 3}}},
		releaseCountry{"US", []releaseDate{{"PG-13", 3}}},
	))
	r, err = c.MovieRating(ctx, 42, "NL")
	wantRating(t, "only US PG-13 (13): NL 14", r, err, ptr(14))

	f.set(path, "", releaseDates(
		releaseCountry{"NL", []releaseDate{{"", 3}}},
		releaseCountry{"US", []releaseDate{{"NR", 3}}},
	))
	r, err = c.MovieRating(ctx, 42, "NL")
	wantRating(t, "nothing usable", r, err, nil)

	f.set(path, "", releaseDates())
	r, err = c.MovieRating(ctx, 42, "NL")
	wantRating(t, "no results", r, err, nil)

	r, err = c.MovieRating(ctx, 43, "NL") // 404
	if err == nil || !IsNotFound(err) || r != nil {
		t.Fatalf("unknown movie: %v, %v", fmtRating(r), err)
	}
}

func TestTVRating(t *testing.T) {
	f := newFakeTMDB(t)
	c := newTestClient(f, nil)
	ctx := context.Background()
	const path = "/tv/7/content_ratings"
	rating := func(country, r string) map[string]string {
		return map[string]string{"iso_3166_1": country, "rating": r}
	}

	f.set(path, "", map[string]any{"results": []any{rating("US", "TV-MA"), rating("NL", "AL")}})
	r, err := c.TVRating(ctx, 7, "NL")
	wantRating(t, "NL AL", r, err, ptr(0))
	if q := f.last(path).URL.Query(); q.Has("language") {
		t.Fatalf("rating request has a language: %v", q)
	}

	f.set(path, "", map[string]any{"results": []any{rating("DE", "16"), rating("US", "TV-14")}})
	r, err = c.TVRating(ctx, 7, "NL")
	wantRating(t, "only US TV-14", r, err, ptr(14))

	f.set(path, "", map[string]any{"results": []any{rating("NL", ""), rating("US", "TV-PG")}})
	r, err = c.TVRating(ctx, 7, "NL")
	wantRating(t, "empty NL, US TV-PG (10): NL 12", r, err, ptr(12))

	f.set(path, "", map[string]any{"results": []any{rating("GB", "15")}})
	r, err = c.TVRating(ctx, 7, "NL")
	wantRating(t, "nothing usable", r, err, nil)
}

func TestRatingOfSelectedCountry(t *testing.T) {
	f := newFakeTMDB(t)
	c := newTestClient(f, nil)
	ctx := context.Background()
	f.set("/movie/42/release_dates", "", releaseDates(
		releaseCountry{"US", []releaseDate{{"R", 3}}},
		releaseCountry{"NL", []releaseDate{{"16", 3}}},
		releaseCountry{"DE", []releaseDate{{"18", 3}}},
		releaseCountry{"GB", []releaseDate{{"15", 3}}},
	))
	for country, want := range map[string]int{"NL": 16, "US": 17, "DE": 18, "GB": 15, "BE": 18 /* US R (17) */, "FR": 18} {
		r, err := c.MovieRating(ctx, 42, country)
		wantRating(t, "movie in "+country, r, err, ptr(want))
	}
	rating := func(country, r string) map[string]string {
		return map[string]string{"iso_3166_1": country, "rating": r}
	}
	f.set("/tv/7/content_ratings", "", map[string]any{"results": []any{rating("US", "TV-14"), rating("DE", "12")}})
	for country, want := range map[string]int{"DE": 12, "US": 14, "NL": 14, "GB": 15} {
		r, err := c.TVRating(ctx, 7, country)
		wantRating(t, "series in "+country, r, err, ptr(want))
	}
}

// The database accepts exactly the ages of the rating systems: as item
// ratings all of them, as profile limits all but 0 and 18.
func TestDatabaseAcceptsRatingAges(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`INSERT INTO libraries(id, kind, path) VALUES(1, 'movies', '/m')`); err != nil {
		t.Fatal(err)
	}
	ages := RatingAges()
	for age := -1; age <= 19; age++ {
		_, err := d.Exec(`INSERT INTO items(kind, library_id, title, rating, rating_override) VALUES('movie', 1, 'x', ?, ?)`, age, age)
		if want := slices.Contains(ages, age); (err == nil) != want {
			t.Errorf("item rating %d: err %v, want accepted %v", age, err, want)
		}
		_, err = d.Exec(`INSERT INTO profiles(name, max_age) VALUES('p', ?)`, age)
		if want := slices.Contains(ProfileAges(), age); (err == nil) != want {
			t.Errorf("profile max_age %d: err %v, want accepted %v", age, err, want)
		}
	}
	if fmt.Sprint(ProfileAges()) != "[6 7 8 9 10 12 13 14 15 16 17]" {
		t.Fatalf("ProfileAges() = %v", ProfileAges())
	}
}

func TestLimitAges(t *testing.T) {
	for country, want := range map[string][]int{
		"NL": {6, 9, 12, 14, 16},
		"US": {7, 10, 13, 14, 17},
		"GB": {8, 12, 15},
		"XX": nil,
	} {
		if got := LimitAges(country); !slices.Equal(got, want) {
			t.Errorf("LimitAges(%q) = %v, want %v", country, got, want)
		}
		for _, a := range LimitAges(country) {
			if !slices.Contains(ProfileAges(), a) {
				t.Errorf("LimitAges(%q) has %d, not a valid profile age", country, a)
			}
		}
	}
	if sys, ok := RatingSystemOf("NL"); !ok || sys.Name != "Kijkwijzer" || len(sys.Levels) != 7 {
		t.Fatalf("RatingSystemOf(NL) = %+v, %v", sys, ok)
	}
}

func TestRatingLabel(t *testing.T) {
	for _, c := range []struct {
		country string
		age     int
		want    string
	}{
		{"NL", 12, "12"},
		{"NL", 13, "12"},
		{"NL", 0, "AL"},
		{"US", 13, "PG-13"},
		{"US", 0, "G / TV-Y / TV-G"},
		{"XX", 12, ""},
	} {
		if got := RatingLabel(c.country, c.age); got != c.want {
			t.Errorf("RatingLabel(%q, %d) = %q, want %q", c.country, c.age, got, c.want)
		}
	}
}
