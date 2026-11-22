package tmdb

import (
	"context"
	"testing"
)

func TestKijkwijzer(t *testing.T) {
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
		{"US", "G", 0, true},
		{"US", "PG", 6, true},
		{"US", "PG-13", 12, true},
		{"US", "R", 16, true},
		{"US", "NC-17", 18, true},
		{"US", "TV-Y", 0, true},
		{"US", "TV-Y7", 6, true},
		{"US", "TV-G", 0, true},
		{"US", "TV-PG", 9, true},
		{"US", "TV-14", 14, true},
		{"US", "TV-MA", 16, true},
		{"US", "NR", 0, false},
		{"US", "", 0, false},
		{"NL", "", 0, false},
		{"NL", "NR", 0, false},
		{"NL", "PG-13", 0, false},
		{"US", "12", 0, false},
		{"DE", "PG-13", 0, false},
		{"DE", "12", 0, false},
	}
	for _, c := range cases {
		age, ok := Kijkwijzer(c.country, c.cert)
		if age != c.age || ok != c.ok {
			t.Errorf("Kijkwijzer(%q, %q) = %d, %v; want %d, %v", c.country, c.cert, age, ok, c.age, c.ok)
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
	r, err := c.MovieRating(ctx, 42)
	wantRating(t, "NL type 3 and US R", r, err, ptr(12))
	if q := f.last(path).URL.Query(); q.Has("language") {
		t.Fatalf("rating request has a language: %v", q)
	}

	f.set(path, "", releaseDates(
		releaseCountry{"NL", []releaseDate{{"", 3}, {"9", 5}}},
	))
	r, err = c.MovieRating(ctx, 42)
	wantRating(t, "NL without type 3 certification", r, err, ptr(9))

	f.set(path, "", releaseDates(
		releaseCountry{"DE", []releaseDate{{"12", 3}}},
		releaseCountry{"US", []releaseDate{{"PG-13", 3}}},
	))
	r, err = c.MovieRating(ctx, 42)
	wantRating(t, "only US PG-13", r, err, ptr(12))

	f.set(path, "", releaseDates(
		releaseCountry{"NL", []releaseDate{{"", 3}}},
		releaseCountry{"US", []releaseDate{{"NR", 3}}},
	))
	r, err = c.MovieRating(ctx, 42)
	wantRating(t, "nothing usable", r, err, nil)

	f.set(path, "", releaseDates())
	r, err = c.MovieRating(ctx, 42)
	wantRating(t, "no results", r, err, nil)

	r, err = c.MovieRating(ctx, 43) // 404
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
	r, err := c.TVRating(ctx, 7)
	wantRating(t, "NL AL", r, err, ptr(0))
	if q := f.last(path).URL.Query(); q.Has("language") {
		t.Fatalf("rating request has a language: %v", q)
	}

	f.set(path, "", map[string]any{"results": []any{rating("DE", "16"), rating("US", "TV-14")}})
	r, err = c.TVRating(ctx, 7)
	wantRating(t, "only US TV-14", r, err, ptr(14))

	f.set(path, "", map[string]any{"results": []any{rating("NL", ""), rating("US", "TV-PG")}})
	r, err = c.TVRating(ctx, 7)
	wantRating(t, "empty NL, US TV-PG", r, err, ptr(9))

	f.set(path, "", map[string]any{"results": []any{rating("GB", "15")}})
	r, err = c.TVRating(ctx, 7)
	wantRating(t, "nothing usable", r, err, nil)
}
