package subsettings

import (
	"strings"
	"testing"
)

func getter(m map[string]string) Getter {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestLanguages(t *testing.T) {
	cases := []struct {
		name string
		m    map[string]string
		meta string
		want string
	}{
		{"absent: metadata language", nil, "nl-NL", "nl"},
		{"absent, bad metadata", nil, "xx-YY", ""},
		{"absent, empty metadata", nil, "", ""},
		{"explicit empty stays empty", map[string]string{KeyLanguages: ""}, "nl-NL", ""},
		{"stored", map[string]string{KeyLanguages: "en,de"}, "nl-NL", "en,de"},
		{"corrupt entries dropped", map[string]string{KeyLanguages: "en,zzz,,NL,en"}, "nl-NL", "en,nl"},
		{"all corrupt", map[string]string{KeyLanguages: "zzz"}, "nl-NL", ""},
	}
	for _, c := range cases {
		got := Languages(getter(c.m), c.meta)
		if got == nil || strings.Join(got, ",") != c.want {
			t.Errorf("%s: %#v, want %q (non-nil)", c.name, got, c.want)
		}
	}
}

func TestTimes(t *testing.T) {
	if got := strings.Join(Times(getter(nil)), ","); got != "03:00,15:00" {
		t.Fatal(got)
	}
	if got := strings.Join(Times(getter(map[string]string{KeyTimes: "22:30,04:05"})), ","); got != "04:05,22:30" {
		t.Fatal(got)
	}
	if got := strings.Join(Times(getter(map[string]string{KeyTimes: "junk"})), ","); got != "03:00,15:00" {
		t.Fatal(got)
	}
}

func TestParse(t *testing.T) {
	if _, ok := ParseLanguages([]string{"xx"}); ok {
		t.Fatal("xx")
	}
	if l, ok := ParseLanguages([]string{"NL", "nl", " en "}); !ok || strings.Join(l, ",") != "nl,en" {
		t.Fatal(l)
	}
	if _, ok := ParseTimes(nil); ok {
		t.Fatal("empty times")
	}
	if _, ok := ParseTimes([]string{"24:00"}); ok {
		t.Fatal("24:00")
	}
}

func TestCredentials(t *testing.T) {
	k, u, p := Credentials(getter(map[string]string{KeyAPIKey: "k", KeyUsername: "u", KeyPassword: "p w"}))
	if k != "k" || u != "u" || p != "p w" {
		t.Fatal(k, u, p)
	}
}
