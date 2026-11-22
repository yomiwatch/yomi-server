package tmdb

import (
	"strings"
	"unicode"
)

// Pick chooses the best search result for title and year: exact title and
// year, then title with year ±1, then the most popular result with the
// right title, and otherwise the most popular result. Titles are compared
// without case and punctuation, against both the localised and the
// original title. No results → false (unrecognized).
func Pick(results []Result, title string, year int) (Result, bool) {
	if len(results) == 0 {
		return Result{}, false
	}
	want := normalize(title)
	titleMatch := func(r Result) bool {
		return want != "" && (normalize(r.Title) == want || normalize(r.OriginalTitle) == want)
	}
	tiers := []func(Result) bool{
		func(r Result) bool { return year > 0 && titleMatch(r) && r.Year == year },
		func(r Result) bool { return year > 0 && titleMatch(r) && r.Year != 0 && abs(r.Year-year) <= 1 },
		titleMatch,
		func(Result) bool { return true },
	}
	for _, ok := range tiers {
		var best Result
		found := false
		for _, r := range results {
			if ok(r) && (!found || r.Popularity > best.Popularity) {
				best, found = r, true
			}
		}
		if found {
			return best, true
		}
	}
	return Result{}, false
}

func normalize(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		case r == '&':
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString("and")
			space = true
		default:
			space = true
		}
	}
	return b.String()
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// articles are leading articles ignored when sorting: Dutch ("de", "het",
// "een", the metadata language) and English.
var articles = []string{"de ", "het ", "the ", "a ", "een "}

// SortTitle returns the sort title: lower case, without a leading article.
func SortTitle(title string) string {
	s := strings.ToLower(strings.TrimSpace(title))
	for _, a := range articles {
		if strings.HasPrefix(s, a) && len(s) > len(a) {
			return strings.TrimSpace(s[len(a):])
		}
	}
	return s
}
