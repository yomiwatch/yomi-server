package subsettings

import (
	"encoding/json"
	"unicode"
	"unicode/utf8"

	"github.com/yomiwatch/yomi-server/internal/subprovider"
)

// KeyProviders holds the provider order and on/off state as JSON:
// [{"id":"opensubtitles","enabled":true}, ...].
const KeyProviders = "subtitle_providers"

// QuotaKey is the settings key of a provider's stored quota.
func QuotaKey(providerID string) string { return "subtitle_quota." + providerID }

// ProviderState is a provider with its stored state.
type ProviderState struct {
	Provider subprovider.Provider
	Enabled  bool
	Config   subprovider.Config
}

// Configured reports whether every field of the provider has a value.
func (s ProviderState) Configured() bool {
	for _, f := range s.Provider.Info().Fields {
		if s.Config[f.Name] == "" {
			return false
		}
	}
	return true
}

// Active reports whether the provider is on and can be used now.
func (s ProviderState) Active() bool {
	return s.Enabled && s.Provider.Available() && s.Configured()
}

// Providers lists all in the stored order. Providers that are not stored
// follow, disabled; stored ids that are not in all are dropped. A missing
// or unreadable setting gives all in their own order, disabled.
func Providers(get Getter, all []subprovider.Provider) []ProviderState {
	var stored []struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
	}
	if v, ok := get(KeyProviders); ok {
		if json.Unmarshal([]byte(v), &stored) != nil {
			stored = nil
		}
	}
	byID := map[string]subprovider.Provider{}
	for _, p := range all {
		byID[p.Info().ID] = p
	}
	out := []ProviderState{}
	seen := map[string]bool{}
	add := func(p subprovider.Provider, enabled bool) {
		info := p.Info()
		cfg := subprovider.Config{}
		for _, f := range info.Fields {
			cfg[f.Name], _ = get(f.Key(info.ID))
		}
		seen[info.ID] = true
		out = append(out, ProviderState{Provider: p, Enabled: enabled, Config: cfg})
	}
	for _, s := range stored {
		if p, ok := byID[s.ID]; ok && !seen[s.ID] {
			add(p, s.Enabled)
		}
	}
	for _, p := range all {
		if !seen[p.Info().ID] {
			add(p, false)
		}
	}
	return out
}

// ValidField checks a stored provider value: at most f.Max characters
// (runes) and no control characters; spaces only when f.Space, and then no
// other white space either.
func ValidField(f subprovider.Field, v string) bool {
	if utf8.RuneCountInString(v) > f.Max {
		return false
	}
	for _, r := range v {
		if unicode.IsControl(r) {
			return false
		}
		if unicode.IsSpace(r) && !(f.Space && r == ' ') {
			return false
		}
	}
	return true
}
