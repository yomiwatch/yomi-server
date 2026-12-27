package trailerrelay

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// register resolves a playlist URI (already absolute) to the relay path that
// serves it; playlist says the URI is itself a playlist.
type register func(u *url.URL, playlist bool) (string, error)

// rewrite points every URI in playlist text at the relay. In a master
// playlist it also drops subtitle renditions and variants above 1080p.
func rewrite(text string, base *url.URL, reg register) ([]byte, error) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	master := isMaster(lines)
	keepTall := master && !anyVariantFits(lines)
	onlyH264 := master && anyH264(lines)

	var out strings.Builder
	out.Grow(len(text) + len(text)/4)
	skipURI := false // drop the URI line that follows a dropped #EXT-X-STREAM-INF
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		switch {
		case trim == "":
			out.WriteString(line)
		case strings.HasPrefix(trim, "#"):
			tag, attrs, hasAttrs := splitTag(trim)
			if master && (dropTag(tag, attrs, keepTall, onlyH264) ||
				tag == "#EXT-X-STREAM-INF" && strings.Contains(nextURI(lines[i+1:]), "hls_timedtext")) {
				skipURI = tag == "#EXT-X-STREAM-INF"
				continue
			}
			if !hasAttrs {
				out.WriteString(line)
				break
			}
			list := parseAttrs(attrs)
			if master && tag == "#EXT-X-STREAM-INF" {
				list = list.without("SUBTITLES")
			}
			for i, a := range list {
				if a.key != "URI" || !quoted(a.val) {
					continue
				}
				p, err := resolve(base, a.val[1:len(a.val)-1], reg, tag == "#EXT-X-MEDIA" || tag == "#EXT-X-I-FRAME-STREAM-INF")
				if err != nil {
					return nil, err
				}
				list[i].val = `"` + p + `"`
			}
			out.WriteString(tag + ":" + list.String())
		default: // a URI line
			if skipURI {
				skipURI = false
				continue
			}
			if master && strings.Contains(trim, "hls_timedtext") {
				continue
			}
			p, err := resolve(base, trim, reg, master)
			if err != nil {
				return nil, err
			}
			out.WriteString(p)
		}
		out.WriteByte('\n')
	}
	b := []byte(strings.TrimRight(out.String(), "\n"))
	return append(b, '\n'), nil
}

func resolve(base *url.URL, ref string, reg register, playlist bool) (string, error) {
	u, err := url.Parse(ref)
	if err != nil {
		return "", errors.New("bad URI in playlist")
	}
	return reg(base.ResolveReference(u), playlist)
}

// nextURI is the first URI line in lines.
func nextURI(lines []string) string {
	for _, l := range lines {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			return l
		}
	}
	return ""
}

func isMaster(lines []string) bool {
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "#EXT-X-STREAM-INF") || strings.HasPrefix(l, "#EXT-X-I-FRAME-STREAM-INF") ||
			strings.HasPrefix(l, "#EXT-X-MEDIA:") {
			return true
		}
	}
	return false
}

// anyVariantFits reports whether a variant of at most 1080p is listed; when
// none is, no variant is dropped for its size.
func anyVariantFits(lines []string) bool {
	for _, l := range lines {
		tag, attrs, ok := splitTag(strings.TrimSpace(l))
		if ok && tag == "#EXT-X-STREAM-INF" && !tooTall(parseAttrs(attrs)) {
			return true
		}
	}
	return false
}

// anyH264 reports whether an H.264 variant is listed; then the others (VP9,
// AV1) go: not every TV and iPhone plays them.
func anyH264(lines []string) bool {
	for _, l := range lines {
		tag, attrs, ok := splitTag(strings.TrimSpace(l))
		if ok && tag == "#EXT-X-STREAM-INF" && h264(parseAttrs(attrs)) {
			return true
		}
	}
	return false
}

