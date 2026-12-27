package httpapi

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yomiwatch/yomi-connect-sdk-go/protocol"
	"github.com/yomiwatch/yomi-server/internal/apierr"
	"github.com/yomiwatch/yomi-server/internal/auth"
	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/compat"
	"github.com/yomiwatch/yomi-server/internal/connect"
	"github.com/yomiwatch/yomi-server/internal/events"
	"github.com/yomiwatch/yomi-server/internal/hw"
	"github.com/yomiwatch/yomi-server/internal/providers"
	"github.com/yomiwatch/yomi-server/internal/segsettings"
	"github.com/yomiwatch/yomi-server/internal/subs"
	"github.com/yomiwatch/yomi-server/internal/subsettings"
	"github.com/yomiwatch/yomi-server/internal/tmdb"
	"github.com/yomiwatch/yomi-server/internal/updates"
)

const (
	maxNameRunes       = 64
	maxDeviceNameRunes = 60
	defaultColor       = "amber"
)

// profileColors are the eight colour keys a profile can have; the apps map
// them to their own palette.
var profileColors = []string{"amber", "green", "blue", "purple", "pink", "coral", "lime", "sand"}

// --- profiles ---

// adminProfileJSON is a profile as the admin API shows it.
type adminProfileJSON struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	HasPin      bool   `json:"hasPin"`
	HouseholdID int64  `json:"householdId"`
	MaxAge      *int   `json:"maxAge"` // null: no limit
	// KidsOnly: the profile sees only titles for children (a genre for
	// children, Animation, Family or Kids, or set by hand), within MaxAge.
	KidsOnly bool `json:"kidsOnly"`
	// HideSpoilers: episodes not watched yet show no image or description.
	HideSpoilers bool `json:"hideSpoilers"`
	// AudioLanguage is the default audio language (ISO 639-1), "" = original.
	AudioLanguage string `json:"audioLanguage"`
	// SubtitleMode is "off", "always" or "foreign"; SubtitleLanguage is the
	// subtitle language (ISO 639-1), "" when the mode is off.
	SubtitleMode     string `json:"subtitleMode"`
	SubtitleLanguage string `json:"subtitleLanguage"`
}

