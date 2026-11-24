package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/yomiwatch/yomi-server/internal/apierr"
)

// Households group profiles and TVs: a TV only sees and can select the
// profiles of its own household. They do not depend on networks or
// addresses, so a household can later be another family elsewhere.

const maxHouseholdNameRunes = 40

type householdJSON struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	ProfileCount int    `json:"profileCount"`
	DeviceCount  int    `json:"deviceCount"`
}

const householdSelect = `SELECT h.id, h.name,
	(SELECT COUNT(*) FROM profiles WHERE household_id = h.id),
	(SELECT COUNT(*) FROM devices WHERE household_id = h.id)
	FROM households h`

func (a *API) households(ctx context.Context, where string, args ...any) ([]householdJSON, error) {
	rows, err := a.rd.QueryContext(ctx, householdSelect+" "+where+" ORDER BY h.id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []householdJSON{}
	for rows.Next() {
		var h householdJSON
		if err := rows.Scan(&h.ID, &h.Name, &h.ProfileCount, &h.DeviceCount); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (a *API) listHouseholds(w http.ResponseWriter, r *http.Request) {
	hs, err := a.households(r.Context(), "")
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, hs)
}

// householdName decodes {name}, trims it and checks 1 to 40 characters; it
// writes the error response itself.
func householdName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var b struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &b) {
		return "", false
	}
	n := strings.TrimSpace(b.Name)
	if n == "" || utf8.RuneCountInString(n) > maxHouseholdNameRunes {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidHouseholdName, "household name must have 1 to 40 characters")
		return "", false
	}
	return n, true
}

func (a *API) createHousehold(w http.ResponseWriter, r *http.Request) {
	name, ok := householdName(w, r)
	if !ok {
		return
	}
	res, err := a.db.ExecContext(r.Context(), `INSERT INTO households(name, created_at) VALUES(?, ?)`, name, a.now().Unix())
	if err != nil {
		a.internal(w, err)
		return
	}
	id, _ := res.LastInsertId()
	writeJSON(w, http.StatusCreated, householdJSON{ID: id, Name: name})
}

func (a *API) updateHousehold(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	name, ok := householdName(w, r)
	if !ok {
		return
	}
	res, err := a.db.ExecContext(r.Context(), `UPDATE households SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		a.internal(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusNotFound, apierr.CodeHouseholdNotFound, "household not found")
		return
	}
	hs, err := a.households(r.Context(), "WHERE h.id = ?", id)
	if err != nil || len(hs) != 1 {
		a.internal(w, errors.Join(err, errors.New("household vanished")))
		return
	}
	writeJSON(w, http.StatusOK, hs[0])
}

// deleteHousehold removes an empty household. Unused pairing codes for it
// are dropped (no TV may join a removed household); used ones forget it.
func (a *API) deleteHousehold(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		a.internal(w, err)
		return
	}
	defer tx.Rollback()
	var exists, others, members int
	err = tx.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM households WHERE id = ?),
		(SELECT COUNT(*) FROM households WHERE id != ?),
		(SELECT COUNT(*) FROM profiles WHERE household_id = ?) + (SELECT COUNT(*) FROM devices WHERE household_id = ?)`,
		id, id, id, id).Scan(&exists, &others, &members)
	switch {
	case err != nil:
		a.internal(w, err)
		return
	case exists == 0:
		writeError(w, http.StatusNotFound, apierr.CodeHouseholdNotFound, "household not found")
		return
	case members > 0:
		writeError(w, http.StatusConflict, apierr.CodeHouseholdNotEmpty, "the household still has profiles or devices")
		return
	case others == 0:
		writeError(w, http.StatusConflict, apierr.CodeLastHousehold, "the last household cannot be deleted")
		return
	}
	for _, q := range []string{
		`DELETE FROM pairing_codes WHERE household_id = ? AND used = 0`,
		`UPDATE pairing_codes SET household_id = NULL WHERE household_id = ?`,
		`DELETE FROM households WHERE id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			a.internal(w, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		a.internal(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// resolveHousehold returns the household to use for a claim or a new
// profile: the given id if it exists (404 otherwise); without an id the
// only household, or a 400 when there are several. It writes the error
// response itself.
func (a *API) resolveHousehold(w http.ResponseWriter, ctx context.Context, id *int64) (int64, bool) {
	if id != nil {
		return a.householdExists(w, ctx, *id)
	}
	var n, only int64
	if err := a.rd.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MIN(id), 0) FROM households`).Scan(&n, &only); err != nil {
		a.internal(w, err)
		return 0, false
	}
	if n != 1 {
		writeError(w, http.StatusBadRequest, apierr.CodeHouseholdRequired, "choose a household (householdId)")
		return 0, false
	}
	return only, true
}

// householdExists writes a 404 if household id does not exist.
func (a *API) householdExists(w http.ResponseWriter, ctx context.Context, id int64) (int64, bool) {
	var one int
	err := a.rd.QueryRowContext(ctx, `SELECT 1 FROM households WHERE id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, apierr.CodeHouseholdNotFound, "household not found")
		return 0, false
	}
	if err != nil {
		a.internal(w, err)
		return 0, false
	}
	return id, true
}

// stopDisallowedPlays stops playback sessions whose device and profile are
// no longer in the same household (after moving a device or a profile),
// and sessions whose title the profile's age limit no longer allows (after
// changing a limit or a rating). Moved tokens already stopped working;
// this ends ffmpeg right away.
func (a *API) stopDisallowedPlays(ctx context.Context) {
	a.mu.Lock()
	recs := make([]playRecord, 0, len(a.plays))
	for _, rec := range a.plays {
		recs = append(recs, *rec)
	}
	a.mu.Unlock()
	for _, rec := range recs {
		var same bool
		err := a.rd.QueryRowContext(ctx, `SELECT d.household_id = p.household_id FROM devices d, profiles p
			WHERE d.id = ? AND p.id = ?`, rec.deviceID, rec.profileID).Scan(&same)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			a.log.Warn("checking playback household failed", "err", err)
			continue
		}
		if same {
			allowed, err := a.catalog.Allowed(ctx, rec.profileID, rec.itemID)
			if err != nil {
				a.log.Warn("checking playback age limit failed", "err", err)
				continue
			}
			if allowed {
				continue
			}
		}
		a.mu.Lock()
		_, still := a.plays[rec.sessionID]
		delete(a.plays, rec.sessionID)
		a.mu.Unlock()
		if still {
			a.cfg.Player.Stop(rec.sessionID)
		}
	}
}
