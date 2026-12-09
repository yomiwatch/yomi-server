// Package trackpref resolves which audio and subtitle track to play from a
// language preference.
package trackpref

import (
	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/subs"
)

// Pref is what to play: from a per-title choice or the profile.
type Pref struct {
	AudioLanguage    string // "" = Original (the file's default track)
	SubtitleMode     string // "off", "always", "foreign"
	SubtitleLanguage string
}

// Choice is the resolved tracks.
type Choice struct {
	AudioIndex    int // -1 when the file has no audio
	SubtitleIndex int // -1 = none
}

// SameLanguage reports whether two language codes (2- or 3-letter) are the
// same language. "no" matches "nb" and "nn" both ways. Empty or unknown
// codes never match.
func SameLanguage(a, b string) bool {
	x, y := subs.ISO1(a), subs.ISO1(b)
	if x == "" || y == "" {
		return false
	}
	if x == y {
		return true
	}
	return x == "no" && (y == "nb" || y == "nn") || y == "no" && (x == "nb" || x == "nn")
}

// Resolve picks the audio and subtitle track for a preference. The audio
// track is never -1 unless the file has no audio: a missing language falls
// back to the file's default track, else the first.
func Resolve(audio []catalog.AudioTrack, subtitles []catalog.SubtitleTrack, p Pref) Choice {
	c := Choice{AudioIndex: -1, SubtitleIndex: -1}
	var chosen *catalog.AudioTrack
	if p.AudioLanguage != "" {
		for i := range audio {
			if !SameLanguage(audio[i].Language, p.AudioLanguage) {
				continue
			}
			if chosen == nil || audio[i].Default && !chosen.Default {
				chosen = &audio[i]
			}
		}
	}
	if chosen == nil {
		for i := range audio {
			if audio[i].Default {
				chosen = &audio[i]
				break
			}
		}
	}
	if chosen == nil && len(audio) > 0 {
		chosen = &audio[0]
	}
	if chosen != nil {
		c.AudioIndex = chosen.Index
	}

	switch p.SubtitleMode {
	case "always":
	case "foreign":
		// Untagged audio counts as foreign; no audio has nothing to understand.
		if chosen != nil && SameLanguage(chosen.Language, p.SubtitleLanguage) {
			return c
		}
	default:
		return c
	}
	// Rank: image +4, forced +2, unchecked +1, lowest wins; so text before
	// image, then non-forced before forced (forced text beats non-forced
	// image), then a subtitle the server found in sync (or an embedded one)
	// before one it has not (yet), and file order breaks ties.
	// External tracks (index >= catalog.ExternalBase) are text tracks.
	best, bestRank := -1, 0
	for i, s := range subtitles {
		if !SameLanguage(s.Language, p.SubtitleLanguage) {
			continue
		}
		rank := 0
		if s.Image {
			rank += 4
		}
		if s.Forced {
			rank += 2
		}
		if s.Unchecked {
			rank++
		}
		if best < 0 || rank < bestRank {
			best, bestRank = i, rank
		}
	}
	if best >= 0 {
		c.SubtitleIndex = subtitles[best].Index
	}
	return c
}
