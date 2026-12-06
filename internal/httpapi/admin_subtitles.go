package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/apierr"
)

// Quota is what OpenSubtitles says is left of today's downloads.
// Remaining is nil while unknown (no response read yet).
type Quota struct {
	Remaining *int `json:"remaining"`
}

// SubtitleStatus is the state of the subtitle worker, for the Settings page.
type SubtitleStatus struct {
	Enabled         bool  `json:"enabled"` // a key is set and the worker is active
	DownloadedToday int   `json:"downloadedToday"`
	Remaining       *int  `json:"remaining"` // nil: unknown
	NextRun         int64 `json:"nextRun"`   // Unix seconds, 0 when none planned
	Running         bool  `json:"running"`
}

// Errors a SubtitleService can return for the admin endpoints to map.
var (
	// ErrSubtitlesOff: no key is set (409 subtitles_off).
	ErrSubtitlesOff = errors.New("subtitles are off")
	// ErrSubtitleNotFound: no such subtitle (404 subtitle_not_found).
	ErrSubtitleNotFound = errors.New("subtitle not found")
)

// SubtitleService is the subtitle worker as the admin API sees it. A nil
// Config.SubtitleService means the feature is not configured: the
// endpoints answer 409 subtitles_off.
type SubtitleService interface {
	// Test logs in and reads the quota ("Test" button).
	Test(ctx context.Context) (Quota, error)
	Status(ctx context.Context) (SubtitleStatus, error)
	// SearchNow queues the played files of a movie, episode, season or
	// series.
	SearchNow(ctx context.Context, itemID int64) error
	// Reject drops a subtitle and queues the next candidate.
	Reject(ctx context.Context, subtitleID int64) error
}

// --- settings ---

const (
	settingOSKey      = "opensubtitles_api_key"
	settingOSUser     = "opensubtitles_username"
	settingOSPassword = "opensubtitles_password"
	settingSubLangs   = "subtitle_languages"
	settingSubTimes   = "subtitle_times"
	defaultSubTimes   = "03:00,15:00"
	maxSubtitleLangs  = 6
	maxSubtitleTimes  = 6
)

// iso6391 are the ISO 639-1 language codes.
var iso6391 = func() map[string]bool {
	m := map[string]bool{}
	for _, c := range strings.Fields(`aa ab ae af ak am an ar as av ay az ba be bg bh bi bm bn bo br bs ca ce ch co cr cs cu cv cy da de dv dz ee el en eo es et eu fa ff fi fj fo fr fy ga gd gl gn gu gv ha he hi ho hr ht hu hy hz ia id ie ig ii ik io is it iu ja jv ka kg ki kj kk kl km kn ko kr ks ku kv kw ky la lb lg li ln lo lt lu lv mg mh mi mk ml mn mr ms mt my na nb nd ne ng nl nn no nr nv ny oc oj om or os pa pi pl ps pt qu rm rn ro ru rw sa sc sd se sg si sk sl sm sn so sq sr ss st su sv sw ta te tg th ti tk tl tn to tr ts tt tw ty ug uk ur uz ve vi vo wa wo xh yi yo za zh zu`) {
		m[c] = true
	}
	return m
}()

// subtitleLanguages normalises a list of language codes (lower case, no
// duplicates, order kept); ok is false for an unknown code or too many.
func subtitleLanguages(in []string) ([]string, bool) {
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
	return out, len(out) <= maxSubtitleLangs
}

// subtitleTimes validates HH:MM times (24 hours), sorted without duplicates.
func subtitleTimes(in []string) ([]string, bool) {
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
	return out, len(out) <= maxSubtitleTimes
}

func splitList(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(s, ",")
}

// SubtitleLanguages are the wanted subtitle languages (ISO 639-1), as set.
func (a *API) SubtitleLanguages(ctx context.Context) []string {
	l, _ := subtitleLanguages(splitList(a.setting(ctx, settingSubLangs)))
	return l
}

// SubtitleTimes are the times of day the worker runs (HH:MM, local time).
func (a *API) SubtitleTimes(ctx context.Context) []string {
	v := a.setting(ctx, settingSubTimes)
	if v == "" {
		v = defaultSubTimes
	}
	t, ok := subtitleTimes(splitList(v))
	if !ok {
		t, _ = subtitleTimes(splitList(defaultSubTimes))
	}
	return t
}

// validCredential checks a stored OpenSubtitles value: at most max
// characters and no control characters; spaces only when allowSpace.
func validCredential(s string, max int, allowSpace bool) bool {
	if len(s) > max {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (!allowSpace && r == ' ') {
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
	if !store(settingOSKey, key, 512, false, true) || !store(settingOSUser, user, 128, false, true) ||
		!store(settingOSPassword, password, 256, true, false) {
		return false
	}
	if langs != nil {
		l, ok := subtitleLanguages(*langs)
		if !ok {
			return bad(apierr.CodeInvalidSubtitleLanguages, "subtitleLanguages must be at most 6 ISO 639-1 codes like nl or en")
		}
		if len(l) == 0 {
			*clear = append(*clear, settingSubLangs)
		} else {
			set[settingSubLangs] = strings.Join(l, ",")
		}
	}
	if times != nil {
		t, ok := subtitleTimes(*times)
		if !ok {
			return bad(apierr.CodeInvalidSubtitleTimes, "subtitleTimes must be 1 to 6 times like 03:00")
		}
		set[settingSubTimes] = strings.Join(t, ",")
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
	default:
		writeError(w, http.StatusBadGateway, apierr.CodeSubtitlesFailed, "OpenSubtitles: "+err.Error())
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
