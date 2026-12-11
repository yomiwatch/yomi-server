package providers

import (
	"reflect"
	"testing"

	"github.com/yomiwatch/yomi-server/internal/subprovider"
)

func getter(m map[string]string) Getter {
	return func(key string) (string, bool) { v, ok := m[key]; return v, ok }
}

func entries() []Entry {
	return []Entry{
		{ID: "tmdb", Kind: KindMetadata},
		{ID: "opensubtitles", Kind: KindSubtitles, Removable: true},
		{ID: "a", Kind: KindSubtitles, Removable: true, DefaultAdded: func(Getter) bool { return true }},
		{ID: "b", Kind: KindSubtitles, Removable: true},
	}
}

func TestAddedStored(t *testing.T) {
	got := Added(getter(map[string]string{KeyAdded: `["opensubtitles"]`}), entries())
	want := map[string]bool{"opensubtitles": true, "tmdb": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestAddedDefaultsOnUpgrade(t *testing.T) {
	got := Added(getter(nil), entries())
	want := map[string]bool{"a": true, "tmdb": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestAddedDropsUnknownIds(t *testing.T) {
	got := Added(getter(map[string]string{KeyAdded: `["gone","a"]`}), entries())
	if got["gone"] {
		t.Fatalf("unknown id kept: %v", got)
	}
	if _, ok := got["gone"]; ok {
		t.Fatalf("unknown key present: %v", got)
	}
	if !got["a"] {
		t.Fatalf("a missing: %v", got)
	}
}

func TestAddedUnreadable(t *testing.T) {
	got := Added(getter(map[string]string{KeyAdded: "{"}), entries())
	want := map[string]bool{"a": true, "tmdb": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestConfigAndConfigured(t *testing.T) {
	e := Entry{ID: "x", Fields: []subprovider.Field{
		{Name: "user"},
		{Name: "key", Optional: true},
		{Name: "tok", Setting: "custom.tok"},
	}}
	cfg := Config(getter(map[string]string{"subprovider.x.user": "u", "custom.tok": "t"}), e)
	want := subprovider.Config{"user": "u", "key": "", "tok": "t"}
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("got %v, want %v", cfg, want)
	}
	if !Configured(e, cfg) {
		t.Fatal("optional field empty must still be configured")
	}
	cfg["user"] = ""
	if Configured(e, cfg) {
		t.Fatal("required field empty must not be configured")
	}
}

func TestFind(t *testing.T) {
	if e, ok := Find(entries(), "b"); !ok || e.ID != "b" {
		t.Fatalf("got %v %v", e, ok)
	}
	if _, ok := Find(entries(), "zzz"); ok {
		t.Fatal("found unknown")
	}
}
