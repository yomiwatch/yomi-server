// Package subsettings holds the subtitle feature's settings keys, readers
// and the plain types shared by the admin API and the subtitle worker, so
// the worker does not need to import httpapi.
package subsettings

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/subprovider"
)

// Settings keys (the settings table).
const (
	KeyLanguages = "subtitle_languages" // comma list; "" (present) = none
	KeyTimes     = "subtitle_times"     // comma list of HH:MM
	// KeyAudioSync: check subtitles against the audio when a video has no
	// embedded text subtitle to compare with; "off" turns it off, anything
	// else (or absent) is on.
	KeyAudioSync = "subtitle_audio_sync"
)

// AudioSync reports whether subtitles are checked against the audio (on
// unless the setting is "off").
func AudioSync(get Getter) bool {
	v, _ := get(KeyAudioSync)
	return v != "off"
}

// DefaultTimes are the run times when none are set.
const DefaultTimes = "03:00,15:00"

// Limits of the lists.
const (
	MaxLanguages = 6
	MaxTimes     = 6
)

// Status is the state of the subtitle worker.
type Status struct {
	Enabled         bool  `json:"enabled"`         // a provider is active; when false only Running and Queued are set
	DownloadedToday int   `json:"downloadedToday"` // over the providers with a quota
	Remaining       *int  `json:"remaining"`       // sum over the providers with a quota; nil: unknown
	NextRun         int64 `json:"nextRun"`         // Unix seconds, 0 when none planned
	Running         bool  `json:"running"`
	Queued          int   `json:"queued"` // items waiting for SearchNow, Reject or SyncNow work
}

var (
	// ErrOff: no provider is active (409 subtitles_off).
	ErrOff = errors.New("subtitles are off")
	// ErrNotFound: no such subtitle (404 subtitle_not_found).
	ErrNotFound = errors.New("subtitle not found")
	// ErrUnknownProvider: no provider has this id (400 unknown_provider).
	ErrUnknownProvider = errors.New("unknown subtitle provider")
	// ErrProviderUnavailable: the provider is not available in this build
	// (400 provider_unavailable).
	ErrProviderUnavailable = errors.New("subtitle provider not available")
	// ErrItemNotFound: no such item (404 item_not_found).
	ErrItemNotFound = errors.New("item not found")
	// ErrNotPlayable: the item is not a movie or episode (400 not_playable).
	ErrNotPlayable = errors.New("not a movie or episode")
)

// UpstreamError is an error of a provider itself (502 subtitles_failed);
// any other error of a Service is Yomi's (500).
type UpstreamError struct{ Err error }

func (e *UpstreamError) Error() string { return e.Err.Error() }
func (e *UpstreamError) Unwrap() error { return e.Err }

// Service is the subtitle worker as the admin API sees it.
type Service interface {
	// TestProvider checks the settings cfg of a provider (nothing is
	// saved); remaining is nil when unknown or the provider has no quota.
	TestProvider(ctx context.Context, id string, cfg subprovider.Config) (remaining *int, err error)
	Status(ctx context.Context) (Status, error)
	// SearchNow queues the played files of a movie, episode, season or series.
	SearchNow(ctx context.Context, itemID int64) error
	// Reject drops a subtitle and queues the next candidate; it works
	// without an active provider too (nothing is queued then).
	Reject(ctx context.Context, subtitleID int64) error
	// SyncNow checks the subtitles of a movie or episode again; it works
	// without an active provider (nothing is downloaded).
	SyncNow(ctx context.Context, itemID int64) error
}

// Getter reads a setting; ok is false when the key is not stored.
type Getter func(key string) (value string, ok bool)

// DBGetter reads settings from db.
func DBGetter(ctx context.Context, db *sql.DB) Getter {
	return func(key string) (string, bool) {
		var v string
		if err := db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v); err != nil {
			return "", false
		}
		return v, true
	}
}

// iso6391 are the ISO 639-1 language codes.
var iso6391 = func() map[string]bool {
	m := map[string]bool{}
	for _, c := range strings.Fields(`aa ab ae af ak am an ar as av ay az ba be bg bh bi bm bn bo br bs ca ce ch co cr cs cu cv cy da de dv dz ee el en eo es et eu fa ff fi fj fo fr fy ga gd gl gn gu gv ha he hi ho hr ht hu hy hz ia id ie ig ii ik io is it iu ja jv ka kg ki kj kk kl km kn ko kr ks ku kv kw ky la lb lg li ln lo lt lu lv mg mh mi mk ml mn mr ms mt my na nb nd ne ng nl nn no nr nv ny oc oj om or os pa pi pl ps pt qu rm rn ro ru rw sa sc sd se sg si sk sl sm sn so sq sr ss st su sv sw ta te tg th ti tk tl tn to tr ts tt tw ty ug uk ur uz ve vi vo wa wo xh yi yo za zh zu`) {
		m[c] = true
	}
	return m
}()

// ParseLanguages normalises language codes (lower case, no duplicates,
// order kept); ok is false for an unknown code or too many.
func ParseLanguages(in []string) ([]string, bool) {
	out := []string{}
	seen := map[string]bool{}
	for _, l := range in {
		l = strings.ToLower(strings.TrimSpace(l))
		if !iso6391[l] {
			return nil, false
		}
		if !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	return out, len(out) <= MaxLanguages
}

// ParseTimes validates HH:MM times (24 hours); sorted, without duplicates.
func ParseTimes(in []string) ([]string, bool) {
	if len(in) == 0 {
		return nil, false
	}
	seen := map[string]bool{}
	out := []string{}
	for _, t := range in {
		t = strings.TrimSpace(t)
		if len(t) != 5 || t[2] != ':' || t[0] < '0' || t[0] > '2' || t[1] < '0' || t[1] > '9' ||
			t[3] < '0' || t[3] > '5' || t[4] < '0' || t[4] > '9' || t[:2] > "23" {
			return nil, false
		}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out, len(out) <= MaxTimes
}

// Languages are the wanted languages (ISO 639-1; never nil). Not stored:
// the language part of metadataLanguage ("nl-NL" gives "nl"), when valid.
// Stored "" means none. Invalid stored codes are dropped.
func Languages(get Getter, metadataLanguage string) []string {
	v, ok := get(KeyLanguages)
	if !ok {
		base, _, _ := strings.Cut(metadataLanguage, "-")
		if l, ok := ParseLanguages([]string{base}); ok && base != "" {
			return l
		}
		return []string{}
	}
	out := []string{}
	for _, c := range strings.Split(v, ",") {
		if l, ok := ParseLanguages([]string{c}); ok && !contains(out, l[0]) && len(out) < MaxLanguages {
			out = append(out, l[0])
		}
	}
	return out
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// Times are the times of day (HH:MM, server local time) the worker runs.
func Times(get Getter) []string {
	v, _ := get(KeyTimes)
	if t, ok := ParseTimes(strings.Split(v, ",")); ok && v != "" {
		return t
	}
	t, _ := ParseTimes(strings.Split(DefaultTimes, ","))
	return t
}
