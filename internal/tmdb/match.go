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
	for _, ok := range matchTiers(title, year) {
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

// matchTiers are the rules Pick and Rank apply in order: exact title and
// year, title with year ±1, title alone, anything.
func matchTiers(title string, year int) []func(Result) bool {
	want := normalize(title)
	titleMatch := func(r Result) bool {
		return want != "" && (normalize(r.Title) == want || normalize(r.OriginalTitle) == want)
	}
	return []func(Result) bool{
		func(r Result) bool { return year > 0 && titleMatch(r) && r.Year == year },
		func(r Result) bool { return year > 0 && titleMatch(r) && r.Year != 0 && abs(r.Year-year) <= 1 },
		titleMatch,
		func(Result) bool { return true },
	}
}

// Rank orders search results for someone choosing by hand: by the same
// tiers as Pick, so an exact title (and year) comes first, and within a
// tier in TMDB's order. It returns a new slice.
func Rank(results []Result, title string, year int) []Result {
	out := make([]Result, 0, len(results))
	used := make([]bool, len(results))
	for _, ok := range matchTiers(title, year) {
		for i, r := range results {
			if !used[i] && ok(r) {
				out = append(out, r)
				used[i] = true
			}
		}
	}
	return out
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

// articles are the leading articles ignored when sorting, by language
// (ISO 639-1) of the metadata. English ones always count (titles that TMDB
// has only in English); those of Dutch, the default metadata language,
// also when the language is unknown. An article ending in an apostrophe
// is elided: it is followed directly by the word ("l'odyssée").
var articles = map[string][]string{
	"en": {"the ", "an ", "a "},
	"nl": {"de ", "het ", "een "},
	"de": {"der ", "die ", "das ", "ein ", "eine "},
	"fr": {"les ", "le ", "la ", "l'", "une ", "un "},
	"es": {"los ", "las ", "el ", "la ", "una ", "un "},
	"it": {"gli ", "il ", "lo ", "la ", "le ", "i ", "l'", "una ", "uno ", "un "},
	"pt": {"os ", "as ", "o ", "a ", "uma ", "um "},
}

// SortTitle returns the sort title for a title in metadata language lang
// (e.g. "de-DE"; "" for the default): lower case, without a leading
// article of that language or English.
func SortTitle(title, lang string) string {
	s := strings.ToLower(strings.TrimSpace(title))
	s = strings.ReplaceAll(s, "’", "'")
	l := imageLanguage(lang)
	if l == "" {
		l = imageLanguage(DefaultLanguage)
	}
	for _, list := range [][]string{articles[l], articles["en"]} {
		for _, a := range list {
			if strings.HasPrefix(s, a) && len(s) > len(a) {
				return strings.TrimSpace(s[len(a):])
			}
		}
	}
	return s
}
