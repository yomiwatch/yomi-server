package subsync

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
)

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

func TestParseSRT(t *testing.T) {
	in := "\xef\xbb\xbf1\r\n00:00:01,500 --> 00:00:03,000\r\nHello <i>there</i>\r\nsecond line\r\n\r\n" +
		"2\r\n00:00:04,000 --> 00:00:05,250 X1:10 X2:20\r\nNo blank line follows\r\n" +
		"3\r\n00:00:02,000 --> 00:00:02,900\r\n\r\nEarlier cue\r\n\r\n\r\n" +
		"4\n01:02:03.4 --> 01:02:04.45\nDot separator\n"
	cues, err := Parse(strings.NewReader(in), "srt")
	if err != nil {
		t.Fatal(err)
	}
	want := []Cue{
		{ms(1500), ms(3000), "Hello <i>there</i>\nsecond line"},
		{ms(2000), ms(2900), "Earlier cue"},
		{ms(4000), ms(5250), "No blank line follows"},
		{ms(3723400), ms(3724450), "Dot separator"},
	}
	if len(cues) != len(want) {
		t.Fatalf("got %d cues: %#v", len(cues), cues)
	}
	for i := range want {
		if cues[i] != want[i] {
			t.Errorf("cue %d = %#v, want %#v", i, cues[i], want[i])
		}
	}
}

func TestParseSRTLatin1(t *testing.T) {
	in := []byte("1\n00:00:01,000 --> 00:00:02,000\nCaf\xe9 \x93hoi\x94\n")
	cues, err := Parse(bytes.NewReader(in), "srt")
	if err != nil {
		t.Fatal(err)
	}
	if len(cues) != 1 || cues[0].Text != "Café “hoi”" {
		t.Fatalf("got %#v", cues)
	}
}

func TestParseVTT(t *testing.T) {
	in := "WEBVTT - title\n\nSTYLE\n::cue { color: red }\n\nNOTE a comment\nspanning lines\n\n" +
		"intro\n00:01.000 --> 00:02.500 align:start\n<v Anna>Hi &amp; bye</v>\n\n" +
		"00:00:03.000 --> 00:00:04.000\n<c.yellow>Colour</c> and <i>italic</i>\n"
	cues, err := Parse(strings.NewReader(in), "vtt")
	if err != nil {
		t.Fatal(err)
	}
	want := []Cue{
		{ms(1000), ms(2500), "Hi & bye"},
		{ms(3000), ms(4000), "Colour and <i>italic</i>"},
	}
	if len(cues) != len(want) {
		t.Fatalf("got %#v", cues)
	}
	for i := range want {
		if cues[i] != want[i] {
			t.Errorf("cue %d = %#v, want %#v", i, cues[i], want[i])
		}
	}
}

func TestParseASS(t *testing.T) {
	in := "[Script Info]\nTitle: x\n\n[V4+ Styles]\nFormat: Name, Fontname\nStyle: Default,Arial\n\n" +
		"[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n" +
		"Dialogue: 0,0:00:05.00,0:00:07.50,Default,,0,0,0,,{\\i1}Hello,{\\i0} world\\Nline two\n" +
		"Comment: 0,0:00:06.00,0:00:07.00,Default,,0,0,0,,ignored\n" +
		"Dialogue: 0,0:00:01.10,0:00:02.20,Default,,0,0,0,,{\\pos(1,2)\\b1}First\\hcue\n"
	cues, err := Parse(strings.NewReader(in), "ass")
	if err != nil {
		t.Fatal(err)
	}
	want := []Cue{
		{ms(1100), ms(2200), "First cue"},
		{ms(5000), ms(7500), "<i>Hello,</i> world\nline two"},
	}
	if len(cues) != len(want) {
		t.Fatalf("got %#v", cues)
	}
	for i := range want {
		if cues[i] != want[i] {
			t.Errorf("cue %d = %#v, want %#v", i, cues[i], want[i])
		}
	}
}

func TestParseUnknownFormat(t *testing.T) {
	if _, err := Parse(strings.NewReader(""), "sub"); err == nil {
		t.Fatal("want error")
	}
}

