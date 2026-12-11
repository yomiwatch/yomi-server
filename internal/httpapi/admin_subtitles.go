package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/subprovider"
	"github.com/yomiwatch/yomi-server/internal/subsettings"
)

// The plain types live in subsettings, so the subtitle worker can
// implement the service without importing httpapi.
type (
	// SubtitleStatus is the state of the subtitle worker.
	SubtitleStatus = subsettings.Status
	// SubtitleService is the subtitle worker as the admin API sees it. A
	// nil Config.SubtitleService means the feature is not configured: the
	// endpoints answer 409 subtitles_off.
	SubtitleService = subsettings.Service
)

// Errors a SubtitleService can return for the admin endpoints to map.
var (
	ErrSubtitlesOff     = subsettings.ErrOff      // 409 subtitles_off
	ErrSubtitleNotFound = subsettings.ErrNotFound // 404 subtitle_not_found
)

// getter reads settings for the subsettings readers.
func (a *API) subGetter(ctx context.Context) subsettings.Getter {
	return subsettings.DBGetter(ctx, a.rd)
}

// SubtitleLanguages are the wanted subtitle languages (ISO 639-1).
func (a *API) SubtitleLanguages(ctx context.Context) []string {
	return subsettings.Languages(a.subGetter(ctx), a.metadataLanguage(ctx))
}

// SubtitleTimes are the times of day the worker runs (HH:MM, local time).
func (a *API) SubtitleTimes(ctx context.Context) []string {
	return subsettings.Times(a.subGetter(ctx))
}

// subtitleSettings validates the subtitle fields of PUT /settings into set.
// It writes the error and returns false when one is invalid.
func (a *API) subtitleSettings(w http.ResponseWriter, langs, times *[]string, set map[string]string) bool {
	bad := func(code, msg string) bool {
		writeError(w, http.StatusBadRequest, code, msg)
		return false
	}
	if langs != nil {
		l, ok := subsettings.ParseLanguages(*langs)
		if !ok {
			return bad(apierr.CodeInvalidSubtitleLanguages, "subtitleLanguages must be at most 6 ISO 639-1 codes like nl or en")
		}
		// An empty list is stored as an empty value: "none", not "default".
		set[subsettings.KeyLanguages] = strings.Join(l, ",")
	}
	if times != nil {
		t, ok := subsettings.ParseTimes(*times)
		if !ok {
			return bad(apierr.CodeInvalidSubtitleTimes, "subtitleTimes must be 1 to 6 times like 03:00")
		}
		set[subsettings.KeyTimes] = strings.Join(t, ",")
	}
	return true
}

// --- endpoints ---

// subtitleService answers 409 subtitles_off and returns nil when the
// feature is not configured.
func (a *API) subtitleService(w http.ResponseWriter) SubtitleService {
	if a.cfg.SubtitleService == nil {
		writeError(w, http.StatusConflict, apierr.CodeSubtitlesOff, "subtitle downloads are not set up: enable a subtitle provider in the settings")
		return nil
	}
	return a.cfg.SubtitleService
}

// subtitleError maps a service error to a response.
func (a *API) subtitleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrSubtitlesOff):
		writeError(w, http.StatusConflict, apierr.CodeSubtitlesOff, "subtitle downloads are not set up: enable a subtitle provider in the settings")
	case errors.Is(err, subsettings.ErrItemNotFound):
		writeError(w, http.StatusNotFound, apierr.CodeItemNotFound, "item not found")
	case errors.Is(err, subsettings.ErrNotPlayable):
		writeError(w, http.StatusBadRequest, apierr.CodeNotPlayable, "only a movie or an episode can be synced")
	case errors.Is(err, ErrSubtitleNotFound):
		writeError(w, http.StatusNotFound, apierr.CodeSubtitleNotFound, "subtitle not found")
	case errors.Is(err, subsettings.ErrUnknownProvider):
		writeError(w, http.StatusBadRequest, apierr.CodeUnknownProvider, "unknown subtitle provider")
	case errors.Is(err, subsettings.ErrProviderUnavailable):
		writeError(w, http.StatusBadRequest, apierr.CodeProviderUnavailable, "this subtitle provider is not available")
	case errors.Is(err, subprovider.ErrNotConfigured):
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidProviderField, "the provider's settings are not complete")
	case errors.As(err, new(*subsettings.UpstreamError)):
		writeError(w, http.StatusBadGateway, apierr.CodeSubtitlesFailed, "subtitle provider: "+err.Error())
	default:
		a.internal(w, err)
	}
}

