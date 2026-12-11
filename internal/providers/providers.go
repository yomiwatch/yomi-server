// Package providers is the registry of the built-in providers the admin
// can manage on the Providers page: metadata, subtitles and segments.
package providers

import (
	"context"
	"encoding/json"

	"github.com/yomiwatch/yomi-server/internal/subprovider"
)

// Kind is the group a provider belongs to on the page.
type Kind string

const (
	KindMetadata  Kind = "metadata"
	KindSubtitles Kind = "subtitles"
	KindSegments  Kind = "segments"
)

// Kinds lists the kinds in page order.
var Kinds = []Kind{KindMetadata, KindSubtitles, KindSegments}

// Getter reads a stored setting.
type Getter func(key string) (string, bool)

// Entry is one built-in provider.
type Entry struct {
	ID, Name  string
	Kind      Kind
	Fields    []subprovider.Field
	Removable bool
	// Available reports whether the provider can work at all; nil = always.
	Available func() bool
	// Test checks cfg; nil = the provider has no test. remaining is as in
	// subprovider.Provider.Test.
	Test func(ctx context.Context, cfg subprovider.Config) (remaining *int, err error)
	// DefaultAdded: added while KeyAdded is not stored (upgrade, new
	// install); the server stores KeyAdded from it once at the start. nil = false.
	DefaultAdded func(get Getter) bool
}

// KeyAdded is the setting that holds the added ids, as a JSON list.
const KeyAdded = "providers_added"

// Added returns the ids of the added providers. Non-removable entries are
// always added. While KeyAdded is absent or unreadable, DefaultAdded decides.
func Added(get Getter, all []Entry) map[string]bool {
	out := map[string]bool{}
	var stored []string
	raw, ok := get(KeyAdded)
	useStored := ok && json.Unmarshal([]byte(raw), &stored) == nil
	if useStored {
		for _, id := range stored {
			if _, known := Find(all, id); known {
				out[id] = true
			}
		}
	}
	for _, e := range all {
		switch {
		case !e.Removable:
			out[e.ID] = true
		case !useStored && e.DefaultAdded != nil && e.DefaultAdded(get):
			out[e.ID] = true
		}
	}
	return out
}

// Config returns the stored values of e: field name to value.
func Config(get Getter, e Entry) subprovider.Config {
	cfg := make(subprovider.Config, len(e.Fields))
	for _, f := range e.Fields {
		v, _ := get(f.Key(e.ID))
		cfg[f.Name] = v
	}
	return cfg
}

// Configured reports whether every non-optional field of e is set.
func Configured(e Entry, cfg subprovider.Config) bool {
	for _, f := range e.Fields {
		if !f.Optional && cfg[f.Name] == "" {
			return false
		}
	}
	return true
}

// Find returns the entry with the given id.
func Find(all []Entry, id string) (Entry, bool) {
	for _, e := range all {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}
