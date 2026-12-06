package subsync

import (
	"bytes"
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
