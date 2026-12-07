package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/subsettings"
)

// The plain types live in subsettings, so the subtitle worker can
// implement the service without importing httpapi.
type (
	// Quota is what OpenSubtitles says is left of today's downloads.
	Quota = subsettings.Quota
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

// validCredential checks a stored OpenSubtitles value: at most max
// characters (runes) and no control characters; spaces only when
// allowSpace, and then no other white space either.
func validCredential(s string, max int, allowSpace bool) bool {
	if utf8.RuneCountInString(s) > max {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
		if unicode.IsSpace(r) && !(allowSpace && r == ' ') {
			return false
		}
	}
	return true
}

// subtitleSettings validates the subtitle fields of PUT /settings into set
// and clear. It writes the error and returns false when one is invalid.
func (a *API) subtitleSettings(w http.ResponseWriter, key, user, password *string, langs, times *[]string, set map[string]string, clear *[]string) bool {
	bad := func(code, msg string) bool {
		writeError(w, http.StatusBadRequest, code, msg)
		return false
	}
	store := func(k string, v *string, max int, allowSpace bool, trim bool) bool {
		if v == nil {
			return true
		}
		s := *v
		if trim {
			s = strings.TrimSpace(s)
		}
		if !validCredential(s, max, allowSpace) {
			return bad(apierr.CodeInvalidOpenSubtitlesCredentials, "OpenSubtitles key, user name or password is invalid")
		}
		if s == "" {
			*clear = append(*clear, k)
		} else {
			set[k] = s
		}
		return true
	}
	if !store(subsettings.KeyAPIKey, key, 512, false, true) || !store(subsettings.KeyUsername, user, 128, false, true) ||
		!store(subsettings.KeyPassword, password, 256, true, false) {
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
		writeError(w, http.StatusConflict, apierr.CodeSubtitlesOff, "subtitle downloads are not set up: add an OpenSubtitles API key in the settings")
		return nil
	}
	return a.cfg.SubtitleService
}

// subtitleError maps a service error to a response.
func (a *API) subtitleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrSubtitlesOff):
		writeError(w, http.StatusConflict, apierr.CodeSubtitlesOff, "subtitle downloads are not set up: add an OpenSubtitles API key in the settings")
	case errors.Is(err, ErrSubtitleNotFound):
		writeError(w, http.StatusNotFound, apierr.CodeSubtitleNotFound, "subtitle not found")
	case errors.As(err, new(*subsettings.UpstreamError)):
		writeError(w, http.StatusBadGateway, apierr.CodeSubtitlesFailed, "OpenSubtitles: "+err.Error())
	default:
		a.internal(w, err)
	}
}

func (a *API) testSubtitles(w http.ResponseWriter, r *http.Request) {
	svc := a.subtitleService(w)
	if svc == nil {
		return
	}
	q, err := svc.Test(r.Context())
	if err != nil {
		a.subtitleError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, q)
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
