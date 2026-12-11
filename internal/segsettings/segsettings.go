// Package segsettings holds the plain types and readers of the segments
// feature shared by the admin API and the segment worker, so the worker
// does not need to import httpapi.
package segsettings

import (
	"context"

	"github.com/yomiwatch/yomi-server/internal/providers"
	"github.com/yomiwatch/yomi-server/internal/segments"
)

// KeyStoppedUntil keeps until when TheIntroDB's daily limit stops its
// lookups (Unix seconds), so a restart does not ask again before then.
const KeyStoppedUntil = "segment_stopped_until"

// Status is the state of the segment worker.
type Status struct {
	Enabled      bool `json:"enabled"`      // a source is on
	Files        int  `json:"files"`        // movies and episodes with a playable file
	WithSegments int  `json:"withSegments"` // of those, the ones whose file has a segment of an enabled source
	Queued       int  `json:"queued"`       // items asked for by a TV, waiting
	Running      bool `json:"running"`
	// StoppedUntil: TheIntroDB's daily limit was reached; lookups go on
	// then (Unix seconds). 0: not stopped.
	StoppedUntil int64 `json:"stoppedUntil"`
	// AudioAvailable: ffmpeg can fingerprint audio, so the audio source
	// can work.
	AudioAvailable bool `json:"audioAvailable"`
	AudioChecked   int  `json:"audioChecked"` // of AudioTotal, the ones whose file has an audio lookup
	AudioTotal     int  `json:"audioTotal"`   // episodes (season > 0) with a playable file
}

// Service is the segment worker as the admin and TV API see it.
type Service interface {
	Status(ctx context.Context) (Status, error)
	// Queue asks for a movie or episode to be looked up first; it does
	// not block.
	Queue(itemID int64)
}

// AddedProviders are the ids of the added segment providers, in registry
// order.
func AddedProviders(get providers.Getter, all []providers.Entry) []string {
	added := providers.Added(get, all)
	var out []string
	for _, e := range all {
		if e.Kind == providers.KindSegments && added[e.ID] {
			out = append(out, e.ID)
		}
	}
	return out
}

// Sources are the segment sources in their order, with their switches:
// chapters, the added segment providers and audio.
func Sources(get providers.Getter, all []providers.Entry) []segments.Source {
	return segments.Sources(get, AddedProviders(get, all))
}
