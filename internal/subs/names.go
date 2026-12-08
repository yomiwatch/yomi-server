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
	// Mtime is the file's modification time (unix seconds). The scanner
	// fills it from its walk; when 0, SyncSidecars stats the file.
	Mtime int64
}

var sidecarExts = map[string]bool{".srt": true, ".ass": true, ".ssa": true, ".vtt": true}

// iso1 maps ISO 639-1 codes and the 3-letter codes (bibliographic and
// terminologic) of common languages to the 2-letter code.
var iso1 = map[string]string{}

// iso3 maps a 2-letter code to its ISO 639-2/T code.
var iso3 = map[string]string{}

func init() {
	for _, l := range []string{
		"ar ara", "bg bul", "cs ces cze", "da dan", "de deu ger", "el ell gre", "en eng", "es spa",
		"et est", "fa fas per", "fi fin", "fr fra fre", "he heb", "hi hin", "hr hrv", "hu hun",
		"id ind", "is isl ice", "it ita", "ja jpn", "ko kor", "lt lit", "lv lav", "nl nld dut",
		"no nor", "nb nob", "nn nno", "pl pol", "pt por", "ro ron rum", "ru rus", "sk slk slo", "sl slv",
		"sr srp", "sv swe", "th tha", "tr tur", "uk ukr", "vi vie", "zh zho chi", "ca cat",
	} {
		f := strings.Fields(l)
		iso3[f[0]] = f[1]
		for _, c := range f {
			iso1[c] = f[0]
		}
	}
}

// IsSubtitleExt reports whether ext (lower case, with dot) is a subtitle extension.
func IsSubtitleExt(ext string) bool { return sidecarExts[ext] }

// ISO3 returns the 3-letter ISO 639-2/T code (nld, eng, ...) of a 2- or
// 3-letter language code, or "" when the code is unknown.
func ISO3(code string) string { return iso3[ISO1(code)] }

// ISO1 returns the 2-letter code of a 2- or 3-letter language code, or ""
// when the code is unknown.
func ISO1(code string) string { return iso1[strings.ToLower(strings.TrimSpace(code))] }

// ParseSidecar reports whether candidate (a path) is a subtitle file of the
// video at videoPath: same folder, and Name.ext, Name.<lang>.ext,
// Name.forced.ext or Name.<lang>.forced.ext with Name the video's name
// without extension (compared case-insensitively). ext is .srt, .ass, .ssa
// or .vtt, in any case. <lang> is a 2- or 3-letter code, optionally with a
// region or script (pt-BR, en_US, zh-Hans), which maps to the base language.
// A trailing .sdh, .cc or .hi marker (Name.en.sdh.srt) is ignored on
// purpose: such a track counts as a normal track of its language. A lone
// ".hi" is Hindi. Only names are compared; nothing is read.
//
// Two videos with the same name and different extensions (A.mkv, A.mp4)
// share their sidecars; see Store.SyncSidecars.
func ParseSidecar(videoPath, candidate string) (Sidecar, bool) {
	if filepath.Dir(candidate) != filepath.Dir(videoPath) {
		return Sidecar{}, false
	}
	vb := filepath.Base(videoPath)
	stem := strings.TrimSuffix(vb, filepath.Ext(vb))
	cb := filepath.Base(candidate)
	ext := strings.ToLower(filepath.Ext(cb))
	if !sidecarExts[ext] || len(cb) < len(stem) || !strings.EqualFold(cb[:len(stem)], stem) {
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
	if n := len(parts); n > 0 {
		m := strings.ToLower(parts[n-1])
		if m == "sdh" || m == "cc" || (m == "hi" && n > 1) {
			parts = parts[:n-1]
		}
	}
	switch len(parts) {
	case 0:
	case 1:
		base := parts[0]
		if i := strings.IndexAny(base, "-_"); i > 0 {
			base = base[:i]
		}
		if sc.Language = ISO1(base); sc.Language == "" {
			return Sidecar{}, false
		}
	default:
		return Sidecar{}, false
	}
	return sc, true
}

// MatchSidecars returns the candidates (paths) that are subtitle files of
// the video.
func MatchSidecars(videoPath string, candidates []string) []Sidecar {
	var out []Sidecar
	for _, c := range candidates {
		if sc, ok := ParseSidecar(videoPath, c); ok {
			out = append(out, sc)
		}
	}
	return out
}

// DiscoverSidecars lists the folder of videoPath and returns the subtitle
// regular files that belong to the video (symlinks are skipped: the
// scanner's walk does the confined variant). It does not open any of them.
func DiscoverSidecars(videoPath string) ([]Sidecar, error) {
	dir := filepath.Dir(videoPath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var cands []string
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if !e.Type().IsRegular() {
			continue
		}
		cands = append(cands, filepath.Join(dir, e.Name()))
	}
	return MatchSidecars(videoPath, cands), nil
}
