// Package scan ontleedt bestandsnamen van films en afleveringen.
package scan

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Parsed is het resultaat van het ontleden van een bestandspad.
type Parsed struct {
	Title     string
	Year      int
	Season    int
	Episode   int
	IsEpisode bool
}

var (
	strongRe = regexp.MustCompile(`(?i)^(\d{3,4}p|\d{3,4}x\d{3,4}|4k|uhd|bluray|bdrip|brrip|web-?dl|webrip|web|hdtv|remux|x26[45]|h|hevc|avc|10bit|hdr10?|dv|dts(-?hd)?|truehd|atmos|ddp?\d*|aac\d*|ac3|flac|proper|repack)(-\w+)?$`)
	weakRe   = regexp.MustCompile(`^\d+(-\w+)?$`)
	seRe     = regexp.MustCompile(`(?i)s(\d{1,2})[ ._-]?e(\d{1,3})`)
	xRe      = regexp.MustCompile(`(?i)(?:^|[^\da-z])(\d{1,2})x(\d{1,3})(?:[^\da-z]|$)`)
	seasonRe = regexp.MustCompile(`(?i)^(?:season|seizoen|s)[ ._-]?(\d{1,2})$`)
	epOnlyRe = regexp.MustCompile(`(?i)^(?:e|ep|episode|aflevering)?[ ._-]?(\d{1,3})(?:[ ._-]|$)`)
)

func isStrong(tok string) bool { return strongRe.MatchString(tok) }
func isJunk(tok string) bool   { return isStrong(tok) || weakRe.MatchString(tok) }

func isYear(tok string) (int, bool) {
	if len(tok) != 4 {
		return 0, false
	}
	n, err := strconv.Atoi(tok)
	if err != nil || n < 1900 || n > 2099 {
		return 0, false
	}
	return n, true
}

func tokenize(s string) []string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case '.', '_', '(', ')', '[', ']':
			return ' '
		}
		if unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, s)
	toks := strings.Fields(s)
	for len(toks) > 0 && toks[0] == "-" {
		toks = toks[1:]
	}
	for len(toks) > 0 && toks[len(toks)-1] == "-" {
		toks = toks[:len(toks)-1]
	}
	return toks
}

// cleanTitle haalt titel en jaar uit een naam zonder extensie.
func cleanTitle(name string) (string, int) {
	toks := tokenize(name)
	year, yi := 0, -1
	for i := len(toks) - 1; i >= 1; i-- {
		y, ok := isYear(toks[i])
		if !ok {
			continue
		}
		junk := true
		for _, t := range toks[i+1:] {
			if !isJunk(t) {
				junk = false
				break
			}
		}
		if junk {
			year, yi = y, i
			break
		}
	}
	cut := len(toks)
	if yi >= 0 {
		cut = yi
	} else {
		for i := 1; i < len(toks); i++ {
			if isStrong(toks[i]) {
				cut = i
				break
			}
		}
	}
	toks = toks[:cut]
	for len(toks) > 0 && toks[len(toks)-1] == "-" {
		toks = toks[:len(toks)-1]
	}
	return strings.Join(toks, " "), year
}

func splitRel(rel string) (dirs []string, base string) {
	parts := strings.FieldsFunc(rel, func(r rune) bool { return r == '/' || r == '\\' })
	if len(parts) == 0 {
		return nil, ""
	}
	base = parts[len(parts)-1]
	base = strings.TrimSuffix(base, filepath.Ext(base))
	return parts[:len(parts)-1], base
}

// ParseMoviePath bepaalt titel en jaar van een filmbestand.
func ParseMoviePath(rel string) Parsed {
	dirs, base := splitRel(rel)
	title, year := cleanTitle(base)
	if len(dirs) > 0 {
		ft, fy := cleanTitle(dirs[len(dirs)-1])
		if fy > 0 && ft != "" && (year == 0 || looksRelease(base)) {
			return Parsed{Title: ft, Year: fy}
		}
	}
	return Parsed{Title: title, Year: year}
}

func looksRelease(base string) bool {
	if strings.ContainsRune(base, ' ') {
		return false
	}
	toks := tokenize(base)
	if len(toks) >= 3 {
		return true
	}
	for _, t := range toks {
		if isStrong(t) {
			return true
		}
	}
	return false
}

// ParseEpisodePath bepaalt serietitel, seizoen en aflevering.
func ParseEpisodePath(rel string) Parsed {
	dirs, base := splitRel(rel)
	season, episode := 0, 0
	prefix := ""
	found := false
	if m := seRe.FindStringSubmatchIndex(base); m != nil {
		season, _ = strconv.Atoi(base[m[2]:m[3]])
		episode, _ = strconv.Atoi(base[m[4]:m[5]])
		prefix, found = base[:m[0]], true
	} else if m := xRe.FindStringSubmatchIndex(base); m != nil {
		season, _ = strconv.Atoi(base[m[2]:m[3]])
		episode, _ = strconv.Atoi(base[m[4]:m[5]])
		prefix, found = base[:m[0]], true
	} else {
		for i := len(dirs) - 1; i >= 0; i-- {
			sm := seasonRe.FindStringSubmatch(dirs[i])
			if sm == nil {
				continue
			}
			if em := epOnlyRe.FindStringSubmatch(base); em != nil {
				season, _ = strconv.Atoi(sm[1])
				episode, _ = strconv.Atoi(em[1])
				found = true
			}
			break
		}
	}
	if !found || season == 0 && episode == 0 {
		p := ParseMoviePath(rel)
		return p
	}
	title, year := "", 0
	if len(dirs) > 0 && !seasonRe.MatchString(dirs[0]) {
		title, year = cleanTitle(dirs[0])
	}
	if title == "" {
		title, year = cleanTitle(prefix)
	}
	return Parsed{Title: title, Year: year, Season: season, Episode: episode, IsEpisode: true}
}
