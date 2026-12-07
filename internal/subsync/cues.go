// Package subsync aligns a subtitle against a reference subtitle of the same
// video: a constant offset, a frame-rate ratio (25 ↔ 23.976 and friends) and
// a few jumps in the middle (scenes cut or added). The reference is usually in
// another language, so only timing and signals that survive translation
// (digits, names, ?/!, music marks, italics) are compared. Pure code on cue
// lists; no I/O besides the reader and writer handed in.
//
// Limits: offsets, jumps and extra or missing scenes beyond ±120 s are not
// synced; such a subtitle is rejected (ErrNoMatch). Subtitles with fewer than
// 150 cues are not checked (ErrSubtitleTooSparse).
package subsync

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// Cue is one subtitle line (or block of lines) with its display interval.
type Cue struct {
	Start, End time.Duration
	Text       string
}

// Parse reads a subtitle file: format is "srt", "vtt" or "ass" ("subrip",
// "webvtt" and "ssa" are accepted too). Text that is not valid UTF-8 is read
// as Windows-1252, the usual encoding of older European subtitles. Cues are
// returned sorted by start.
func Parse(r io.Reader, format string) ([]Cue, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	var s string
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		s = fromUTF16(data[2:], binary.LittleEndian)
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		s = fromUTF16(data[2:], binary.BigEndian)
	case utf8.Valid(data):
		s = string(data)
	default:
		s = fromCP1252(data)
	}
	s = strings.TrimPrefix(s, "\ufeff")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var cues []Cue
	switch strings.ToLower(format) {
	case "srt", "subrip":
		cues = parseTimed(s, false)
	case "vtt", "webvtt":
		cues = parseTimed(s, true)
	case "ass", "ssa":
		cues = parseASS(s)
	default:
		return nil, fmt.Errorf("subsync: unknown subtitle format %q", format)
	}
	if len(cues) == 0 && strings.TrimSpace(s) != "" && !onlyHeader(s) {
		return nil, ErrNoCues
	}
	sort.SliceStable(cues, func(i, j int) bool { return cues[i].Start < cues[j].Start })
	return cues, nil
}

// ErrNoCues: the file has content but no cue could be read from it (wrong
// format or a broken file).
var ErrNoCues = errors.New("subsync: no cues found")

// onlyHeader: an empty WebVTT file is just its header.
func onlyHeader(s string) bool {
	return strings.HasPrefix(s, "WEBVTT") && !strings.Contains(s, "-->")
}

func fromUTF16(b []byte, order binary.ByteOrder) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = order.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

const tsPat = `(?:(\d+):)?(\d{1,2}):(\d{1,2})[,.](\d{1,9})`

var timingRe = regexp.MustCompile(`^\s*` + tsPat + `\s*-->\s*` + tsPat)

