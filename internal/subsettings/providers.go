package subsettings

import (
	"encoding/json"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yomiwatch/yomi-server/internal/subprovider"
)

// KeyProviders holds the provider order and on/off state as JSON:
// [{"id":"opensubtitles","enabled":true}, ...].
const KeyProviders = "subtitle_providers"

// QuotaKey is the settings key of a provider's stored quota.
func QuotaKey(providerID string) string { return "subtitle_quota." + providerID }

// QuotaState is what a provider with a quota (Info.Quota) keeps under
// QuotaKey: today's download count, the last known remaining quota and
// when the provider resets it (Unix seconds, 0: unknown):
// {"day": "2026-12-06", "downloaded": 3, "remaining": 17, "resetAt": 1796601600}.
type QuotaState struct {
	Day        string `json:"day"`
	Downloaded int    `json:"downloaded"`
	Remaining  *int   `json:"remaining"`
	ResetAt    int64  `json:"resetAt,omitempty"`
}

// ReadQuota reads the stored quota of a provider as it holds at now: the
// count starts at 0 on a new UTC day (quotas are counted per UTC day) and
// past the reset time Remaining is stale, so nil (unknown until the next
// answer).
func ReadQuota(get Getter, providerID string, now time.Time) QuotaState {
	var st QuotaState
	if v, ok := get(QuotaKey(providerID)); ok {
		_ = json.Unmarshal([]byte(v), &st)
	}
	if today := now.UTC().Format(time.DateOnly); st.Day != today {
		st = QuotaState{Day: today, Remaining: st.Remaining, ResetAt: st.ResetAt}
	}
	if st.ResetAt != 0 && now.Unix() >= st.ResetAt {
		st.Remaining, st.ResetAt = nil, 0
	}
	return st
}

// ProviderState is a provider with its stored state.
type ProviderState struct {
	Provider subprovider.Provider
	Enabled  bool
	Config   subprovider.Config
}

// Configured reports whether every field of the provider has a value.
func (s ProviderState) Configured() bool {
	for _, f := range s.Provider.Info().Fields {
		if !f.Optional && s.Config[f.Name] == "" {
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