func (a *API) adminProfiles(ctx context.Context) ([]adminProfileJSON, error) {
	rows, err := a.rd.QueryContext(ctx, `SELECT id, name, color, pin_hash IS NOT NULL, household_id, max_age, kids_only, hide_spoilers,
		audio_language, subtitle_mode, subtitle_language FROM profiles ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []adminProfileJSON{}
	for rows.Next() {
		var p adminProfileJSON
		var maxAge sql.NullInt64
		if err := rows.Scan(&p.ID, &p.Name, &p.Color, &p.HasPin, &p.HouseholdID, &maxAge, &p.KidsOnly, &p.HideSpoilers,
			&p.AudioLanguage, &p.SubtitleMode, &p.SubtitleLanguage); err != nil {
			return nil, err
		}
		if maxAge.Valid {
			v := int(maxAge.Int64)
			p.MaxAge = &v
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (a *API) listProfiles(w http.ResponseWriter, r *http.Request) {
	ps, err := a.adminProfiles(r.Context())
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ps)
}

type profileBody struct {
	Name        *string `json:"name"`
	Color       *string `json:"color"`
	HouseholdID *int64  `json:"householdId"`
	Pin         string  `json:"pin"` // only when creating; empty = no PIN
	// MaxAge is the age limit: absent = unchanged (no limit when creating),
	// null = no limit. checkProfile parses it into maxAge.
	MaxAge json.RawMessage `json:"maxAge"`
	// KidsOnly: absent = unchanged (when creating: on with an age limit of
	// 6 or 9, see kidsOnlyDefault).
	KidsOnly *bool `json:"kidsOnly"`
	// HideSpoilers: absent = unchanged (on when creating).
	HideSpoilers *bool `json:"hideSpoilers"`
	// AudioLanguage, SubtitleMode and SubtitleLanguage: absent = unchanged
	// (original audio and no subtitles when creating). A mode other than
	// "off" needs a language, in the body or already stored; "off" clears it.
	AudioLanguage    *string `json:"audioLanguage"`
	SubtitleMode     *string `json:"subtitleMode"`
	SubtitleLanguage *string `json:"subtitleLanguage"`

	maxAge *int
}

// kidsOnlyDefault reports whether a new profile with age limit maxAge
// sees only titles for children: with a limit of 9 or lower.
func kidsOnlyDefault(maxAge *int) bool { return maxAge != nil && *maxAge <= 9 }

// validLanguage reports whether code is a known 2-letter (ISO 639-1)
// language code.
func validLanguage(code string) bool { return code != "" && subs.ISO1(code) == code }

var subtitleModes = []string{"off", "always", "foreign"}

// errSubtitleLanguageRequired: a subtitle mode other than "off" without a
// language to go with it.
var errSubtitleLanguageRequired = errors.New("subtitleLanguage is required when subtitleMode is not off")

// resolveLanguages fills b's three language fields with the values to store
// for profile id (0 = a new profile): what b sends, else what the profile
// has, with the language cleared when the mode is off. It returns
// auth.ErrUnknownProfile for an unknown id and errSubtitleLanguageRequired
// when the result has a mode but no language.
func (a *API) resolveLanguages(ctx context.Context, id int64, b *profileBody) error {
	audio, mode, sub := "", "off", ""
	if id != 0 {
		err := a.db.QueryRowContext(ctx, `SELECT audio_language, subtitle_mode, subtitle_language FROM profiles WHERE id = ?`, id).
			Scan(&audio, &mode, &sub)
		if errors.Is(err, sql.ErrNoRows) {
			return auth.ErrUnknownProfile
		}
		if err != nil {
			return err
		}
	}
	if b.AudioLanguage != nil {
		audio = *b.AudioLanguage
	}
	if b.SubtitleMode != nil {
		mode = *b.SubtitleMode
	}
	if b.SubtitleLanguage != nil {
		sub = *b.SubtitleLanguage
	}
	if mode == "off" {
		sub = ""
	} else if sub == "" {
		return errSubtitleLanguageRequired
	}
	b.AudioLanguage, b.SubtitleMode, b.SubtitleLanguage = &audio, &mode, &sub
	return nil
}

// checkProfile validates b (and fills in b.maxAge) and writes a 400 if it
// is invalid; ok is false then.
func checkProfile(w http.ResponseWriter, b *profileBody) bool {
	if b.Name != nil {
		n := strings.TrimSpace(*b.Name)
		if n == "" || utf8.RuneCountInString(n) > maxNameRunes {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidProfileName, "name must have 1 to 64 characters")
			return false
		}
		*b.Name = n
	}
	if b.Color != nil && !slices.Contains(profileColors, *b.Color) {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidColor,
			"colour must be one of "+strings.Join(profileColors, ", "))
		return false
	}
	age, ok := parseAge(b.MaxAge, tmdb.ProfileAges())
	if !ok {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidMaxAge,
			"maxAge must be "+agesText(tmdb.ProfileAges())+" (an age of GET /rating-systems), or null (no limit)")
		return false
	}
	b.maxAge = age
	if b.AudioLanguage != nil && *b.AudioLanguage != "" && !validLanguage(*b.AudioLanguage) {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidAudioLanguage,
			"audioLanguage must be a 2-letter language code such as \"nl\", or \"\" for the original audio")
		return false
	}
	if b.SubtitleMode != nil && !slices.Contains(subtitleModes, *b.SubtitleMode) {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidSubtitleMode,
			"subtitleMode must be one of "+strings.Join(subtitleModes, ", "))
		return false
	}
	if b.SubtitleLanguage != nil && *b.SubtitleLanguage != "" && !validLanguage(*b.SubtitleLanguage) {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidSubtitleLanguage,
			"subtitleLanguage must be a 2-letter language code such as \"nl\"")
		return false
	}
	return true
}

func (a *API) createProfile(w http.ResponseWriter, r *http.Request) {
	var b profileBody
	if !decode(w, r, &b) {
		return
	}
	if b.Name == nil {
		writeError(w, http.StatusBadRequest, apierr.CodeProfileNameRequired, "name is missing")
		return
	}
	if !checkProfile(w, &b) {
		return
	}
	household, ok := a.resolveHousehold(w, r.Context(), b.HouseholdID)
	if !ok {
		return
	}
	if err := a.resolveLanguages(r.Context(), 0, &b); err != nil {
		a.pinError(w, err)
		return
	}
	p, err := a.insertProfile(r.Context(), household, &b)
	if err != nil {
		a.pinError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

// insertProfile adds the checked profile b to household, with its PIN when
// b has one; an invalid PIN (auth.ErrInvalidPIN) leaves no profile.
func (a *API) insertProfile(ctx context.Context, householdID int64, b *profileBody) (adminProfileJSON, error) {
	color := defaultColor
	if b.Color != nil {
		color = *b.Color
	}
	hide := b.HideSpoilers == nil || *b.HideSpoilers
	kids := kidsOnlyDefault(b.maxAge)
	if b.KidsOnly != nil {
		kids = *b.KidsOnly
	}
	if err := a.resolveLanguages(ctx, 0, b); err != nil {
		return adminProfileJSON{}, err
	}
	res, err := a.db.ExecContext(ctx, `INSERT INTO profiles(name, color, household_id, max_age, kids_only, hide_spoilers,
		audio_language, subtitle_mode, subtitle_language) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		*b.Name, color, householdID, b.maxAge, kids, hide, *b.AudioLanguage, *b.SubtitleMode, *b.SubtitleLanguage)
	if err != nil {
		return adminProfileJSON{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return adminProfileJSON{}, err
	}
	if b.Pin != "" {
		if err := a.auth.SetPIN(ctx, id, b.Pin); err != nil {
			if _, derr := a.db.ExecContext(context.WithoutCancel(ctx), `DELETE FROM profiles WHERE id = ?`, id); derr != nil {
				a.log.Warn("removing profile after a failed PIN failed", "err", derr)
			}
			return adminProfileJSON{}, err
		}
	}
	return adminProfileJSON{ID: id, Name: *b.Name, Color: color,
		HasPin: b.Pin != "", HouseholdID: householdID, MaxAge: b.maxAge, KidsOnly: kids, HideSpoilers: hide,
		AudioLanguage: *b.AudioLanguage, SubtitleMode: *b.SubtitleMode, SubtitleLanguage: *b.SubtitleLanguage}, nil
}

// updateProfile changes the fields that are sent. A new householdId signs
// the profile out on TVs outside that household at once.
func (a *API) updateProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var b profileBody
	if !decode(w, r, &b) {
		return
	}
	if !checkProfile(w, &b) {
		return
	}
	if b.HouseholdID != nil {
		if _, ok := a.householdExists(w, r.Context(), *b.HouseholdID); !ok {
			return
		}
	}
	if err := a.resolveLanguages(r.Context(), id, &b); err != nil {
		a.pinError(w, err) // maps ErrUnknownProfile to 404
		return
	}
	if b.HouseholdID != nil {
		if err := a.auth.MoveProfile(r.Context(), id, *b.HouseholdID); err != nil {
			a.pinError(w, err) // maps ErrUnknownProfile to 404
			return
		}
	}
	if err := a.changeProfile(r.Context(), id, &b); err != nil {
		a.pinError(w, err) // maps ErrUnknownProfile to 404
		return
	}
	if b.HouseholdID != nil || b.MaxAge != nil || b.KidsOnly != nil {
		a.stopDisallowedPlays(r.Context())
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) deleteProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := a.removeProfile(r.Context(), id); err != nil {
		a.pinError(w, err) // maps ErrUnknownProfile to 404
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// changeProfile sets the name, colour, age limit, kids-only, spoiler setting and
// language settings of profile id where b has them (checked already);
// auth.ErrUnknownProfile if there is no such profile.
func (a *API) changeProfile(ctx context.Context, id int64, b *profileBody) error {
	if err := a.resolveLanguages(ctx, id, b); err != nil {
		return err
	}
	res, err := a.db.ExecContext(ctx, `UPDATE profiles SET name = COALESCE(?, name), color = COALESCE(?, color),
		max_age = CASE WHEN ? THEN ? ELSE max_age END, kids_only = COALESCE(?, kids_only), hide_spoilers = COALESCE(?, hide_spoilers),
		audio_language = ?, subtitle_mode = ?, subtitle_language = ?
		WHERE id = ?`, b.Name, b.Color, b.MaxAge != nil, b.maxAge, b.KidsOnly, b.HideSpoilers,
		*b.AudioLanguage, *b.SubtitleMode, *b.SubtitleLanguage, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return auth.ErrUnknownProfile
	}
	return nil
}

// removeProfile deletes profile id (auth.ErrUnknownProfile if there is
// none) with the users tied to it and the TVs locked to it, stops their
// playback and records the TVs' removal (with byUser when a user of the
// web version removes it).
func (a *API) removeProfile(ctx context.Context, id int64) error {
	// The devices locked to the profile go with it (foreign key cascade, as
	// do the users tied to the profile): read them first, to stop their
	// playbacks and report their removal.
	_, devs, err := a.profileDependents(ctx, id)
	if err != nil {
		return err
	}
	res, err := a.db.ExecContext(ctx, `DELETE FROM profiles WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return auth.ErrUnknownProfile
	}
	for _, d := range devs {
		// No deviceId: the device is gone (and the reference would be cleared).
		a.event(ctx, events.Event{Kind: events.KindDeviceRemoved, Data: withByUser(ctx, map[string]any{"name": d.Name})})
		a.stopDevicePlays(d.ID, 0)
	}
	// The browser devices of the removed users went too.
	a.stopDisallowedPlays(ctx)
	return nil
}

type dependentUser struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
}

type dependentDevice struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// profileDependents returns the users tied to a profile and the TVs
// locked to it: what deleting the profile deletes with it (the users'
// browser devices go with the users).
func (a *API) profileDependents(ctx context.Context, id int64) ([]dependentUser, []dependentDevice, error) {
	users := []dependentUser{}
	rows, err := a.rd.QueryContext(ctx, `SELECT id, username FROM users WHERE profile_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var u dependentUser
		if err := rows.Scan(&u.ID, &u.Username); err != nil {
			return nil, nil, err
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	devs := []dependentDevice{}
	rows2, err := a.rd.QueryContext(ctx, `SELECT id, name FROM devices WHERE locked_profile_id = ? AND kind = 'tv' ORDER BY id`, id)
	if err != nil {
		return nil, nil, err
	}
	defer rows2.Close()
	for rows2.Next() {
		var d dependentDevice
		if err := rows2.Scan(&d.ID, &d.Name); err != nil {
			return nil, nil, err
		}
		devs = append(devs, d)
	}
	return users, devs, rows2.Err()
}

// profileDependentsHandler: GET /admin/api/v1/profiles/{id}/dependents,
// for the confirmation before deleting a profile.
func (a *API) profileDependentsHandler(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var one int
	err := a.rd.QueryRowContext(r.Context(), `SELECT 1 FROM profiles WHERE id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, apierr.CodeProfileNotFound, "profile not found")
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	users, devs, err := a.profileDependents(r.Context(), id)
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users, "devices": devs})
}

func (a *API) pinError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrInvalidPIN):
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidPIN, err.Error())
	case errors.Is(err, auth.ErrUnknownProfile):
		writeError(w, http.StatusNotFound, apierr.CodeProfileNotFound, "profile not found")
	case errors.Is(err, errSubtitleLanguageRequired):
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidSubtitleLanguage, err.Error())
	case errors.Is(err, auth.ErrProfileHasDependents):
		writeError(w, http.StatusConflict, apierr.CodeProfileHasDependents,
			"a device is locked to the profile or a user is tied to it; remove or unlock them first")
	default:
		a.internal(w, err)
	}
}

func (a *API) setPIN(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	var b struct {
		Pin string `json:"pin"`
	}
	if !decode(w, r, &b) {
		return
	}
	if err := a.auth.SetPIN(r.Context(), id, b.Pin); err != nil {
		a.pinError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) clearPIN(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	if err := a.auth.ClearPIN(r.Context(), id); err != nil {
		a.pinError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- devices ---

type deviceJSON struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	HouseholdID int64  `json:"householdId"`
	// LockedProfileID is the only profile the device may use; null: none.
	LockedProfileID *int64    `json:"lockedProfileId"`
	CreatedAt       time.Time `json:"createdAt"`
	LastSeen        time.Time `json:"lastSeen"`
	Capabilities    *capsJSON `json:"capabilities"`
	// ActiveFailures is the number of failure signatures that count (as
	// "active" in GET /devices/{id}/failures); LastFailedAt the latest
	// failure of any signature, nil without one.
	ActiveFailures int        `json:"activeFailures"`
	LastFailedAt   *time.Time `json:"lastFailedAt"`
	// PairedBy is the user who paired the TV; null: an administrator.
	PairedBy *pairedByJSON `json:"pairedBy"`
}

// pairedByJSON: Username is null once the user is removed.
type pairedByJSON struct {
	UserID   int64   `json:"userId"`
	Username *string `json:"username"`
}

// adminDevices lists the TVs (browser devices belong to user sessions and
// are not managed here); where adds conditions ("AND ...").
func (a *API) adminDevices(ctx context.Context, where string, args ...any) ([]deviceJSON, error) {
	rows, err := a.rd.QueryContext(ctx, `SELECT id, name, household_id, locked_profile_id, created_at, last_seen, capabilities_json,
		(SELECT COUNT(*) FROM play_failures f WHERE f.device_id = devices.id AND f.count >= ? AND f.last_failed > ?),
		(SELECT COALESCE(MAX(f.last_failed), 0) FROM play_failures f WHERE f.device_id = devices.id),
		paired_by_user_id, (SELECT username FROM users u WHERE u.id = devices.paired_by_user_id)
		FROM devices WHERE kind = 'tv' `+where+` ORDER BY id`, append([]any{failureThreshold, a.failureCutoff()}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []deviceJSON{}
	for rows.Next() {
		var d deviceJSON
		var created, seen, lastFailed int64
		var caps string
		var locked, pairedBy sql.NullInt64
		var pairedByName sql.NullString
		if err := rows.Scan(&d.ID, &d.Name, &d.HouseholdID, &locked, &created, &seen, &caps, &d.ActiveFailures, &lastFailed,
			&pairedBy, &pairedByName); err != nil {
			return nil, err
		}
		if pairedBy.Valid {
			d.PairedBy = &pairedByJSON{UserID: pairedBy.Int64}
			if pairedByName.Valid {
				d.PairedBy.Username = &pairedByName.String
			}
		}
		d.CreatedAt, d.LastSeen = time.Unix(created, 0).UTC(), time.Unix(seen, 0).UTC()
		if locked.Valid {
			d.LockedProfileID = &locked.Int64
		}
		if lastFailed > 0 {
			t := time.Unix(lastFailed, 0).UTC()
			d.LastFailedAt = &t
		}
		if caps != "" {
			var c capsJSON
			if json.Unmarshal([]byte(caps), &c) == nil {
				d.Capabilities = &c
			}
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// stopDevicePlays stops the playbacks on a device whose profile is not keep
// (keep 0: all of them).
func (a *API) stopDevicePlays(deviceID, keep int64) {
	a.mu.Lock()
	var stop []string
	for sid, rec := range a.plays {
		if rec.deviceID == deviceID && (keep == 0 || rec.profileID != keep) {
			stop = append(stop, sid)
			delete(a.plays, sid)
		}
	}
	a.mu.Unlock()
	for _, sid := range stop {
		a.cfg.Player.Stop(sid)
	}
}

func (a *API) listDevices(w http.ResponseWriter, r *http.Request) {
	ds, err := a.adminDevices(r.Context(), "")
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ds)
}

// updateDevice: PUT /admin/api/v1/devices/{id} {name?, householdId?, lockedProfileId?}.
// Moving a TV to another household ends its sessions of profiles of the old
// household at once; it keeps its device token. A device locked to a
// profile cannot move (unlock it first). lockedProfileId locks the device
// to a profile of its household (ending the sessions of other profiles),
// null unlocks it.
func (a *API) updateDevice(w http.ResponseWriter, r *http.Request) {
	id, ok := a.deviceExists(w, r)
	if !ok {
		return
	}
	var b struct {
		Name        *string `json:"name"`
		HouseholdID *int64  `json:"householdId"`
		// LockedProfileID: absent = unchanged, null = unlock.
		LockedProfileID json.RawMessage `json:"lockedProfileId"`
	}
	if !decode(w, r, &b) {
		return
	}
	ctx := r.Context()
	var lock *int64 // nil: unchanged; 0: unlock
	if len(b.LockedProfileID) > 0 {
		var v *int64
		if err := json.Unmarshal(b.LockedProfileID, &v); err != nil || (v != nil && *v <= 0) {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidJSON, "lockedProfileId must be a profile id or null")
			return
		}
		lock = new(int64)
		if v != nil {
			*lock = *v
		}
	}
	if b.Name != nil {
		n := strings.TrimSpace(*b.Name)
		if n == "" || utf8.RuneCountInString(n) > maxDeviceNameRunes {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidDeviceName, "device name must have 1 to 60 characters")
			return
		}
		b.Name = &n
	}
	if b.HouseholdID != nil {
		if _, ok := a.householdExists(w, ctx, *b.HouseholdID); !ok {
			return
		}
	}
	u := auth.DeviceUpdate{Name: b.Name, HouseholdID: b.HouseholdID, LockedProfileID: lock}
	switch err := a.auth.UpdateDevice(ctx, id, u); {
	case errors.Is(err, auth.ErrUnknownDevice):
		writeError(w, http.StatusNotFound, apierr.CodeDeviceNotFound, "device not found")
		return
	case errors.Is(err, auth.ErrUnknownProfile):
		writeError(w, http.StatusNotFound, apierr.CodeProfileNotFound, "profile not found")
		return
	case errors.Is(err, auth.ErrDeviceLocked):
		writeError(w, http.StatusConflict, apierr.CodeDeviceLockedToProfile,
			"the device is locked to a profile; unlock it before moving it")
		return
	case err != nil:
		a.internal(w, err)
		return
	}
	if b.HouseholdID != nil {
		a.stopDisallowedPlays(ctx)
	}
	if lock != nil && *lock != 0 {
		a.stopDevicePlays(id, *lock)
	}
	ds, err := a.adminDevices(ctx, "AND id = ?", id)
	if err != nil {
		a.internal(w, err)
		return
	}
	if len(ds) == 0 {
		writeError(w, http.StatusNotFound, apierr.CodeDeviceNotFound, "device not found")
		return
	}
	writeJSON(w, http.StatusOK, ds[0])
}

// claimDevice: POST /admin/api/v1/devices/claim {code, householdId?,
// lockedProfileId?}. First approve it as a local code; if that is unknown,
// claim it at Yomi Connect. The TV joins the household (required when
// there are several), locked to lockedProfileId (a profile of that
// household) when given.
func (a *API) claimDevice(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Code            string `json:"code"`
		HouseholdID     *int64 `json:"householdId"`
		LockedProfileID *int64 `json:"lockedProfileId"`
	}
	if !decode(w, r, &b) {
		return
	}
	ctx := r.Context()
	household, ok := a.resolveHousehold(w, ctx, b.HouseholdID)
	if !ok {
		return
	}
	target := auth.PairingTarget{HouseholdID: household}
	if b.LockedProfileID != nil {
		ok, err := a.exists(ctx, `SELECT EXISTS (SELECT 1 FROM profiles WHERE id = ? AND household_id = ?)`, *b.LockedProfileID, household)
		if err != nil {
			a.internal(w, err)
			return
		}
		if !ok {
			writeError(w, http.StatusNotFound, apierr.CodeProfileNotFound, "profile not found in the household")
			return
		}
		target.ProfileID = *b.LockedProfileID
	}
	err := a.auth.Approve(ctx, b.Code, target)
	if err == nil {
		writeJSON(w, http.StatusOK, map[string]string{"source": "local"})
		return
	}
	if !errors.Is(err, auth.ErrCodeNotApprovable) {
		a.internal(w, err)
		return
	}
	if a.cfg.Connect == nil {
		writeError(w, http.StatusNotFound, apierr.CodePairingCodeUnknown, "unknown or expired pairing code")
		return
	}
	if err := a.cfg.Connect.Claim(ctx, b.Code, target); err != nil {
		a.writeClaimError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"source": "connect"})
}

// writeClaimError answers a failed claim of a pairing code at Yomi Connect
// (admin and web API).
func (a *API) writeClaimError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, connect.ErrCodeUnknown):
		writeError(w, http.StatusNotFound, apierr.CodePairingCodeUnknown, "unknown or expired pairing code")
	case errors.Is(err, connect.ErrCodeExpired):
		writeError(w, http.StatusNotFound, apierr.CodePairingCodeExpired, err.Error())
	case errors.Is(err, connect.ErrCodeUsed):
		writeError(w, http.StatusConflict, apierr.CodePairingCodeUsed, err.Error())
	case errors.Is(err, connect.ErrTVTooOld):
		writeError(w, http.StatusConflict, apierr.CodeTVAppTooOld, err.Error())
	case errors.Is(err, connect.ErrTooMany):
		writeError(w, http.StatusTooManyRequests, apierr.CodeRateLimited, err.Error())
	case errors.Is(err, connect.ErrNotRegistered):
		writeError(w, http.StatusServiceUnavailable, apierr.CodeConnectNotRegistered, err.Error())
	case errors.Is(err, connect.ErrNoAddress):
		writeError(w, http.StatusServiceUnavailable, apierr.CodeConnectNoAddress, err.Error())
	case errors.Is(err, connect.ErrUnavailable):
		writeError(w, http.StatusBadGateway, apierr.CodeConnectUnreachable, err.Error())
	default:
		a.log.Warn("claiming pairing code failed", "err", err)
		writeError(w, http.StatusBadGateway, apierr.CodeConnectUnreachable, "pairing via Yomi Connect failed")
	}
}

func (a *API) deleteDevice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	// Only TVs: a browser device ends with its user session.
	var name string
	err := a.rd.QueryRowContext(r.Context(), `SELECT name FROM devices WHERE id = ? AND kind = 'tv'`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	if err := a.auth.RemoveDevice(r.Context(), id); err != nil {
		a.internal(w, err)
		return
	}
	// No deviceId: the device is gone (and the reference would be cleared).
	a.event(r.Context(), events.Event{Kind: events.KindDeviceRemoved, Data: map[string]any{"name": name}})
	a.stopDevicePlays(id, 0)
	w.WriteHeader(http.StatusNoContent)
}

// --- settings ---

type settingsJSON struct {
	ServerName string `json:"serverName"`
	CustomURL  string `json:"customUrl"` // stored setting
	// CustomURLEffective is the custom URL in use ("" if none);
	// CustomURLSource says where it came from: "env", "setting" or "".
	CustomURLEffective string `json:"customUrlEffective"`
	CustomURLSource    string `json:"customUrlSource"`
	// CustomURLRejected: the stored customUrl was rejected as invalid at
	// startup (and not changed since), so a restart will not apply it.
	CustomURLRejected bool `json:"customUrlRejected"`
	// AddressMode is the address mode in effect: "unset", "connect" or
	// "custom" (always custom with YOMI_CUSTOM_URL).
	AddressMode string `json:"addressMode"`

	HardwareMode        string `json:"hardwareMode"`        // "auto" or "cpu"
	MaxTranscodes       int    `json:"maxTranscodes"`       // effective limit
	MaxTranscodesSource string `json:"maxTranscodesSource"` // "setting", "env" or "default"
	TranscodeDir        string `json:"transcodeDir"`        // read-only
	// UploadMbps is the home upload speed in Mbit/s (1 to 10000); 0 = not set.
	UploadMbps int `json:"uploadMbps"`
	// TranscodeVideo: video may be converted (default); false = only
	// copied, with at most the audio converted.
	TranscodeVideo bool `json:"transcodeVideo"`

	OnboardingDone bool   `json:"onboardingDone"` // the web UI's first-run onboarding is finished
	RatingCountry  string `json:"ratingCountry"`  // ISO 3166-1, see GET /rating-systems
	// MetadataLanguage is the language of titles and overviews from TMDB
	// (TMDB format, e.g. "nl-NL"). The admin screen's language is the
	// browser's own choice, not a server setting.
	MetadataLanguage string `json:"metadataLanguage"`
	// UpdateCheck: the server may look up the latest version (default on).
	UpdateCheck bool `json:"updateCheck"`
	// AnnounceLAN: the server announces itself on the local network
	// (Bonjour) so the phone app can find it (default on).
	AnnounceLAN bool `json:"announceLan"`
	// Trailers: whether titles play their trailer (a trailer file or
	// TMDB's YouTube trailer relayed through the server): "auto" (by
	// itself on the title page, and with the Trailer button; the default),
	// "button" (only with the Trailer button) or "off" (none at all).
	Trailers string `json:"trailers"`

	// The subtitle languages are ISO 639-1 codes, the times HH:MM (server
	// local time) at which the worker searches. The providers have their
	// own endpoints.
	SubtitleLanguages []string `json:"subtitleLanguages"`
	SubtitleTimes     []string `json:"subtitleTimes"`
	// SubtitleAudioSync: videos without a built-in subtitle are checked
	// against the audio (default on).
	SubtitleAudioSync bool `json:"subtitleAudioSync"`
	// SubtitlePictureText: cues over text at the bottom of the picture
	// move to the top (default on).
	SubtitlePictureText bool `json:"subtitlePictureText"`
	// SegmentMovies, SegmentSeries: segments are looked up for movies and
	// for episodes (default on).
	SegmentMovies bool `json:"segmentMovies"`
	SegmentSeries bool `json:"segmentSeries"`
	// AdminConfirmPassword: changes in the admin screen to accounts,
	// access, TVs and settings need the password, at most every 10
	// minutes (default off).
	AdminConfirmPassword bool `json:"adminConfirmPassword"`
}

const (
	settingHardwareMode  = "hardware_mode"
	settingAddressMode   = "address_mode"
	settingMaxTranscodes = "max_transcodes"
	// settingUploadMbps is the home upload speed in Mbit/s; no default.
	settingUploadMbps = "upload_mbps"
	// settingTranscodeVideo is "false" when video is never converted;
	// unset or anything else: on.
	settingTranscodeVideo = "transcode_video"
	// settingOnboardingDone is "true" once the web UI's onboarding is
	// finished; migration v5 sets it for installs from before accounts.
	settingOnboardingDone = "onboarding_done"
	// settingUpdateCheck is "off" when the update check is disabled;
	// unset or anything else: on.
	settingUpdateCheck = "update_check"
	// settingAnnounceLAN is "off" when the Bonjour announcement is
	// disabled; unset or anything else: on.
	settingAnnounceLAN = "announce_lan"
	// settingTrailers is "button" (trailers only with the Trailer button)
	// or "off" (none at all); unset or anything else: "auto".
	settingTrailers = "trailers"
	// settingAdminConfirm is "on" when admin changes need a confirmed
	// password; unset or anything else: off.
	settingAdminConfirm  = "admin_confirm"
	defaultMaxTranscodes = 2
)

// adminConfirmPassword reports whether admin changes need a confirmed
// password (requireAdminConfirmed).
func (a *API) adminConfirmPassword(ctx context.Context) bool {
	return a.setting(ctx, settingAdminConfirm) == "on"
}

// onboardingDone reports whether the web UI's onboarding is finished.
func (a *API) onboardingDone(ctx context.Context) bool {
	return a.setting(ctx, settingOnboardingDone) == "true"
}

// effectiveMaxTranscodes applies the precedence setting > env > default.
func (a *API) effectiveMaxTranscodes(ctx context.Context) (int, string) {
	if n, err := strconv.Atoi(a.setting(ctx, settingMaxTranscodes)); err == nil && n >= 1 && n <= 8 {
		return n, "setting"
	}
	if a.cfg.MaxTranscodesEnv > 0 {
		return a.cfg.MaxTranscodesEnv, "env"
	}
	return defaultMaxTranscodes, "default"
}

// Values of the trailers setting.
const (
	trailersAuto   = "auto"
	trailersButton = "button"
	trailersOff    = "off"
)

// trailersMode is the trailers setting: trailersAuto, trailersButton or
// trailersOff.
func (a *API) trailersMode(ctx context.Context) string {
	switch v := a.setting(ctx, settingTrailers); v {
	case trailersButton, trailersOff:
		return v
	}
	return trailersAuto
}

// trailersOn reports whether titles play trailers at all.
func (a *API) trailersOn(ctx context.Context) bool {
	return a.trailersMode(ctx) != trailersOff
}

// transcodeVideo reports whether video may be transcoded (default true).
func (a *API) transcodeVideo(ctx context.Context) bool {
	return a.setting(ctx, settingTranscodeVideo) != "false"
}

// uploadMbps is the upload speed setting (1 to 10000), 0 when not set (or
// unreadable): then there is no server budget.
func (a *API) uploadMbps(ctx context.Context) int {
	if n, err := strconv.Atoi(a.setting(ctx, settingUploadMbps)); err == nil && n >= 1 && n <= 10000 {
		return n
	}
	return 0
}

func (a *API) currentSettings(r *http.Request) settingsJSON {
	ctx := r.Context()
	ad := a.address()
	s := settingsJSON{ServerName: a.ServerName(ctx),
		CustomURL: a.setting(ctx, "custom_url"), CustomURLEffective: ad.customURL, AddressMode: ad.mode}
	if s.CustomURLEffective != "" {
		s.CustomURLSource = ad.source
	}
	s.CustomURLRejected = a.cfg.CustomURLRejected != "" && strings.TrimSpace(s.CustomURL) == a.cfg.CustomURLRejected
	s.HardwareMode = "auto"
	if a.setting(ctx, settingHardwareMode) == "cpu" {
		s.HardwareMode = "cpu"
	}
	s.MaxTranscodes, s.MaxTranscodesSource = a.effectiveMaxTranscodes(ctx)
	s.TranscodeDir = a.cfg.TranscodeDir
	s.UploadMbps = a.uploadMbps(ctx)
	s.TranscodeVideo = a.transcodeVideo(ctx)
	s.OnboardingDone = a.onboardingDone(ctx)
	s.RatingCountry = a.ratingCountry(ctx)
	s.MetadataLanguage = a.metadataLanguage(ctx)
	s.UpdateCheck = a.setting(ctx, settingUpdateCheck) != "off"
	s.AnnounceLAN = a.AnnounceOnLAN(ctx)
	s.Trailers = a.trailersMode(ctx)
	s.SubtitleLanguages = a.SubtitleLanguages(ctx)
	s.SubtitleTimes = a.SubtitleTimes(ctx)
	s.SubtitleAudioSync = subsettings.AudioSync(a.subGetter(ctx))
	s.SubtitlePictureText = subsettings.PictureText(a.subGetter(ctx))
	kinds := segsettings.Kinds(providers.Getter(a.subGetter(ctx)))
	s.SegmentMovies = slices.Contains(kinds, "movie")
	s.SegmentSeries = slices.Contains(kinds, "episode")
	s.AdminConfirmPassword = a.adminConfirmPassword(ctx)
	return s
}

// tmdbKeySource says where the TMDB key in use comes from: "own", "connect",
// "builtin" or "" (none).
func (a *API) tmdbKeySource(ctx context.Context) string {
	switch {
	case a.setting(ctx, "tmdb_key") != "":
		return "own"
	case a.cfg.Connect != nil && a.cfg.Connect.TMDBKey() != "":
		return "connect"
	case a.cfg.BuiltinTMDBKey != "":
		return "builtin"
	}
	return ""
}

// getSettings returns the settings; the TMDB key itself is never returned.
func (a *API) getSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.currentSettings(r))
}

// putSettings only changes the fields that are sent. customUrl "" clears
// the custom URL. A changed addressMode, or customUrl while the mode is
// custom, takes effect right away (not with YOMI_CUSTOM_URL, which always
// wins).
func (a *API) putSettings(w http.ResponseWriter, r *http.Request) {
	var b struct {
		ServerName *string `json:"serverName"`
		CustomURL  *string `json:"customUrl"`
		// AddressMode: "unset", "connect" or "custom" (needs a custom URL).
		AddressMode *string `json:"addressMode"`

		HardwareMode   *string         `json:"hardwareMode"`
		MaxTranscodes  json.RawMessage `json:"maxTranscodes"` // absent: unchanged; null: clear
		UploadMbps     json.RawMessage `json:"uploadMbps"`    // absent: unchanged; null or 0: clear
		TranscodeVideo *bool           `json:"transcodeVideo"`

		OnboardingDone *bool   `json:"onboardingDone"`
		RatingCountry  *string `json:"ratingCountry"`

		MetadataLanguage *string `json:"metadataLanguage"`
		UpdateCheck      *bool   `json:"updateCheck"`
		AnnounceLAN      *bool   `json:"announceLan"`
		Trailers         *string `json:"trailers"`

		// Languages and times replace the list.
		SubtitleLanguages   *[]string `json:"subtitleLanguages"`
		SubtitleTimes       *[]string `json:"subtitleTimes"`
		SubtitleAudioSync   *bool     `json:"subtitleAudioSync"`
		SubtitlePictureText *bool     `json:"subtitlePictureText"`

		SegmentMovies *bool `json:"segmentMovies"`
		SegmentSeries *bool `json:"segmentSeries"`

		AdminConfirmPassword *bool `json:"adminConfirmPassword"`
	}
	if !decode(w, r, &b) {
		return
	}
	set := map[string]string{}
	var clearKeys []string
	if !a.subtitleSettings(w, b.SubtitleLanguages, b.SubtitleTimes, set) {
		return
	}
	refetch := false
	if b.RatingCountry != nil {
		c := strings.ToUpper(strings.TrimSpace(*b.RatingCountry))
		if !tmdb.SupportedRatingCountry(c) {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidRatingCountry, "ratingCountry must be a country of GET /rating-systems")
			return
		}
		set[settingRatingCountry] = c
		refetch = c != a.ratingCountry(r.Context())
	}
	refetchMetadata := false
	if b.MetadataLanguage != nil {
		l := *b.MetadataLanguage
		if !tmdb.ValidLanguage(l) {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidMetadataLanguage, "metadataLanguage must be a TMDB language like nl-NL or en-US")
			return
		}
		set[settingMetadataLanguage] = l
		refetchMetadata = l != a.metadataLanguage(r.Context())
	}
	if b.ServerName != nil {
		n, ok := validServerName(*b.ServerName)
		if !ok {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidServerName, "server name must have 1 to 64 characters")
			return
		}
		set["server_name"] = n
	}
	if b.CustomURL != nil {
		u := strings.TrimSpace(*b.CustomURL)
		if u != "" {
			if err := protocol.ValidCustomURL(u, connect.Zone); err != nil {
				writeError(w, http.StatusBadRequest, apierr.CodeInvalidCustomURL, "custom URL is invalid: "+err.Error())
				return
			}
		}
		set["custom_url"] = u
	}
	if b.AddressMode != nil {
		// "Set up later" would switch internet access off in VPS mode,
		// where everyone (the owner too) is outside: a lock-out.
		if a.cfg.VPS && *b.AddressMode == AddressUnset {
			writeError(w, http.StatusConflict, apierr.CodeVPSFixed, "this setting is fixed on a VPS: an address (Yomi Connect or a custom URL) is required")
			return
		}
		switch *b.AddressMode {
		case AddressUnset, AddressConnect, AddressCustom:
			set[settingAddressMode] = *b.AddressMode
		default:
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidAddressMode, "addressMode must be unset, connect or custom")
			return
		}
	}
	if b.HardwareMode != nil {
		if *b.HardwareMode != "auto" && *b.HardwareMode != "cpu" {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidHardwareMode, "hardwareMode must be auto or cpu")
			return
		}
		set[settingHardwareMode] = *b.HardwareMode
	}
	if b.TranscodeVideo != nil {
		set[settingTranscodeVideo] = strconv.FormatBool(*b.TranscodeVideo)
	}

	if b.OnboardingDone != nil {
		set[settingOnboardingDone] = strconv.FormatBool(*b.OnboardingDone)
	}
	if b.SubtitleAudioSync != nil {
		if *b.SubtitleAudioSync {
			clearKeys = append(clearKeys, subsettings.KeyAudioSync)
		} else {
			set[subsettings.KeyAudioSync] = "off"
		}
	}
	if b.SubtitlePictureText != nil {
		if *b.SubtitlePictureText {
			clearKeys = append(clearKeys, subsettings.KeyPictureText)
		} else {
			set[subsettings.KeyPictureText] = "off"
		}
	}
	if b.SegmentMovies != nil {
		if *b.SegmentMovies {
			clearKeys = append(clearKeys, segsettings.KeyMovies)
		} else {
			set[segsettings.KeyMovies] = "off"
		}
	}
	if b.SegmentSeries != nil {
		if *b.SegmentSeries {
			clearKeys = append(clearKeys, segsettings.KeySeries)
		} else {
			set[segsettings.KeySeries] = "off"
		}
	}
	if b.AdminConfirmPassword != nil {
		if *b.AdminConfirmPassword {
			set[settingAdminConfirm] = "on"
		} else {
			clearKeys = append(clearKeys, settingAdminConfirm)
		}
	}
	if b.UpdateCheck != nil {
		if *b.UpdateCheck {
			clearKeys = append(clearKeys, settingUpdateCheck)
		} else {
			set[settingUpdateCheck] = "off"
		}
	}
	if b.AnnounceLAN != nil {
		if *b.AnnounceLAN {
			clearKeys = append(clearKeys, settingAnnounceLAN)
		} else {
			set[settingAnnounceLAN] = "off"
		}
	}
	if b.Trailers != nil {
		switch *b.Trailers {
		case trailersAuto:
			clearKeys = append(clearKeys, settingTrailers)
		case trailersButton, trailersOff:
			set[settingTrailers] = *b.Trailers
		default:
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidTrailers, "trailers must be auto, button or off")
			return
		}
	}
	if b.UploadMbps != nil {
		var n int
		if string(b.UploadMbps) == "null" {
			clearKeys = append(clearKeys, settingUploadMbps)
		} else if err := json.Unmarshal(b.UploadMbps, &n); err != nil || n < 0 || n > 10000 {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidUploadSpeed, "uploadMbps must be a whole number from 1 to 10000 (or 0/null to clear)")
			return
		} else if n == 0 {
			clearKeys = append(clearKeys, settingUploadMbps)
		} else {
			set[settingUploadMbps] = strconv.Itoa(n)
		}
	}
	if b.MaxTranscodes != nil {
		if string(b.MaxTranscodes) == "null" {
			clearKeys = append(clearKeys, settingMaxTranscodes)
		} else {
			var n int
			if err := json.Unmarshal(b.MaxTranscodes, &n); err != nil || n < 1 || n > 8 {
				writeError(w, http.StatusBadRequest, apierr.CodeInvalidMaxTranscodes, "maxTranscodes must be a whole number from 1 to 8, or null")
				return
			}
			set[settingMaxTranscodes] = strconv.Itoa(n)
		}
	}
	// The address is applied live first; if storing then fails, that is
	// undone, so what runs and what is stored agree.
	var undo func()
	if b.AddressMode != nil || b.CustomURL != nil {
		a.addrMu.Lock()
		defer a.addrMu.Unlock()
		var ok bool
		if undo, ok = a.applyAddress(w, r, b.AddressMode, b.CustomURL); !ok {
			return
		}
	}
	if err := a.storeSettings(r.Context(), set, clearKeys); err != nil {
		if undo != nil {
			undo()
		}
		a.internal(w, err)
		return
	}
	if b.MaxTranscodes != nil {
		n, _ := a.effectiveMaxTranscodes(r.Context())
		a.cfg.Player.SetMaxTranscodes(n)
	}
	switch {
	case refetch:
		a.restartRatingRefetch() // after storing the country, under the re-fetch lock
	}
	if b.MetadataLanguage != nil {
		a.forgetMetadataLanguage()
	}
	switch {
	case refetchMetadata:
		a.restartMetadataRefetch() // after storing the language, under the re-fetch lock
	}
	writeJSON(w, http.StatusOK, a.currentSettings(r))
}

// storeSettings writes set (and removes the keys in clear) in one
// transaction: all or nothing.
func (a *API) storeSettings(ctx context.Context, set map[string]string, clear []string) error {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for k, v := range set {
		if _, err := tx.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES(?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
			return err
		}
	}
	for _, k := range clear {
		if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, k); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// applyAddress puts a changed address mode or custom URL into effect
// (validated already; nil means unchanged), before it is stored; a.addrMu
// is locked. It answers the request and returns false on an error; on
// success undo (nil when nothing changed) restores the previous address
// (but not internet access, which leaving Connect mode turns off).
// With YOMI_CUSTOM_URL nothing changes.
func (a *API) applyAddress(w http.ResponseWriter, r *http.Request, mode, customURL *string) (undo func(), ok bool) {
	cur := a.address()
	if cur.source == "env" {
		return nil, true
	}
	next := address{mode: cur.mode}
	if mode != nil {
		next.mode = *mode
	}
	if next.mode == AddressCustom {
		u := strings.TrimSpace(a.setting(r.Context(), "custom_url"))
		if customURL != nil {
			u = strings.TrimSpace(*customURL)
		} else if u != "" && protocol.ValidCustomURL(u, connect.Zone) != nil {
			u = "" // the stored one was rejected
		}
		if u == "" {
			writeError(w, http.StatusBadRequest, apierr.CodeInvalidCustomURL, "an own address needs a custom URL")
			return nil, false
		}
		next.customURL, next.source = u, "setting"
	}
	if next == cur {
		return nil, true
	}
	// Leaving Connect mode with internet access on: first one address
	// update without the public port, so <id>.yomi.direct points back at
	// the LAN IP before Connect stops (nothing would update it after).
	// A Connect failure is only logged by the service; a local one stops
	// the change here, before anything changed. On a VPS the port is
	// fixed and the public IP is the only one, so there is nothing to undo.
	leaving := cur.mode == AddressConnect && next.mode != AddressConnect
	if leaving && a.cfg.Connect != nil && a.cfg.Connect.Internet().Port > 0 {
		if err := a.cfg.Connect.SetInternetPort(r.Context(), 0); err != nil &&
			!errors.Is(err, connect.ErrNotRegistered) && !errors.Is(err, connect.ErrVPSFixed) {
			a.internal(w, err)
			return nil, false
		}
	}
	if err := a.setAddress(next); err != nil {
		a.internal(w, err)
		return nil, false
	}
	undo = func() {
		if err := a.setAddress(cur); err != nil {
			a.log.Error("restoring the previous address failed", "err", err)
		}
	}
	// Any change of the address mode turns the admin switch off.
	if cur.mode != next.mode {
		if err := a.clearInternetAdmin(r.Context()); err != nil {
			undo()
			a.internal(w, err)
			return nil, false
		}
	}
	// Leaving Connect mode turns internet access off, so coming back never
	// opens the server to the internet again without asking. Connect has
	// stopped by now, so nothing writes the setting meanwhile.
	if leaving {
		if _, err := a.db.ExecContext(r.Context(), `DELETE FROM settings WHERE key = ?`, internetSettingKey); err != nil {
			undo()
			a.internal(w, err)
			return nil, false
		}
	}
	return undo, true
}

// setAddress applies ad live (through cfg.Address) and makes it the
// address in effect.
func (a *API) setAddress(ad address) error {
	if a.cfg.Address != nil {
		if err := a.cfg.Address.ApplyAddress(ad.mode, ad.customURL); err != nil {
			return err
		}
	}
	a.mu.Lock()
	a.addr = ad
	a.mu.Unlock()
	return nil
}

// hardwareRetestTimeout caps "Test hardware again"; a variable for tests.
var hardwareRetestTimeout = 2 * time.Minute

// retestHardware: POST /admin/api/v1/hardware/test. The test runs detached
// from the request (a closed browser tab does not abort it) with a limit of
// two minutes; once that has passed, the previous hardware stays.
func (a *API) retestHardware(w http.ResponseWriter, r *http.Request) {
	if a.cfg.RetestHardware == nil {
		writeError(w, http.StatusServiceUnavailable, apierr.CodeHardwareTestUnavailable, "hardware testing is not available")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), hardwareRetestTimeout)
	defer cancel()
	h := a.cfg.RetestHardware(ctx)
	if ctx.Err() != nil { // half-finished test: would wrongly give "cpu"
		writeError(w, http.StatusGatewayTimeout, apierr.CodeHardwareTestTimeout, "the hardware test took too long; the previous setting stays in use")
		return
	}
	a.hwMu.Lock()
	if err := hw.Save(ctx, a.db, h); err != nil {
		a.hwMu.Unlock()
		a.internal(w, err)
		return
	}
	a.mu.Lock()
	a.hardware, a.hardwarePending = h, false // a retest also ends the first test
	a.mu.Unlock()
	a.hwMu.Unlock()
	a.event(ctx, events.Event{Kind: events.KindHardwareTested, Data: map[string]any{"kind": h.Kind}})
	writeJSON(w, http.StatusOK, h)
}

// --- playback failures ---

type failureJSON struct {
	Signature    string     `json:"signature"`
	Count        int        `json:"count"`
	LastFailedAt *time.Time `json:"lastFailedAt"` // null: from before this version
	Active       bool       `json:"active"`       // counts in the playback decision
}

// deviceExists writes a 404 unless the path's id is a TV.
func (a *API) deviceExists(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return 0, false
	}
	var one int
	err := a.rd.QueryRowContext(r.Context(), `SELECT 1 FROM devices WHERE id = ? AND kind = 'tv'`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, apierr.CodeDeviceNotFound, "device not found")
		return 0, false
	}
	if err != nil {
		a.internal(w, err)
		return 0, false
	}
	return id, true
}

// failureDeviceExists is deviceExists for the failure routes, which also
// take a browser: its playback problems are reset here like a TV's.
func (a *API) failureDeviceExists(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return 0, false
	}
	var one int
	err := a.rd.QueryRowContext(r.Context(), `SELECT 1 FROM devices WHERE id = ? AND kind IN ('tv', 'browser')`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, apierr.CodeDeviceNotFound, "device not found")
		return 0, false
	}
	if err != nil {
		a.internal(w, err)
		return 0, false
	}
	return id, true
}

// browserDeviceJSON is a browser with playback problems: Name is its
// User-Agent, Username its user (null once removed).
type browserDeviceJSON struct {
	ID             int64      `json:"id"`
	Name           string     `json:"name"`
	Username       *string    `json:"username"`
	LastSeen       time.Time  `json:"lastSeen"`
	ActiveFailures int        `json:"activeFailures"`
	LastFailedAt   *time.Time `json:"lastFailedAt"`
}

// listBrowserDevices: GET /admin/api/v1/browser-devices lists the browsers
// with an active playback problem (they are not in GET /devices), most
// recently seen first, so their problems can be reset.
func (a *API) listBrowserDevices(w http.ResponseWriter, r *http.Request) {
	rows, err := a.rd.QueryContext(r.Context(), `SELECT d.id, d.name, u.username, d.last_seen,
		(SELECT COUNT(*) FROM play_failures f WHERE f.device_id = d.id AND f.count >= ? AND f.last_failed > ?) AS active,
		(SELECT COALESCE(MAX(f.last_failed), 0) FROM play_failures f WHERE f.device_id = d.id)
		FROM devices d LEFT JOIN users u ON u.id = d.user_id
		WHERE d.kind = 'browser' AND active > 0 ORDER BY d.last_seen DESC, d.id`, failureThreshold, a.failureCutoff())
	if err != nil {
		a.internal(w, err)
		return
	}
	defer rows.Close()
	out := []browserDeviceJSON{}
	for rows.Next() {
		var b browserDeviceJSON
		var username sql.NullString
		var seen, lastFailed int64
		if err := rows.Scan(&b.ID, &b.Name, &username, &seen, &b.ActiveFailures, &lastFailed); err != nil {
			a.internal(w, err)
			return
		}
		if username.Valid {
			b.Username = &username.String
		}
		b.LastSeen = time.Unix(seen, 0).UTC()
		if lastFailed > 0 {
			t := time.Unix(lastFailed, 0).UTC()
			b.LastFailedAt = &t
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// listFailures: GET /admin/api/v1/devices/{id}/failures (a TV or a browser).
func (a *API) listFailures(w http.ResponseWriter, r *http.Request) {
	id, ok := a.failureDeviceExists(w, r)
	if !ok {
		return
	}
	cutoff := a.failureCutoff()
	rows, err := a.rd.QueryContext(r.Context(), `SELECT signature, count, last_failed FROM play_failures
		WHERE device_id = ? ORDER BY signature`, id)
	if err != nil {
		a.internal(w, err)
		return
	}
	defer rows.Close()
	out := []failureJSON{}
	for rows.Next() {
		var f failureJSON
		var last int64
		if err := rows.Scan(&f.Signature, &f.Count, &last); err != nil {
			a.internal(w, err)
			return
		}
		if last > 0 {
			t := time.Unix(last, 0).UTC()
			f.LastFailedAt = &t
		}
		f.Active = f.Count >= failureThreshold && last > cutoff
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// clearFailures: DELETE /admin/api/v1/devices/{id}/failures clears all of
// a device's failures (a TV or a browser); after that playback is as light
// as possible again.
func (a *API) clearFailures(w http.ResponseWriter, r *http.Request) {
	id, ok := a.failureDeviceExists(w, r)
	if !ok {
		return
	}
	if _, err := a.db.ExecContext(r.Context(), `DELETE FROM play_failures WHERE device_id = ?`, id); err != nil {
		a.internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- status ---

// Problem codes in GET /status, in this order.
const (
	problemNoLibraries          = "no_libraries"
	problemNoTMDBKey            = "no_tmdb_key"
	problemConnectNotRegistered = "connect_not_registered"
	problemConnectServerTooOld  = "connect_server_too_old"
	problemCertificateMissing   = "certificate_missing"
	problemCertificateExpiring  = "certificate_expiring"
	problemTranscodeDirFull     = "transcode_dir_full"
)

// certificateWarnBefore: a certificate expiring within this time is a problem.
const certificateWarnBefore = 14 * 24 * time.Hour

type watchingJSON struct {
	DeviceID    int64  `json:"deviceId"`
	DeviceName  string `json:"deviceName"`
	ProfileName string `json:"profileName"`
	ItemID      int64  `json:"itemId"`
	Title       string `json:"title"`
	Method      string `json:"method"`
	// Remote: a viewer outside the home; Quality its step when the stream
	// is limited, else null.
	Remote  bool         `json:"remote"`
	Quality *qualityJSON `json:"quality"`
}

type statusHardwareJSON struct {
	Kind    string  `json:"kind"`
	H264    bool    `json:"h264"`
	HEVC    bool    `json:"hevc"`
	Speed4K float64 `json:"speed4K"`
	Mode    string  `json:"mode"` // "auto" or "cpu", as in the settings
}

// Connect states in GET /status.
const (
	connectNotSetUp    = "not_set_up" // address mode unset (or custom without a usable URL)
	connectStarting    = "starting"   // registering with Yomi Connect
	connectRegistered  = "registered"
	connectStateFailed = "error" // the last call to Yomi Connect failed (lastError)
)

type statusConnectJSON struct {
	State                string     `json:"state"` // connectNotSetUp, connectStarting, ...
	Registered           bool       `json:"registered"`
	Address              string     `json:"address"`
	Hostname             string     `json:"hostname"`
	CertificateExpiresAt *time.Time `json:"certificateExpiresAt"`
	LastError            string     `json:"lastError"`       // connect.ErrCode*, "" when none
	LastErrorDetail      *string    `json:"lastErrorDetail"` // Yomi Connect's machine code, or null
	// ClockOffsetSeconds: with lastError "clock_wrong", how many seconds this
	// server's clock is ahead of Yomi Connect's (negative: behind); else null.
	ClockOffsetSeconds *int64 `json:"clockOffsetSeconds"`
}

// statusScanJSON is a started scan: phase "queued", "walking" (done:
// video files found so far, total null), "probing" (done of total files)
// or "matching" (TMDB enrichment: done of total, total null while unknown).
type statusScanJSON struct {
	LibraryID int64  `json:"libraryId"`
	Phase     string `json:"phase"`
	Done      int    `json:"done"`
	Total     *int   `json:"total"`
}

type statusEnrichmentJSON struct {
	Running bool `json:"running"`
	Done    int  `json:"done"`
	Total   int  `json:"total"`
}

type compatNoticeJSON struct {
	Component string `json:"component"` // "tv" or "connect"
	Date      string `json:"date"`
}

type statusJSON struct {
	OK         bool                 `json:"ok"`
	Problems   []string             `json:"problems"`
	Version    string               `json:"version"`
	Counts     catalog.Counts       `json:"counts"`
	Watching   []watchingJSON       `json:"watching"`
	Hardware   *statusHardwareJSON  `json:"hardware"` // null while the first hardware test runs
	Connect    *statusConnectJSON   `json:"connect"`
	Scans      []statusScanJSON     `json:"scans"`
	Enrichment statusEnrichmentJSON `json:"enrichment"`
	// RatingRefetch: looking up the ratings again after the rating
	// country changed (or after the upgrade to version 7).
	RatingRefetch statusEnrichmentJSON `json:"ratingRefetch"`
	// MetadataRefetch: fetching titles, overviews and logos again after
	// the metadata language changed.
	MetadataRefetch statusEnrichmentJSON `json:"metadataRefetch"`

	// Install is the install kind: unraid, docker, synology or linux.
	Install string `json:"install"`
	// Update is the newer release for this server, null when none.
	Update *updates.Release `json:"update"`
	// CompatNotice: a planned minimum API level above this server's, null
	// when none.
	CompatNotice *compatNoticeJSON `json:"compatNotice"`
	// DeprecatedEnv: environment variables in use under their old names.
	DeprecatedEnv []DeprecatedEnv `json:"deprecatedEnv"`

	Now             time.Time `json:"now"` // server time, so the UI can show relative times
	HardwareTesting bool      `json:"hardwareTesting"`
}

// countsTTL is how long GET /status reuses the title counts.
const countsTTL = 5 * time.Second

// cachedCounts returns the catalog counts, refreshed in the background
// once they are countsTTL old.
func (a *API) cachedCounts(ctx context.Context) (catalog.Counts, error) {
	c, _, err := get(a, &a.counts, ctx, countsTTL, true, a.catalog.Counts)
	return c, err
}

// transcodeDirFull reports whether the last free-space check of the
// transcode folder found too little space (false until the first check,
// which runs in the background, is done).
func (a *API) transcodeDirFull() bool {
	fs, ok := a.cfg.Player.(freeSpaceChecker)
	if !ok {
		return false
	}
	free, known, _ := get(a, &a.freeSpace, context.Background(), freeSpaceTTL, false,
		func(context.Context) (bool, error) { return fs.FreeSpaceOK(), nil })
	return known && !free
}

// watching lists the playback sessions that are still alive, oldest first.
// Records whose session the player has already stopped (reaped after the
// TV went silent) or would stop at its next reap (idle beyond its timeout)
// are dropped and forgotten, and such a session is stopped. Alive does not
// mark sessions as used, so polling the status keeps nothing alive.
func (a *API) watching(ctx context.Context) ([]watchingJSON, error) {
	a.mu.Lock()
	recs := make([]*playRecord, 0, len(a.plays))
	for _, rec := range a.plays {
		recs = append(recs, rec)
	}
	a.mu.Unlock()

	alive := recs[:0:0]
	var dead []*playRecord
	for _, rec := range recs {
		if a.cfg.Player.Alive(rec.sessionID) {
			alive = append(alive, rec)
		} else {
			dead = append(dead, rec)
		}
	}
	if len(dead) > 0 {
		var forgotten []string
		a.mu.Lock()
		for _, rec := range dead {
			if a.plays[rec.sessionID] == rec { // not replaced in the meantime
				delete(a.plays, rec.sessionID)
				forgotten = append(forgotten, rec.sessionID)
			}
		}
		a.mu.Unlock()
		// An idle session the player has not reaped yet is stopped now:
		// without its record the TV could not fetch from it anyway. In the
		// background: stopping waits for ffmpeg and removes its folder.
		for _, sid := range forgotten {
			a.background(func(context.Context) { a.cfg.Player.Stop(sid) })
		}
	}

	slices.SortFunc(alive, func(x, y *playRecord) int {
		return cmp.Or(x.started.Compare(y.started), strings.Compare(x.sessionID, y.sessionID))
	})
	out := []watchingJSON{}
	for _, rec := range alive {
		wj := watchingJSON{DeviceID: rec.deviceID, ItemID: rec.itemID, Method: rec.decision.Method,
			Remote: rec.remote, Quality: qualityOf(rec.decision)}
		err := a.rd.QueryRowContext(ctx, `SELECT COALESCE((SELECT name FROM devices WHERE id = ?), ''),
			COALESCE((SELECT name FROM profiles WHERE id = ?), ''), COALESCE((SELECT title FROM items WHERE id = ?), '')`,
			rec.deviceID, rec.profileID, rec.itemID).Scan(&wj.DeviceName, &wj.ProfileName, &wj.Title)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		out = append(out, wj)
	}
	return out, nil
}

// status: GET /status is everything the admin overview shows in one call.
func (a *API) status(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	out := statusJSON{Problems: []string{}, Version: a.cfg.Version, Now: a.now().UTC(), Watching: []watchingJSON{}, Scans: []statusScanJSON{},
		Install: a.cfg.Install, DeprecatedEnv: append([]DeprecatedEnv{}, a.cfg.Deprecated...)}
	if a.cfg.Updates != nil {
		if v, ok := a.cfg.Updates.Latest(); ok {
			out.Update = v.Newer(a.cfg.Version)
			out.CompatNotice = compatNotice(v)
		}
	}

	var libraries int
	if err := a.rd.QueryRowContext(ctx, `SELECT COUNT(*) FROM libraries`).Scan(&libraries); err != nil {
		a.internal(w, err)
		return
	}
	counts, err := a.cachedCounts(ctx)
	if err != nil {
		a.internal(w, err)
		return
	}
	out.Counts = counts

	out.Watching, err = a.watching(ctx)
	if err != nil {
		a.internal(w, err)
		return
	}

	a.mu.Lock()
	h, pending := a.hardware, a.hardwarePending
	a.mu.Unlock()
	out.HardwareTesting = pending
	if !pending {
		out.Hardware = &statusHardwareJSON{Kind: h.Kind, H264: h.H264, HEVC: h.HEVC, Speed4K: h.Speed4K, Mode: "auto"}
		if a.setting(ctx, settingHardwareMode) == "cpu" {
			out.Hardware.Mode = "cpu"
		}
	}

	out.Scans = a.scanStates()
	if a.cfg.Matcher != nil {
		e := &out.Enrichment
		e.Done, e.Total, e.Running = a.cfg.Matcher.Progress()
		rf := &out.RatingRefetch
		rf.Done, rf.Total, rf.Running = a.cfg.Matcher.RefetchProgress()
		mf := &out.MetadataRefetch
		mf.Done, mf.Total, mf.Running = a.cfg.Matcher.MetadataRefetchProgress()
	}

	if libraries == 0 {
		out.Problems = append(out.Problems, problemNoLibraries)
	}
	if a.TMDBKey() == "" {
		out.Problems = append(out.Problems, problemNoTMDBKey)
	}
	ad := a.address()
	if r, ok := a.cfg.Address.(interface{ Running() bool }); ok && !r.Running() {
		ad = address{mode: AddressUnset} // a failed switch left nothing running
	}
	if a.cfg.Connect != nil && !ad.active() {
		// Not set up: Yomi Connect is not used, so nothing is a problem.
		out.Connect = &statusConnectJSON{State: connectNotSetUp}
	} else if a.cfg.Connect != nil {
		st := a.cfg.Connect.Status()
		out.Connect = &statusConnectJSON{Registered: st.Registered, Address: st.Address,
			Hostname: a.cfg.Connect.Hostname(), LastError: st.LastError}
		switch {
		case st.LastError != "":
			out.Connect.State = connectStateFailed
		case st.Registered:
			out.Connect.State = connectRegistered
		default:
			out.Connect.State = connectStarting
		}
		if st.LastErrorDetail != "" {
			d := st.LastErrorDetail
			out.Connect.LastErrorDetail = &d
		}
		if st.LastError == connect.ErrCodeClock {
			sec := int64(st.ClockOffset.Round(time.Second) / time.Second)
			out.Connect.ClockOffsetSeconds = &sec
		}
		// With a custom URL in effect the TVs reach the server through the
		// user's own proxy; the UI shows Connect as "not used (own address)".
		if !st.Registered && ad.customURL == "" {
			out.Problems = append(out.Problems, problemConnectNotRegistered)
		}
		if st.LastError == connect.ErrCodeServerTooOld {
			out.Problems = append(out.Problems, problemConnectServerTooOld)
		}
		// With a custom URL the user's own proxy has the certificate; before
		// registering there can be none.
		if ad.customURL == "" && st.Registered {
			if exp := st.CertificateExpiresAt; exp != nil {
				t := exp.UTC()
				out.Connect.CertificateExpiresAt = &t
				if t.Sub(a.now()) < certificateWarnBefore {
					out.Problems = append(out.Problems, problemCertificateExpiring)
				}
			} else {
				out.Problems = append(out.Problems, problemCertificateMissing)
			}
		}
	}
	if a.transcodeDirFull() {
		out.Problems = append(out.Problems, problemTranscodeDirFull)
	}
	out.OK = len(out.Problems) == 0
	writeJSON(w, http.StatusOK, out)
}

// validServerName trims raw and checks that it has 1 to 64 characters.
func validServerName(raw string) (string, bool) {
	n := strings.TrimSpace(raw)
	return n, n != "" && utf8.RuneCountInString(n) <= maxNameRunes
}

// plannedNotice returns the planned minimum that this server's API level
// falls below, or nil.
func plannedNotice(m updates.Minimum) *updates.Planned {
	if m.Planned != nil && m.Planned.MinServerAPILevel > compat.APILevel {
		return m.Planned
	}
	return nil
}

// compatNotice is the first component (TV app, then Connect) that plans to
// drop this server's API level, or nil.
func compatNotice(v updates.Versions) *compatNoticeJSON {
	if p := plannedNotice(v.TV); p != nil {
		return &compatNoticeJSON{Component: "tv", Date: p.From}
	}
	if p := plannedNotice(v.Connect); p != nil {
		return &compatNoticeJSON{Component: "connect", Date: p.From}
	}
	return nil
}

// AnnounceOnLAN reports whether the server may announce itself on the local
// network: true unless the setting is "off".
func (a *API) AnnounceOnLAN(ctx context.Context) bool {
	return a.setting(ctx, settingAnnounceLAN) != "off"
}
