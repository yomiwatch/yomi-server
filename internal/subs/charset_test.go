package subs

import "testing"

func TestToUTF8(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"utf8":    {"café", "café"},
		"bom":     {"\xEF\xBB\xBFhi", "hi"},
		"latin1":  {"Ik h\xebb een caf\xe9 \x80 \x92", "Ik hëb een café € ’"},
		"utf16":   {"\xFF\xFEh\x00\xe9\x00", "hé"},
		"utf16be": {"\xFE\xFF\x00h\x00\xe9", "hé"},
	} {
		if got := string(ToUTF8([]byte(c.in))); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestISO3(t *testing.T) {
	for in, want := range map[string]string{"nl": "nld", "dut": "nld", "en": "eng", "de": "deu", "fr": "fra", "xx": ""} {
		if got := ISO3(in); got != want {
			t.Errorf("ISO3(%q) = %q, want %q", in, got, want)
		}
	}
}
