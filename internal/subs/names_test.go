package subs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestISO1(t *testing.T) {
	for in, want := range map[string]string{"nld": "nl", "dut": "nl", "eng": "en", "nl": "nl", "EN": "en", "fre": "fr", "fra": "fr", "ger": "de", "nno": "nn", "nn": "nn", "zzz": "", "": "", "forced": ""} {
		if got := ISO1(in); got != want {
			t.Errorf("ISO1(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseSidecar(t *testing.T) {
	v := "/m/Alien (1979)/Alien (1979).mkv"
	d := "/m/Alien (1979)/"
	cases := []struct {
		cand string
		want Sidecar
		ok   bool
	}{
		{"Alien (1979).srt", Sidecar{Path: d + "Alien (1979).srt"}, true},
		{"Alien (1979).nl.srt", Sidecar{Path: d + "Alien (1979).nl.srt", Language: "nl"}, true},
		{"Alien (1979).nld.forced.srt", Sidecar{Path: d + "Alien (1979).nld.forced.srt", Language: "nl", Forced: true}, true},
		{"Alien (1979).forced.srt", Sidecar{Path: d + "Alien (1979).forced.srt", Forced: true}, true},
		{"Alien (1979).EN.ASS", Sidecar{Path: d + "Alien (1979).EN.ASS", Language: "en"}, true},
		{"Alien (1979).eng.ssa", Sidecar{Path: d + "Alien (1979).eng.ssa", Language: "en"}, true},
		{"Alien (1979).en.vtt", Sidecar{Path: d + "Alien (1979).en.vtt", Language: "en"}, true},
		{"Alien (1979).sub", Sidecar{}, false},
		{"Alien (1979).nl.txt", Sidecar{}, false},
		{"Alien (1979) Extended.nl.srt", Sidecar{}, false},
		{"Aliens (1986).nl.srt", Sidecar{}, false},
		{"Alien (1979).xx.nl.srt", Sidecar{}, false},
		{"Alien (1979).mkv", Sidecar{}, false},
		{"Alien (1979).pt-BR.srt", Sidecar{Path: d + "Alien (1979).pt-BR.srt", Language: "pt"}, true},
		{"Alien (1979).en_US.forced.srt", Sidecar{Path: d + "Alien (1979).en_US.forced.srt", Language: "en", Forced: true}, true},
		{"Alien (1979).zh-Hans.srt", Sidecar{Path: d + "Alien (1979).zh-Hans.srt", Language: "zh"}, true},
		{"Alien (1979).en.sdh.srt", Sidecar{Path: d + "Alien (1979).en.sdh.srt", Language: "en"}, true},
		{"Alien (1979).nl.hi.srt", Sidecar{Path: d + "Alien (1979).nl.hi.srt", Language: "nl"}, true},
		{"Alien (1979).cc.srt", Sidecar{Path: d + "Alien (1979).cc.srt"}, true},
		{"Alien (1979).hi.srt", Sidecar{Path: d + "Alien (1979).hi.srt", Language: "hi"}, true},
		{"ALIEN (1979).nl.srt", Sidecar{Path: d + "ALIEN (1979).nl.srt", Language: "nl"}, true},
	}
	for _, c := range cases {
		got, ok := ParseSidecar(v, d+c.cand)
		if ok != c.ok || got != c.want {
			t.Errorf("%s: got %+v %v, want %+v %v", c.cand, got, ok, c.want, c.ok)
		}
	}
	if _, ok := ParseSidecar(v, "/other/Alien (1979).srt"); ok {
		t.Error("a file in another folder matched")
	}
}

func TestDiscoverSidecars(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"A.mkv", "A.srt", "A.nl.srt", "A.en.forced.srt", "B.nl.srt", "._A.nl.srt", "A.txt"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "A.fr.srt"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := DiscoverSidecars(filepath.Join(dir, "A.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %+v, want 3 sidecars", got)
	}
	if _, err := DiscoverSidecars(filepath.Join(dir, "gone", "A.mkv")); err == nil {
		t.Error("missing folder: no error")
	}
}
