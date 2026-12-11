package httpapi

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/providers"
	"github.com/yomiwatch/yomi-server/internal/subprovider"
	"github.com/yomiwatch/yomi-server/internal/subsettings"
)

// providerEntries is every provider of the Providers page: TMDB, the
// subtitle providers, then the extra ones of Config.Providers.
func (a *API) providerEntries() []providers.Entry {
	all := []providers.Entry{{
		ID: "tmdb", Name: "TMDB", Kind: providers.KindMetadata,
		Fields: []subprovider.Field{{Name: "key", Setting: "tmdb_key", Secret: true, Optional: true, Max: 512}},
	}}
	for _, p := range a.cfg.SubtitleProviders {
		info := p.Info()
		all = append(all, providers.Entry{
			ID: info.ID, Name: info.Name, Kind: providers.KindSubtitles, Fields: info.Fields,
			Removable: true, Available: p.Available,
			Test: func(ctx context.Context, cfg subprovider.Config) (*int, error) {
				if a.cfg.SubtitleService == nil {
					return nil, ErrSubtitlesOff
				}
				return a.cfg.SubtitleService.TestProvider(ctx, info.ID, cfg)
			},
			DefaultAdded: func(get providers.Getter) bool {
				for _, s := range subsettings.Providers(subsettings.Getter(get), a.cfg.SubtitleProviders) {
					if s.Provider.Info().ID == info.ID && s.Enabled {
						return true
					}
				}
				for _, v := range providers.Config(providers.Getter(get), providers.Entry{ID: info.ID, Fields: info.Fields}) {
					if v != "" {
						return true
					}
				}
				return false
			},
		})
	}
	return append(all, a.cfg.Providers...)
}

type adminProviderJSON struct {
	ID         string              `json:"id"`
	Kind       providers.Kind      `json:"kind"`
	Name       string              `json:"name"`
	Added      bool                `json:"added"`
	Available  bool                `json:"available"`
	Configured bool                `json:"configured"`
	Removable  bool                `json:"removable"`
	Testable   bool                `json:"testable"`
	Quota      bool                `json:"quota"`
	Remaining  *int                `json:"remaining"`
	KeySource  *string             `json:"keySource,omitempty"` // tmdb only
	Fields     []providerFieldJSON `json:"fields"`
}

func (a *API) providerJSON(ctx context.Context, e providers.Entry, added bool) adminProviderJSON {
	get := a.subGetter(ctx)
	cfg := providers.Config(providers.Getter(get), e)
	p := adminProviderJSON{ID: e.ID, Kind: e.Kind, Name: e.Name, Added: added,
		Available: e.Available == nil || e.Available(), Configured: providers.Configured(e, cfg),
		Removable: e.Removable, Testable: e.Test != nil, Fields: []providerFieldJSON{}}
	if sp := a.provider(e.ID); sp != nil && sp.Info().Quota {
		p.Quota = true
		p.Remaining = subsettings.ReadQuota(get, e.ID, a.now()).Remaining
	}
	if e.ID == "tmdb" {
		src := a.tmdbKeySource(ctx)
		p.KeySource = &src
	}
	for _, f := range e.Fields {
		v := cfg[f.Name]
		pf := providerFieldJSON{Name: f.Name, Secret: f.Secret, Optional: f.Optional, Max: f.Max, Set: v != ""}
		if !f.Secret {
			pf.Value = v
		}
		p.Fields = append(p.Fields, pf)
	}
	return p
}

