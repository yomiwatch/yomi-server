package segments

import (
	"regexp"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/probe"
)

var chapterTitles = map[string]Kind{
	"intro": KindIntro, "opening": KindIntro, "op": KindIntro, "opening credits": KindIntro,
	"title sequence": KindIntro, "generique": KindIntro,
	"recap": KindRecap, "previously": KindRecap, "previously on": KindRecap, "eerder": KindRecap,
	"samenvatting": KindRecap,
	"credits":      KindCredits, "end credits": KindCredits, "ending": KindCredits, "ed": KindCredits,
	"outro": KindCredits, "aftiteling": KindCredits,
	"preview": KindPreview, "next time": KindPreview, "next episode": KindPreview,
	"volgende keer": KindPreview,
}

var chapterNumbering = regexp.MustCompile(`^\d+\s*[-.:)]?\s+`)

// chapterKind maps a chapter title to a segment kind; ok is false when the
// title is not one of the known names.
func chapterKind(title string) (Kind, bool) {
	t := strings.ToLower(strings.TrimSpace(title))
	t = strings.TrimSpace(strings.TrimSuffix(t, ":"))
	k, ok := chapterTitles[t]
	if ok {
		return k, true
	}
	t = strings.TrimSpace(chapterNumbering.ReplaceAllString(t, ""))
	k, ok = chapterTitles[t]
	return k, ok
}

// FromChapters turns chapters whose title names a segment into certain
// segments. A chapter running to within 1 s of the last chapter's end gets
// no end (the end of the file).
func FromChapters(chs []probe.Chapter) []Segment {
	var fileEnd float64
	for _, c := range chs {
		if c.EndS > fileEnd {
			fileEnd = c.EndS
		}
	}
	var out []Segment
	for _, c := range chs {
		k, ok := chapterKind(c.Title)
		if !ok {
			continue
		}
		s := Segment{Kind: k, StartS: c.StartS, Certain: true, Source: SourceChapters}
		if !(c.EndS > c.StartS && fileEnd-c.EndS < 1) {
			e := c.EndS
			s.EndS = &e
		}
		out = append(out, s)
	}
	return out
}