func TestWriteSRTRoundTrip(t *testing.T) {
	cues := []Cue{
		{ms(-300), ms(800), "Clamped\n\nblank inside"},
		{ms(1000), ms(1000), ""}, // empty text is skipped
		{ms(3723400), ms(3724450), "Last"},
	}
	var buf bytes.Buffer
	if err := WriteSRT(&buf, cues); err != nil {
		t.Fatal(err)
	}
	want := "1\n00:00:00,000 --> 00:00:00,800\nClamped\nblank inside\n\n2\n01:02:03,400 --> 01:02:04,450\nLast\n\n"
	if buf.String() != want {
		t.Fatalf("got %q", buf.String())
	}
	back, err := Parse(&buf, "srt")
	if err != nil || len(back) != 2 || back[1].Start != ms(3723400) {
		t.Fatalf("round trip: %v %#v", err, back)
	}
}

func utf16Bytes(s string, bigEndian bool) []byte {
	b := []byte{0xff, 0xfe}
	if bigEndian {
		b = []byte{0xfe, 0xff}
	}
	for _, r := range s { // ASCII and BMP only in these tests
		hi, lo := byte(r>>8), byte(r)
		if bigEndian {
			b = append(b, hi, lo)
		} else {
			b = append(b, lo, hi)
		}
	}
	return b
}

func TestParseUTF16(t *testing.T) {
	src := "1\r\n00:00:01,000 --> 00:00:02,000\r\nCafé\r\n"
	for _, be := range []bool{false, true} {
		cues, err := Parse(bytes.NewReader(utf16Bytes(src, be)), "srt")
		if err != nil || len(cues) != 1 || cues[0].Text != "Café" {
			t.Errorf("big endian %v: %v %#v", be, err, cues)
		}
	}
}

func TestParseNoCues(t *testing.T) {
	if _, err := Parse(strings.NewReader("this is not a subtitle\n"), "srt"); !errors.Is(err, ErrNoCues) {
		t.Errorf("garbage: %v", err)
	}
	if cues, err := Parse(strings.NewReader(""), "srt"); err != nil || len(cues) != 0 {
		t.Errorf("empty file: %v %v", err, cues)
	}
	if cues, err := Parse(strings.NewReader("WEBVTT\n\n"), "vtt"); err != nil || len(cues) != 0 {
		t.Errorf("empty vtt: %v %v", err, cues)
	}
}

func TestParseOddities(t *testing.T) {
	cues, err := Parse(strings.NewReader("WEBVTT\n\n00:01.000 --> 00:02.000\nHello\n\nNOTE a note\nmore\n\nSTYLE\n::cue {}\n\n00:03.000 --> 00:04.000\nWorld\n"), "vtt")
	if err != nil || len(cues) != 2 || cues[0].Text != "Hello" || cues[1].Text != "World" {
		t.Errorf("vtt blocks between cues: %v %#v", err, cues)
	}
	cues, err = Parse(strings.NewReader("1\n00:00:01,0005 --> 00:00:02,1234\nA\n"), "srt")
	if err != nil || len(cues) != 1 || cues[0].Start != ms(1000) || cues[0].End != ms(2123) {
		t.Errorf("4-digit fractions: %v %#v", err, cues)
	}
	ass := "[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n" +
		"Dialogue: 0,0:00:01.00,0:00:02.00,Sign,,0,0,0,,{\\p1}m 0 0 l 100 0 100 100{\\p0}\n" +
		"Dialogue: 0,0:00:03.00,0:00:04.00,Default,,0,0,0,,Before{\\p2}m 1 1{\\p0} after\n"
	cues, err = Parse(strings.NewReader(ass), "ass")
	if err != nil || len(cues) != 1 || cues[0].Text != "Before after" {
		t.Errorf("ass drawings: %v %#v", err, cues)
	}
}

func TestWriteSRTArrowInText(t *testing.T) {
	var buf bytes.Buffer
	WriteSRT(&buf, []Cue{{ms(1000), ms(2000), "a --> b\n\n2\n00:00:05,000 --> 00:00:06,000"}})
	back, err := Parse(&buf, "srt")
	if err != nil || len(back) != 1 {
		t.Fatalf("text with an arrow split the cue: %v %#v", err, back)
	}
}
