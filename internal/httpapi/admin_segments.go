package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/providers"
	"github.com/yomiwatch/yomi-server/internal/segments"
	"github.com/yomiwatch/yomi-server/internal/segsettings"
	"github.com/yomiwatch/yomi-server/internal/subsettings"
)

// segmentSourceJSON is a segment source on the Segments page.
type segmentSourceJSON struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	// Available is false for audio analysis when this server's ffmpeg has no
	// Chromaprint: listed, but it cannot be switched on.
	Available bool `json:"available"`
}

// segmentSources are the sources in their order: chapters, audio analysis
// and the added segment providers.
func (a *API) segmentSources(get subsettings.Getter) []segmentSourceJSON {
	all := a.providerEntries()
	out := []segmentSourceJSON{}
	for _, s := range segsettings.Sources(providers.Getter(get), all) {
		name, available := "Chapters", true
		switch s.ID {
		case segments.SourceChapters:
		case segments.SourceAudio:
			name, available = "Audio analysis", a.cfg.AudioAvailable
		default:
			if e, ok := providers.Find(all, s.ID); ok {
				name = e.Name
			}
		}
		out = append(out, segmentSourceJSON{ID: s.ID, Name: name, Enabled: s.Enabled, Available: available})
	}
	return out
}

func (a *API) getSegmentSources(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.segmentSources(a.subGetter(r.Context())))
}

// putSegmentSources changes the order and the switches of the sources.
// Order lists ids first; the others follow in their order.
func (a *API) putSegmentSources(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Order   []string        `json:"order"`
		Enabled map[string]bool `json:"enabled"`
	}
	if !decode(w, r, &b) {
		return
	}
	ctx := r.Context()
	all := a.providerEntries()
	added := segsettings.AddedProviders(providers.Getter(a.subGetter(ctx)), all)
	ids := slices.Clone(b.Order)
	for id := range b.Enabled {
		ids = append(ids, id)
	}
	for _, id := range ids {
		if id == segments.SourceChapters {
			continue
		}
		if id == segments.SourceAudio {
			if b.Enabled[id] && !a.cfg.AudioAvailable {
				writeError(w, http.StatusBadRequest, apierr.CodeSegmentSourceUnavailable, "this server's ffmpeg has no Chromaprint")
				return
			}
			continue
		}
		if e, ok := providers.Find(all, id); !ok || e.Kind != providers.KindSegments {
			writeError(w, http.StatusBadRequest, apierr.CodeUnknownProvider, "unknown segment source")
			return
		}
		if !slices.Contains(added, id) {
			writeError(w, http.StatusBadRequest, apierr.CodeProviderNotAdded, "add the provider first")
			return
		}
	}
	err := a.updateSettings(ctx, nil, nil, func(get subsettings.Getter) (map[string]string, error) {
		cur := segsettings.Sources(providers.Getter(get), all)
		enabled := map[string]bool{}
		var order []string
		for _, id := range b.Order {
			if !slices.Contains(order, id) {
				order = append(order, id)
			}
		}
		for _, s := range cur {
			enabled[s.ID] = s.Enabled
			if !slices.Contains(order, s.ID) {
				order = append(order, s.ID)
			}
		}
		for id, on := range b.Enabled {
			enabled[id] = on
		}
		list := []segments.Source{}
		for _, id := range order {
			if _, ok := enabled[id]; ok { // removed meanwhile: left out
				list = append(list, segments.Source{ID: id, Enabled: enabled[id]})
			}
		}
		stored, _ := json.Marshal(list)
		return map[string]string{segments.KeySources: string(stored)}, nil
	})
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.segmentSources(a.subGetter(ctx)))
}

func (a *API) segmentStatus(w http.ResponseWriter, r *http.Request) {
	svc := a.cfg.SegmentService
	if svc == nil {
		writeError(w, http.StatusConflict, apierr.CodeSegmentsOff, "the server runs without the segment worker")
		return
	}
	st, err := svc.Status(r.Context())
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// queueSegments asks the segment worker to look up a movie or episode
// first when its played file has no TheIntroDB lookup yet, so the next
// play has its segments. It does not wait for the lookup.
func (a *API) queueSegments(ctx context.Context, id int64, kind string) {
	svc := a.cfg.SegmentService
	if svc == nil || (kind != "movie" && kind != "episode") {
		return
	}
	var one int
	err := a.rd.QueryRowContext(ctx, `SELECT 1 FROM files pf WHERE pf.id = `+playedFile("?")+` AND pf.problem = ''
		AND NOT EXISTS (SELECT 1 FROM segment_lookups l WHERE l.file_id = pf.id AND l.source = ?)`,
		id, segments.SourceTheIntroDB).Scan(&one)
	switch {
	case err == nil:
		svc.Queue(id)
	case !errors.Is(err, sql.ErrNoRows) && ctx.Err() == nil:
		a.log.Warn("checking the segment lookup failed", "item", id, "err", err)
	}
}
