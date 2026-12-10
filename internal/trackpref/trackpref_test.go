package trackpref

import (
	"testing"

	"github.com/yomiwatch/yomi-server/internal/catalog"
)

func TestSameLanguage(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"no", "nob", true}, {"nob", "no", true}, {"nb", "nor", true}, {"no", "nn", true}, {"nno", "no", true},
		{"nl", "dut", true}, {"nl", "nld", true}, {"nl", "en", false},
		{"", "", false}, {"nl", "", false}, {"xx", "xx", false}, {"zzz", "zzz", false},
	} {
		if got := SameLanguage(c.a, c.b); got != c.want {
			t.Errorf("SameLanguage(%q,%q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func a(i int, lang string, def bool) catalog.AudioTrack {
	return catalog.AudioTrack{Index: i, Language: lang, Default: def}
}

func TestResolveAudio(t *testing.T) {
	tracks := []catalog.AudioTrack{a(1, "eng", true), a(2, "dut", false)}
	for _, c := range []struct {
		name  string
		audio []catalog.AudioTrack
		lang  string
		orig  string
		want  int
	}{
		{"original", tracks, "", "", 1},
		{"original language over the default track", []catalog.AudioTrack{a(1, "ita", true), a(2, "eng", false)}, "", "en", 2},
		{"original language missing: default", []catalog.AudioTrack{a(1, "ita", true), a(2, "deu", false)}, "", "en", 1},
		{"chosen language over the original", []catalog.AudioTrack{a(1, "ita", true), a(2, "eng", false), a(3, "nld", false)}, "nl", "en", 3},
		{"chosen language missing: original", []catalog.AudioTrack{a(1, "ita", true), a(2, "eng", false)}, "nl", "en", 2},
		{"nl", tracks, "nl", "", 2},
		{"missing falls back to default", tracks, "fr", "", 1},
		{"missing, no default: first", []catalog.AudioTrack{a(3, "eng", false), a(4, "deu", false)}, "nl", "", 3},
		{"none", nil, "nl", "en", -1},
		{"default among matches first", []catalog.AudioTrack{a(1, "nld", false), a(2, "dut", true)}, "nl", "", 2},
		{"file order among matches", []catalog.AudioTrack{a(1, "eng", true), a(2, "nld", false), a(3, "dut", false)}, "nl", "", 2},
	} {
		got := Resolve(c.audio, nil, Pref{AudioLanguage: c.lang, SubtitleMode: "off", Original: c.orig})
		if got.AudioIndex != c.want || got.SubtitleIndex != -1 {
			t.Errorf("%s: got %+v, want audio %d", c.name, got, c.want)
		}
	}
}

func TestResolveSubtitles(t *testing.T) {
	s := func(i int, lang string, image, forced bool) catalog.SubtitleTrack {
		return catalog.SubtitleTrack{Index: i, Language: lang, Image: image, Forced: forced}
	}
	unchecked := func(i int, lang string) catalog.SubtitleTrack {
		return catalog.SubtitleTrack{Index: i, Language: lang, Unchecked: true}
	}
	mixed := []catalog.SubtitleTrack{s(1, "nld", true, false), s(2, "nld", false, true), s(3, "nld", false, false)}
	for _, c := range []struct {
		name  string
		audio []catalog.AudioTrack
		subs  []catalog.SubtitleTrack
		p     Pref
		want  int
	}{
		{"off", nil, mixed, Pref{SubtitleMode: "off", SubtitleLanguage: "nl"}, -1},
		{"always picks plain text", nil, mixed, Pref{SubtitleMode: "always", SubtitleLanguage: "nl"}, 3},
		{"always missing", nil, mixed, Pref{SubtitleMode: "always", SubtitleLanguage: "fr"}, -1},
		{"text before image", nil, []catalog.SubtitleTrack{s(1, "nld", true, false), s(2, "nld", false, false)}, Pref{SubtitleMode: "always", SubtitleLanguage: "nl"}, 2},
		{"forced text before non-forced image", nil, []catalog.SubtitleTrack{s(1, "nld", true, false), s(2, "nld", false, true)}, Pref{SubtitleMode: "always", SubtitleLanguage: "nl"}, 2},
		{"file order tie", nil, []catalog.SubtitleTrack{s(5, "nld", false, false), s(6, "dut", false, false)}, Pref{SubtitleMode: "always", SubtitleLanguage: "nl"}, 5},
		{"foreign, dutch audio", []catalog.AudioTrack{a(1, "dut", true)}, mixed, Pref{AudioLanguage: "", SubtitleMode: "foreign", SubtitleLanguage: "nl"}, -1},
		{"foreign, english audio", []catalog.AudioTrack{a(1, "eng", true)}, mixed, Pref{SubtitleMode: "foreign", SubtitleLanguage: "nl"}, 3},
		{"foreign, untagged audio", []catalog.AudioTrack{a(1, "", true)}, mixed, Pref{SubtitleMode: "foreign", SubtitleLanguage: "nl"}, 3},
		{"foreign, no audio", nil, mixed, Pref{SubtitleMode: "foreign", SubtitleLanguage: "nl"}, 3},
		{"external track", nil, []catalog.SubtitleTrack{s(1, "eng", false, false), s(1003, "nld", false, false)}, Pref{SubtitleMode: "always", SubtitleLanguage: "nl"}, 1003},
		{"external ties with embedded text by order", nil, []catalog.SubtitleTrack{s(1003, "nld", false, false), s(2, "nld", false, false)}, Pref{SubtitleMode: "always", SubtitleLanguage: "nl"}, 1003},
		{"checked before unchecked", nil, []catalog.SubtitleTrack{unchecked(1003, "nld"), s(2, "nld", false, false)}, Pref{SubtitleMode: "always", SubtitleLanguage: "nl"}, 2},
		{"unchecked text before image", nil, []catalog.SubtitleTrack{s(1, "nld", true, false), unchecked(1003, "nld")}, Pref{SubtitleMode: "always", SubtitleLanguage: "nl"}, 1003},
		{"unchecked text before forced text", nil, []catalog.SubtitleTrack{s(2, "nld", false, true), unchecked(1003, "nld")}, Pref{SubtitleMode: "always", SubtitleLanguage: "nl"}, 1003},
		{"unknown mode", nil, mixed, Pref{SubtitleMode: "bogus", SubtitleLanguage: "nl"}, -1},
	} {
		got := Resolve(c.audio, c.subs, c.p)
		if got.SubtitleIndex != c.want {
			t.Errorf("%s: got subtitle %d, want %d", c.name, got.SubtitleIndex, c.want)
		}
	}
}

func TestResolveForeignUsesChosenAudio(t *testing.T) {
	audio := []catalog.AudioTrack{a(1, "eng", true), a(2, "dut", false)}
	subs := []catalog.SubtitleTrack{{Index: 7, Language: "nld"}}
	if got := Resolve(audio, subs, Pref{AudioLanguage: "nl", SubtitleMode: "foreign", SubtitleLanguage: "nl"}); got.AudioIndex != 2 || got.SubtitleIndex != -1 {
		t.Errorf("got %+v", got)
	}
	if got := Resolve(audio, subs, Pref{AudioLanguage: "", SubtitleMode: "foreign", SubtitleLanguage: "nl"}); got.AudioIndex != 1 || got.SubtitleIndex != 7 {
		t.Errorf("got %+v", got)
	}
}
