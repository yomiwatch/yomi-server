package subprovider

import "testing"

func TestRejectKey(t *testing.T) {
	if got := RejectKey("opensubtitles", "123"); got != "opensubtitles:123" {
		t.Fatalf("RejectKey = %q", got)
	}
}

func TestFieldKey(t *testing.T) {
	if got := (Field{Name: "username"}).Key("podnapisi"); got != "subprovider.podnapisi.username" {
		t.Fatalf("Key = %q", got)
	}
	if got := (Field{Name: "username", Setting: "opensubtitles_username"}).Key("opensubtitles"); got != "opensubtitles_username" {
		t.Fatalf("Key with Setting = %q", got)
	}
}