func tsFrom(m []string) time.Duration {
	h, _ := strconv.Atoi(m[0])
	mi, _ := strconv.Atoi(m[1])
	s, _ := strconv.Atoi(m[2])
	frac := m[3]
	if len(frac) > 3 {
		frac = frac[:3]
	}
	f, _ := strconv.Atoi(frac)
	for n := len(frac); n < 3; n++ {
		f *= 10
	}
	return time.Duration(h)*time.Hour + time.Duration(mi)*time.Minute +
		time.Duration(s)*time.Second + time.Duration(f)*time.Millisecond
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// parseTimed reads SRT and WebVTT leniently: every line with a "-->" timing
// starts a cue, the lines after it are its text. The line just before a
// timing is the next cue's identifier when it is a number or follows a blank
// line (WebVTT ids). Blank lines inside text are dropped.
func parseTimed(s string, vtt bool) []Cue {
	lines := strings.Split(s, "\n")
	if vtt {
		lines = dropVTTBlocks(lines)
	}
	var cues []Cue
	var cur *Cue
	var text []string
	flush := func(upTo int) {
		if cur == nil {
			return
		}
		// Strip the identifier of the next cue, if any.
		if upTo >= 0 && len(text) > 0 {
			last := strings.TrimSpace(text[len(text)-1])
			blankBefore := upTo == 0 || strings.TrimSpace(lines[upTo-1]) == ""
			if isDigits(last) || (vtt && blankBefore) {
				text = text[:len(text)-1]
			}
		}
		var keep []string
		for _, l := range text {
			if l = strings.TrimSpace(l); l != "" {
				if vtt {
					l = cleanVTT(l)
				}
				keep = append(keep, l)
			}
		}
		cur.Text = strings.Join(keep, "\n")
		cues = append(cues, *cur)
		cur, text = nil, nil
	}
	for i, l := range lines {
		m := timingRe.FindStringSubmatch(l)
		if m == nil {
			if cur != nil {
				text = append(text, l)
			}
			continue
		}
		if cur != nil {
			// The id line (if any) is the last non-empty line before this one.
			j := i - 1
			for j >= 0 && strings.TrimSpace(lines[j]) == "" {
				j--
			}
			trimmed := text
			for len(trimmed) > 0 && strings.TrimSpace(trimmed[len(trimmed)-1]) == "" {
				trimmed = trimmed[:len(trimmed)-1]
			}
			text = trimmed
			if j == i-1 {
				flush(j)
			} else {
				flush(-1)
			}
		}
		cur = &Cue{Start: tsFrom(m[1:5]), End: tsFrom(m[5:9])}
	}
	flush(-1)
	return cues
}

// dropVTTBlocks removes NOTE, STYLE and REGION blocks: from such a word at
// the start of a block up to the next blank line.
func dropVTTBlocks(lines []string) []string {
	out := lines[:0:0]
	skipping := false
	for i, l := range lines {
		blankBefore := i == 0 || strings.TrimSpace(lines[i-1]) == ""
		if blankBefore && !skipping {
			f := strings.Fields(l)
			if len(f) > 0 && (f[0] == "NOTE" || f[0] == "STYLE" || f[0] == "REGION") {
				skipping = true
			}
		}
		if skipping {
			if strings.TrimSpace(l) == "" {
				skipping = false
			}
			continue
		}
		out = append(out, l)
	}
	return out
}

var (
	vttTagRe    = regexp.MustCompile(`</?([a-zA-Z]*)[^>]*>`)
	vttEntities = strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&nbsp;", " ", "&lrm;", "", "&rlm;", "")
)

// cleanVTT keeps <i>, <b> and <u> (understood by SRT players too) and drops
// voice, class and timestamp tags.
func cleanVTT(l string) string {
	l = vttTagRe.ReplaceAllStringFunc(l, func(tag string) string {
		name := vttTagRe.FindStringSubmatch(tag)[1]
		switch name {
		case "i", "b", "u":
			if strings.HasPrefix(tag, "</") {
				return "</" + name + ">"
			}
			return "<" + name + ">"
		}
		return ""
	})
	return strings.TrimSpace(vttEntities.Replace(l))
}

var (
	assTimeRe     = regexp.MustCompile(`^(\d+):(\d{1,2}):(\d{1,2})[.,](\d{1,3})$`)
	assOverrideRe = regexp.MustCompile(`\{[^}]*\}`)
	assDrawRe     = regexp.MustCompile(`\\p(\d+)`)
)

func parseASS(s string) []Cue {
	fields := []string{"layer", "start", "end", "style", "name", "marginl", "marginr", "marginv", "effect", "text"}
	inEvents := false
	var cues []Cue
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") {
			inEvents = strings.EqualFold(l, "[events]")
			continue
		}
		if !inEvents {
			continue
		}
		key, rest, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "format":
			fields = fields[:0:0]
			for _, f := range strings.Split(rest, ",") {
				fields = append(fields, strings.ToLower(strings.TrimSpace(f)))
			}
		case "dialogue":
			parts := strings.SplitN(strings.TrimLeft(rest, " "), ",", len(fields))
			if len(parts) != len(fields) {
				continue
			}
			var c Cue
			var okS, okE bool
			for i, f := range fields {
				switch f {
				case "start":
					c.Start, okS = assTime(parts[i])
				case "end":
					c.End, okE = assTime(parts[i])
				case "text":
					c.Text = assText(parts[i])
				}
			}
			if okS && okE && c.Text != "" {
				cues = append(cues, c)
			}
		}
	}
	return cues
}

