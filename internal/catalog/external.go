package catalog

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/subs"
)

// ExternalBase is the first track index of an external subtitle: the track
// of record id has index ExternalBase+id. Embedded tracks are stream
// indices of one file, far below it.
const ExternalBase = 1000

// ExternalTrack is a subtitle record offered to clients as a text track.
type ExternalTrack struct {
	Track SubtitleTrack
	Sub   subs.Subtitle
}

// rank orders the candidates of one language: a corrected copy over a
// download over a sidecar, and a checked one over an unchecked one. One
// found out of sync comes last: it is only offered while there is nothing
// else in its language.
func rank(s subs.Subtitle) int {
	if s.Status == "out_of_sync" {
		return 0
	}
	r := map[string]int{"corrected": 3, "download": 2, "sidecar": 1}[s.Kind]
	if s.Status == "in_sync" || s.Status == "corrected" {
		r += 10
	}
	return r
}

// OfferedSubtitles picks the records clients get: nothing rejected,
// nothing that a corrected copy replaced, and per language (and
// forced-ness) the best one. One out of sync (the check could not fix it)
// is offered as unchecked until anything else in its language exists.
// Records without a language are all offered.
func OfferedSubtitles(all []subs.Subtitle) []subs.Subtitle {
	replaced := map[int64]bool{}
	for _, s := range all {
		if s.Kind == "corrected" && s.OriginID != nil && s.Status != "rejected" && s.Status != "out_of_sync" {
			replaced[*s.OriginID] = true
		}
	}
	type key struct {
		lang   string
		forced bool
	}
	best := map[key]subs.Subtitle{}
	var out []subs.Subtitle
	for _, s := range all {
		if s.Status == "rejected" || replaced[s.ID] {
			continue
		}
		if s.Language == "" {
			out = append(out, s)
			continue
		}
		k := key{s.Language, s.Forced}
		if b, ok := best[k]; !ok || rank(s) >= rank(b) {
			best[k] = s
		}
	}
	for _, s := range best {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b subs.Subtitle) int { return int(a.ID - b.ID) })
	return out
}

func externalCodec(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ass":
		return "ass"
	case ".ssa":
		return "ssa"
	case ".vtt":
		return "webvtt"
	}
	return "subrip"
}

// ExternalTracks lists the external subtitle tracks of a file as clients
// see them. embedded are the file's own tracks: an external track in the
// same language reuses their language code, so a language remembered by
// the client matches both. A record the server has not checked is titled
// "Niet gecontroleerd" (Dutch metadata language) or "Not checked"; one it
// found out of sync (the check could not fix it) "Niet synchroon" or "Not
// in sync". Both are Unchecked.
func (c *Catalog) ExternalTracks(ctx context.Context, fileID int64, embedded []SubtitleTrack) ([]ExternalTrack, error) {
	all, err := subs.NewStore(c.rd).ForFile(ctx, fileID)
	if err != nil || len(all) == 0 {
		return nil, err
	}
	notChecked, notInSync := "Not checked", "Not in sync"
	if c.MetadataLanguage != nil && strings.HasPrefix(strings.ToLower(c.MetadataLanguage(ctx)), "nl") {
		notChecked, notInSync = "Niet gecontroleerd", "Niet synchroon"
	}
	var out []ExternalTrack
	for _, s := range OfferedSubtitles(all) {
		lang := s.Language
		if l3 := subs.ISO3(lang); l3 != "" {
			lang = l3 // the form probes give, so a remembered language matches
		}
		for _, e := range embedded {
			if s.Language != "" && subs.ISO1(e.Language) == s.Language {
				lang = e.Language
				break
			}
		}
		t := SubtitleTrack{Index: ExternalBase + int(s.ID), Codec: externalCodec(s.Path), Language: lang, Forced: s.Forced}
		switch s.Status {
		case "unchecked":
			t.Title, t.Unchecked = notChecked, true
		case "out_of_sync":
			t.Title, t.Unchecked = notInSync, true
		}
		out = append(out, ExternalTrack{Track: t, Sub: s})
	}
	return out, nil
}