// h264 reports a variant whose CODECS name H.264 video (avc1/avc3).
func h264(list attrList) bool {
	c := strings.ToLower(list.get("CODECS"))
	return strings.Contains(c, "avc1") || strings.Contains(c, "avc3")
}

// dropTag says whether a master playlist tag goes: subtitles, timed text,
// variants above 1080p and, when there are H.264 variants, the others.
func dropTag(tag, attrs string, keepTall, onlyH264 bool) bool {
	switch tag {
	case "#EXT-X-MEDIA":
		list := parseAttrs(attrs)
		t := strings.ToUpper(list.get("TYPE"))
		return t == "SUBTITLES" || strings.Contains(list.get("URI"), "hls_timedtext")
	case "#EXT-X-STREAM-INF", "#EXT-X-I-FRAME-STREAM-INF":
		list := parseAttrs(attrs)
		return strings.Contains(list.get("URI"), "hls_timedtext") || (!keepTall && tooTall(list)) ||
			(onlyH264 && list.get("CODECS") != "" && !h264(list))
	}
	return false
}

// tooTall reports a RESOLUTION above 1080p: the short side, so a portrait
// 1080x1920 video still counts as 1080p.
func tooTall(list attrList) bool {
	w, h, ok := strings.Cut(list.get("RESOLUTION"), "x")
	if !ok {
		return false
	}
	wi, err1 := strconv.Atoi(w)
	hi, err2 := strconv.Atoi(h)
	if err1 != nil || err2 != nil {
		return false
	}
	return min(wi, hi) > maxHeight
}

// splitTag splits "#EXT-X-MEDIA:TYPE=AUDIO,..." into tag and attributes.
// Tags whose value is no attribute list (#EXTINF:4.0,) report false.
func splitTag(line string) (tag, attrs string, ok bool) {
	tag, attrs, ok = strings.Cut(line, ":")
	if !ok || !strings.Contains(attrs, "=") {
		return line, "", false
	}
	switch tag {
	case "#EXTINF", "#EXT-X-BYTERANGE", "#EXT-X-PROGRAM-DATE-TIME", "#EXT-X-TARGETDURATION",
		"#EXT-X-MEDIA-SEQUENCE", "#EXT-X-VERSION", "#EXT-X-PLAYLIST-TYPE":
		return line, "", false
	}
	return tag, attrs, true
}

type attr struct {
	key, val string // val raw, with its quotes
	bare     bool   // a key without "=" (not valid HLS, kept as it was)
}

type attrList []attr

// parseAttrs reads an HLS attribute list; commas inside quotes stay.
func parseAttrs(s string) attrList {
	var list attrList
	for s != "" {
		eq := strings.IndexByte(s, '=')
		if eq < 0 {
			list = append(list, attr{key: s, bare: true})
			break
		}
		key := strings.TrimSpace(s[:eq])
		s = s[eq+1:]
		end := 0
		if strings.HasPrefix(s, `"`) {
			if q := strings.IndexByte(s[1:], '"'); q >= 0 {
				end = q + 2
			} else {
				end = len(s)
			}
		}
		if c := strings.IndexByte(s[end:], ','); c >= 0 {
			end += c
		} else {
			end = len(s)
		}
		list = append(list, attr{key: key, val: s[:end]})
		s = strings.TrimPrefix(s[end:], ",")
	}
	return list
}

func (l attrList) get(key string) string {
	for _, a := range l {
		if a.key == key {
			return strings.Trim(a.val, `"`)
		}
	}
	return ""
}

func (l attrList) without(key string) attrList {
	out := l[:0:0]
	for _, a := range l {
		if a.key != key {
			out = append(out, a)
		}
	}
	return out
}

func (l attrList) String() string {
	var b strings.Builder
	for i, a := range l {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(a.key)
		if !a.bare {
			b.WriteByte('=')
			b.WriteString(a.val)
		}
	}
	return b.String()
}

func quoted(v string) bool { return len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' }