func (a *API) getProviders(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	all := a.providerEntries()
	added := providers.Added(providers.Getter(a.subGetter(ctx)), all)
	out := []adminProviderJSON{}
	for _, k := range providers.Kinds {
		for _, e := range all {
			if e.Kind == k {
				out = append(out, a.providerJSON(ctx, e, added[e.ID]))
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// entry finds the provider of the path; it writes unknown_provider if none.
func (a *API) entry(w http.ResponseWriter, r *http.Request) (providers.Entry, bool) {
	e, ok := providers.Find(a.providerEntries(), r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusBadRequest, apierr.CodeUnknownProvider, "unknown provider")
	}
	return e, ok
}

// changeProvider writes set and clearKeys, adds or removes e in the added
// ids (when add is set) and switches a subtitle provider on or off (when
// enable is set), in one transaction.
func (a *API) changeProvider(ctx context.Context, e providers.Entry, set map[string]string, clearKeys []string, add *bool, enable *bool) error {
	all := a.providerEntries()
	return a.updateSettings(ctx, set, clearKeys, func(get subsettings.Getter) (map[string]string, error) {
		more := map[string]string{}
		if add != nil {
			ids := []string{}
			now := providers.Added(providers.Getter(get), all)
			for _, x := range all { // registry order, so the list is stable
				on := now[x.ID]
				if x.ID == e.ID {
					on = *add
				}
				if on {
					ids = append(ids, x.ID)
				}
			}
			stored, _ := json.Marshal(ids)
			more[providers.KeyAdded] = string(stored)
		}
		if enable != nil {
			type item struct {
				ID      string `json:"id"`
				Enabled bool   `json:"enabled"`
			}
			list := []item{}
			for _, s := range subsettings.Providers(get, a.cfg.SubtitleProviders) {
				id := s.Provider.Info().ID
				list = append(list, item{id, id == e.ID && *enable || id != e.ID && s.Enabled})
			}
			stored, _ := json.Marshal(list)
			more[subsettings.KeyProviders] = string(stored)
		}
		return more, nil
	})
}

func (a *API) answerProvider(w http.ResponseWriter, ctx context.Context, e providers.Entry) {
	added := providers.Added(providers.Getter(a.subGetter(ctx)), a.providerEntries())
	writeJSON(w, http.StatusOK, a.providerJSON(ctx, e, added[e.ID]))
}

func (a *API) addProvider(w http.ResponseWriter, r *http.Request) {
	e, ok := a.entry(w, r)
	if !ok {
		return
	}
	on := true
	// Adding an available subtitle provider also switches it on.
	var enable *bool
	if e.Kind == providers.KindSubtitles && (e.Available == nil || e.Available()) {
		enable = &on
	}
	if err := a.changeProvider(r.Context(), e, nil, nil, &on, enable); err != nil {
		a.internal(w, err)
		return
	}
	a.answerProvider(w, r.Context(), e)
}

func (a *API) removeProvider(w http.ResponseWriter, r *http.Request) {
	e, ok := a.entry(w, r)
	if !ok {
		return
	}
	if !e.Removable {
		writeError(w, http.StatusConflict, apierr.CodeProviderNotRemovable, "this provider cannot be removed")
		return
	}
	var clearKeys []string
	for _, f := range e.Fields {
		clearKeys = append(clearKeys, f.Key(e.ID))
	}
	off := false
	var disable *bool
	if e.Kind == providers.KindSubtitles {
		disable = &off
	}
	if err := a.changeProvider(r.Context(), e, nil, clearKeys, &off, disable); err != nil {
		a.internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// typedFields validates typed values against the fields of e; the answer
// is name to normalised value. It writes the error and returns false.
func typedFields(w http.ResponseWriter, e providers.Entry, in map[string]string) (map[string]string, bool) {
	out := map[string]string{}
	for name, v := range in {
		_, v, ok := providerField(e.Fields, name, v)
		if !ok {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidProviderField, "invalid value for "+name)
			return nil, false
		}
		out[name] = v
	}
	return out, true
}

// putProvider sets the fields of an added provider; "" clears one.
func (a *API) putProvider(w http.ResponseWriter, r *http.Request) {
	e, ok := a.entry(w, r)
	if !ok {
		return
	}
	var b struct {
		Fields map[string]string `json:"fields"`
	}
	if !decode(w, r, &b) {
		return
	}
	ctx := r.Context()
	if !providers.Added(providers.Getter(a.subGetter(ctx)), a.providerEntries())[e.ID] {
		writeError(w, http.StatusBadRequest, apierr.CodeProviderNotAdded, "add the provider first")
		return
	}
	typed, ok := typedFields(w, e, b.Fields)
	if !ok {
		return
	}
	set := map[string]string{}
	var clearKeys []string
	for name, v := range typed {
		f, _, _ := providerField(e.Fields, name, v)
		if v == "" {
			clearKeys = append(clearKeys, f.Key(e.ID))
		} else {
			set[f.Key(e.ID)] = v
		}
	}
	if err := a.changeProvider(ctx, e, set, clearKeys, nil, nil); err != nil {
		a.internal(w, err)
		return
	}
	if e.ID == "tmdb" && len(set) > 0 { // a new key lets stalled re-fetches go on
		a.ResumeRatingRefetch()
		a.ResumeMetadataRefetch()
	}
	a.answerProvider(w, ctx, e)
}

// testProvider tests a provider with the stored settings, the typed ones
// over them; nothing is saved.
func (a *API) testProvider(w http.ResponseWriter, r *http.Request) {
	e, ok := a.entry(w, r)
	if !ok {
		return
	}
	if e.Test == nil {
		writeError(w, http.StatusBadRequest, apierr.CodeProviderNotTestable, "this provider has no test")
		return
	}
	var b struct {
		Fields map[string]string `json:"fields"`
	}
	if !decode(w, r, &b) {
		return
	}
	typed, ok := typedFields(w, e, b.Fields)
	if !ok {
		return
	}
	cfg := providers.Config(providers.Getter(a.subGetter(r.Context())), e)
	for k, v := range typed {
		cfg[k] = v
	}
	rem, err := e.Test(r.Context(), cfg)
	if err != nil {
		a.subtitleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Remaining *int `json:"remaining"`
	}{rem})
}

// storeProvidersAdded stores the added providers once, when that setting
// is absent (an upgrade or a new install), from what DefaultAdded says now.
// From then on only the Providers page changes it: switching a provider off
// or clearing its fields no longer takes it off the list.
func (a *API) storeProvidersAdded(ctx context.Context) {
	all := a.providerEntries()
	added := providers.Added(providers.Getter(a.subGetter(ctx)), all)
	ids := []string{}
	for _, e := range all { // registry order, as changeProvider stores it
		if added[e.ID] {
			ids = append(ids, e.ID)
		}
	}
	stored, _ := json.Marshal(ids)
	if _, err := a.db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO NOTHING`, providers.KeyAdded, string(stored)); err != nil {
		a.log.Error("storing the added providers", "err", err)
	}
}