func assTime(s string) (time.Duration, bool) {
	m := assTimeRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, false
	}
	return tsFrom(m[1:5]), true
}

// assText converts override tags: italics become <i>, drawings ({\p1}…{\p0})
// and all other tags go.
func assText(s string) string {
	var sb strings.Builder
	drawing := false
	for {
		loc := assOverrideRe.FindStringIndex(s)
		text := s
		if loc != nil {
			text = s[:loc[0]]
		}
		if !drawing {
			sb.WriteString(text)
		}
		if loc == nil {
			break
		}
		block := s[loc[0]:loc[1]]
		if m := assDrawRe.FindStringSubmatch(block); m != nil {
			drawing = m[1] != "0"
		}
		switch {
		case strings.Contains(block, `\i1`):
			sb.WriteString("<i>")
		case strings.Contains(block, `\i0`):
			sb.WriteString("</i>")
		}
		s = s[loc[1]:]
	}
	s = sb.String()
	s = strings.NewReplacer(`\N`, "\n", `\n`, "\n", `\h`, " ").Replace(s)
	var keep []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "\n")
}

// WriteSRT writes cues as SubRip, numbered from 1. Negative times are clamped
// to zero, blank lines inside a text are removed (they would end the cue) and
// cues without text are skipped.
func WriteSRT(w io.Writer, cues []Cue) error {
	bw := bufio.NewWriter(w)
	n := 0
	for _, c := range cues {
		var lines []string
		for _, l := range strings.Split(strings.ReplaceAll(c.Text, "\r", ""), "\n") {
			if strings.TrimSpace(l) != "" {
				// A timing arrow inside the text would start a new cue.
				lines = append(lines, strings.ReplaceAll(l, "-->", "->"))
			}
		}
		if len(lines) == 0 {
			continue
		}
		start, end := max(c.Start, 0), max(c.End, 0)
		end = max(end, start)
		n++
		fmt.Fprintf(bw, "%d\n%s --> %s\n%s\n\n", n, srtTime(start), srtTime(end), strings.Join(lines, "\n"))
	}
	return bw.Flush()
}

func srtTime(d time.Duration) string {
	d = d.Round(time.Millisecond)
	h := d / time.Hour
	d -= h * time.Hour
	m := d / time.Minute
	d -= m * time.Minute
	s := d / time.Second
	d -= s * time.Second
	return fmt.Sprintf("%02d:%02d:%02d,%03d", h, m, s, d/time.Millisecond)
}

// cp1252 maps the bytes 0x80–0x9F of Windows-1252; the other bytes are Latin-1.
var cp1252 = [32]rune{
	'€', 0x81, '‚', 'ƒ', '„', '…', '†', '‡', 'ˆ', '‰', 'Š', '‹', 'Œ', 0x8d, 'Ž', 0x8f,
	0x90, '‘', '’', '“', '”', '•', '–', '—', '˜', '™', 'š', '›', 'œ', 0x9d, 'ž', 'Ÿ',
}

func fromCP1252(b []byte) string {
	var sb strings.Builder
	sb.Grow(len(b) + len(b)/8)
	for _, c := range b {
		switch {
		case c < 0x80:
			sb.WriteByte(c)
		case c < 0xa0:
			sb.WriteRune(cp1252[c-0x80])
		default:
			sb.WriteRune(rune(c))
		}
	}
	return sb.String()
}
