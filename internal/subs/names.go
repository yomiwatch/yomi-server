// Package subs keeps the subtitle files of media files: sidecars found next
// to a video, subtitles Yomi downloaded, and corrected copies.
package subs

import (
	"os"
	"path/filepath"
	"strings"
)

// Sidecar is a text subtitle file next to a video. Language is an ISO 639-1
// code, empty when the name has none.
type Sidecar struct {
	Path     string
	Language string
	Forced   bool
}

var sidecarExts = map[string]bool{".srt": true, ".ass": true, ".ssa": true, ".vtt": true}

// iso1 maps ISO 639-1 codes and the 3-letter codes (bibliographic and
// terminologic) of common languages to the 2-letter code.
var iso1 = map[string]string{}

func init() {
	for _, l := range []string{
		"ar ara", "bg bul", "cs ces cze", "da dan", "de deu ger", "el ell gre", "en eng", "es spa",
		"et est", "fa fas per", "fi fin", "fr fra fre", "he heb", "hi hin", "hr hrv", "hu hun",
		"id ind", "is isl ice", "it ita", "ja jpn", "ko kor", "lt lit", "lv lav", "nl nld dut",
		"no nor", "nb nob", "pl pol", "pt por", "ro ron rum", "ru rus", "sk slk slo", "sl slv",
		"sr srp", "sv swe", "th tha", "tr tur", "uk ukr", "vi vie", "zh zho chi", "ca cat",
	} {
		f := strings.Fields(l)
		for _, c := range f {
			iso1[c] = f[0]
		}
	}
}

// ISO1 returns the 2-letter code of a 2- or 3-letter language code, or ""
// when the code is unknown.
func ISO1(code string) string { return iso1[strings.ToLower(strings.TrimSpace(code))] }

// ParseSidecar reports whether candidate (a path) is a subtitle file of the
// video at videoPath: same folder, and Name.ext, Name.<lang>.ext,
// Name.forced.ext or Name.<lang>.forced.ext with Name the video's name
// without extension. ext is .srt, .ass, .ssa or .vtt, in any case. Only
// names are compared; nothing is read.
func ParseSidecar(videoPath, candidate string) (Sidecar, bool) {
	if filepath.Dir(candidate) != filepath.Dir(videoPath) {
		return Sidecar{}, false
	}
	vb := filepath.Base(videoPath)
	stem := strings.TrimSuffix(vb, filepath.Ext(vb))
	cb := filepath.Base(candidate)
	ext := strings.ToLower(filepath.Ext(cb))
	if !sidecarExts[ext] || !strings.HasPrefix(cb, stem) {
		return Sidecar{}, false
	}
	rest := strings.TrimSuffix(cb[len(stem):], cb[len(cb)-len(ext):])
	sc := Sidecar{Path: candidate}
	if rest == "" {
		return sc, true
	}
	if rest[0] != '.' {
		return Sidecar{}, false
	}
	parts := strings.Split(rest[1:], ".")
	if n := len(parts); n > 0 && strings.EqualFold(parts[n-1], "forced") {
		sc.Forced = true
		parts = parts[:n-1]
	}
	switch len(parts) {
	case 0:
	case 1:
		if sc.Language = ISO1(parts[0]); sc.Language == "" {
			return Sidecar{}, false
		}
	default:
		return Sidecar{}, false
	}
	return sc, true
}

// DiscoverSidecars lists the folder of videoPath and returns the subtitle
// files that belong to the video. It does not open any of them.
func DiscoverSidecars(videoPath string) ([]Sidecar, error) {
	dir := filepath.Dir(videoPath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Sidecar
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if sc, ok := ParseSidecar(videoPath, filepath.Join(dir, e.Name())); ok {
			out = append(out, sc)
		}
	}
	return out, nil
}