func (a *API) subtitleStatus(w http.ResponseWriter, r *http.Request) {
	svc := a.subtitleService(w)
	if svc == nil {
		return
	}
	st, err := svc.Status(r.Context())
	if err != nil {
		a.subtitleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// searchSubtitles queues a movie, episode, season or series; 202.
func (a *API) searchSubtitles(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	svc := a.subtitleService(w)
	if svc == nil {
		return
	}
	var one int
	err := a.rd.QueryRowContext(r.Context(), `SELECT 1 FROM items WHERE id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, apierr.CodeItemNotFound, "item not found")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	if err := svc.SearchNow(r.Context(), id); err != nil {
		a.subtitleError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// syncSubtitles queues a movie or episode for checking its subtitles
// again; 202. It needs no active provider.
func (a *API) syncSubtitles(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	svc := a.subtitleService(w)
	if svc == nil {
		return
	}
	if err := svc.SyncNow(r.Context(), id); err != nil {
		a.subtitleError(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (a *API) rejectSubtitle(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	svc := a.subtitleService(w)
	if svc == nil {
		return
	}
	if err := svc.Reject(r.Context(), id); err != nil {
		a.subtitleError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- providers ---

type providerFieldJSON struct {
	Name     string `json:"name"`
	Secret   bool   `json:"secret"`
	Optional bool   `json:"optional"`
	Max      int    `json:"max"`
	Value    string `json:"value,omitempty"` // never for a secret
	Set      bool   `json:"set"`
}

type providerJSON struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	Enabled    bool                `json:"enabled"`
	Available  bool                `json:"available"`
	Configured bool                `json:"configured"`
	Quota      bool                `json:"quota"`
	Remaining  *int                `json:"remaining"` // last known; nil: unknown or no quota
	Fields     []providerFieldJSON `json:"fields"`
}

// providerList is the providers in their stored order, as the admin sees them.
func (a *API) providerList(ctx context.Context) []providerJSON {
	get := a.subGetter(ctx)
	out := []providerJSON{}
	for _, s := range subsettings.Providers(get, a.cfg.SubtitleProviders) {
		info := s.Provider.Info()
		p := providerJSON{ID: info.ID, Name: info.Name, Enabled: s.Enabled, Available: s.Provider.Available(),
			Configured: s.Configured(), Quota: info.Quota, Fields: []providerFieldJSON{}}
		if info.Quota {
			p.Remaining = subsettings.ReadQuota(get, info.ID, a.now()).Remaining
		}
		for _, f := range info.Fields {
			v := s.Config[f.Name]
			pf := providerFieldJSON{Name: f.Name, Secret: f.Secret, Optional: f.Optional, Max: f.Max, Set: v != ""}
			if !f.Secret {
				pf.Value = v
			}
			p.Fields = append(p.Fields, pf)
		}
		out = append(out, p)
	}
	return out
}

func (a *API) getSubtitleProviders(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.providerList(r.Context()))
}

// provider finds a configured provider by id.
func (a *API) provider(id string) subprovider.Provider {
	for _, p := range a.cfg.SubtitleProviders {
		if p.Info().ID == id {
			return p
		}
	}
	return nil
}

// providerField validates and normalises a typed value of a provider field
// (white space around a value without spaces is dropped). ok is false when
// the field is unknown or the value invalid.
func providerField(fields []subprovider.Field, name, value string) (subprovider.Field, string, bool) {
	for _, f := range fields {
		if f.Name != name {
			continue
		}
		if !f.Space {
			value = strings.TrimSpace(value)
		}
		return f, value, subsettings.ValidField(f, value)
	}
	return subprovider.Field{}, "", false
}

// updateSettings applies set and clear, then the settings merge computes
// from the stored state, in one transaction. The write lock is taken first,
// so merge reads what no other writer can change before the commit.
func (a *API) updateSettings(ctx context.Context, set map[string]string, clear []string, merge func(subsettings.Getter) (map[string]string, error)) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	put := func(m map[string]string) error {
		for k, v := range m {
			if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
				ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
				return err
			}
		}
		return nil
	}
	// A write that changes nothing: it takes the write lock.
	if _, err := tx.ExecContext(ctx, `UPDATE settings SET value = value WHERE key = ?`, subsettings.KeyProviders); err != nil {
		return err
	}
	if err := put(set); err != nil {
		return err
	}
	for _, k := range clear {
		if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, k); err != nil {
			return err
		}
	}
	more, err := merge(func(key string) (string, bool) {
		var v string
		if tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v) != nil {
			return "", false
		}
		return v, true
	})
	if err != nil {
		return err
	}
	if err := put(more); err != nil {
		return err
	}
	return tx.Commit()
}

// putSubtitleProviders changes the order, the switches and the fields of
// the providers, all or nothing. Order lists ids first; the others follow in
// their order. A field "" clears it; a missing field stays.
func (a *API) putSubtitleProviders(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Order   []string                     `json:"order"`
		Enabled map[string]bool              `json:"enabled"`
		Fields  map[string]map[string]string `json:"fields"`
	}
	if !decode(w, r, &b) {
		return
	}
	ctx := r.Context()
	unknown := func() { writeError(w, http.StatusBadRequest, apierr.CodeUnknownProvider, "unknown subtitle provider") }
	for _, id := range b.Order {
		if a.provider(id) == nil {
			unknown()
			return
		}
	}
	for id := range b.Enabled {
		p := a.provider(id)
		if p == nil {
			unknown()
			return
		}
		if b.Enabled[id] && !p.Available() {
			writeError(w, http.StatusBadRequest, apierr.CodeProviderUnavailable, "this subtitle provider is not available")
			return
		}
	}
	set := map[string]string{}
	var clearKeys []string
	for id, fields := range b.Fields {
		p := a.provider(id)
		if p == nil {
			unknown()
			return
		}
		for name, v := range fields {
			f, v, ok := providerField(p.Info().Fields, name, v)
			if !ok {
				writeError(w, http.StatusBadRequest, apierr.CodeInvalidProviderField, "invalid value for "+id+" "+name)
				return
			}
			if v == "" {
				clearKeys = append(clearKeys, f.Key(id))
			} else {
				set[f.Key(id)] = v
			}
		}
	}
	// The stored order and switches are read, merged and written in one
	// transaction, so concurrent PUTs do not lose each other's changes.
	err := a.updateSettings(ctx, set, clearKeys, func(get subsettings.Getter) (map[string]string, error) {
		if b.Order == nil && b.Enabled == nil {
			return nil, nil
		}
		enabled := map[string]bool{}
		var ids []string
		for _, s := range subsettings.Providers(get, a.cfg.SubtitleProviders) {
			id := s.Provider.Info().ID
			enabled[id] = s.Enabled
			ids = append(ids, id)
		}
		order := []string{}
		for _, id := range append(append([]string{}, b.Order...), ids...) {
			if !slices.Contains(order, id) {
				order = append(order, id)
			}
		}
		for id, on := range b.Enabled {
			enabled[id] = on
		}
		type entry struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		}
		list := []entry{}
		for _, id := range order {
			list = append(list, entry{id, enabled[id]})
		}
		stored, _ := json.Marshal(list)
		return map[string]string{subsettings.KeyProviders: string(stored)}, nil
	})
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.providerList(ctx))
}

// testSubtitleProvider tests a provider with the stored settings, the typed
// ones over them; nothing is saved.
func (a *API) testSubtitleProvider(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p := a.provider(id)
	if p == nil {
		writeError(w, http.StatusBadRequest, apierr.CodeUnknownProvider, "unknown subtitle provider")
		return
	}
	var b struct {
		Fields map[string]string `json:"fields"`
	}
	if !decode(w, r, &b) {
		return
	}
	cfg := subprovider.Config{}
	for _, s := range subsettings.Providers(a.subGetter(r.Context()), a.cfg.SubtitleProviders) {
		if s.Provider.Info().ID == id {
			for k, v := range s.Config {
				cfg[k] = v
			}
		}
	}
	for name, v := range b.Fields {
		_, v, ok := providerField(p.Info().Fields, name, v)
		if !ok {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidProviderField, "invalid value for "+name)
			return
		}
		cfg[name] = v
	}
	svc := a.subtitleService(w)
	if svc == nil {
		return
	}
	rem, err := svc.TestProvider(r.Context(), id, cfg)
	if err != nil {
		a.subtitleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Remaining *int `json:"remaining"`
	}{rem})
}
