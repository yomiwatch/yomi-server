// Package subprovider is the contract of a subtitle provider (a site
// subtitles can be searched and downloaded from). It imports no other
// Yomi package.
package subprovider

import (
	"context"
	"errors"
	"time"
)

// Field is one setting of a provider, such as a user name.
type Field struct {
	Name    string // "username"
	Setting string // settings key; "" = "subprovider.<id>.<name>"
	Secret  bool   // write-only: never sent back to the admin
	Max     int    // longest value, in runes
	Space   bool   // ' ' is allowed in the value
	// Optional: the provider also works without it (an account that
	// only raises a limit).
	Optional bool
}

// Key is the settings key the field is stored under.
func (f Field) Key(providerID string) string {
	if f.Setting != "" {
		return f.Setting
	}
	return "subprovider." + providerID + "." + f.Name
}

// Info describes a provider.
type Info struct {
	ID, Name string
	Fields   []Field
	Quota    bool // the provider limits downloads per day
}

// Config holds the stored values of a provider: field name to value.
type Config map[string]string

// Query is what to search subtitles for.
type Query struct {
	Language, Kind, Path, Hash string // Kind "movie" or "episode"; Hash "" = unknown
	TMDBID, ParentTMDBID       int64
	Title                      string
	Year, Season, Episode      int
}

// Candidate is a subtitle a provider found.
type Candidate struct {
	Ref, Language string // Ref is the provider's own id for the subtitle
	HashMatch     bool   // found by the file hash
}

// Quota is what is left of a provider's downloads after a Download.
type Quota struct {
	Remaining int
	ResetAt   time.Time
	Counted   bool // Remaining is known
}

// Provider is a subtitle source.
type Provider interface {
	Info() Info
	// Available reports whether the provider can work at all (for example
	// a built-in API key is present).
	Available() bool
	Search(ctx context.Context, cfg Config, q Query) ([]Candidate, error)
	Download(ctx context.Context, cfg Config, c Candidate) ([]byte, Quota, error)
	// Test checks the settings; remaining is nil when unknown.
	Test(ctx context.Context, cfg Config) (remaining *int, err error)
}

var (
	// ErrQuota: the daily download limit is reached.
	ErrQuota = errors.New("subtitles: download quota reached")
	// ErrUnauthorized: the provider refused the credentials.
	ErrUnauthorized = errors.New("subtitles: credentials refused")
	// ErrUnavailable: the provider is down or unreachable.
	ErrUnavailable = errors.New("subtitles: provider unavailable")
	// ErrNotConfigured: a field of the provider is not set.
	ErrNotConfigured = errors.New("subtitles: provider not configured")
)

// RejectKey identifies a rejected subtitle across providers, such as
// "opensubtitles:123".
func RejectKey(providerID, ref string) string { return providerID + ":" + ref }
