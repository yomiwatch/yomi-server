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
	// LibraryIDs: the libraries this household's TVs and profiles can see.
	LibraryIDs []int64 `json:"libraryIds"`
}

const householdSelect = `SELECT h.id, h.name,
	(SELECT COUNT(*) FROM profiles WHERE household_id = h.id),
	(SELECT COUNT(*) FROM devices WHERE household_id = h.id AND kind = 'tv')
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		if out[i].LibraryIDs, err = a.householdLibraryIDs(ctx, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (a *API) householdLibraryIDs(ctx context.Context, household int64) ([]int64, error) {
	rows, err := a.rd.QueryContext(ctx, `SELECT library_id FROM household_libraries WHERE household_id = ? ORDER BY library_id`, household)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// setHouseholdLibraries replaces the libraries of a household. An unknown
// library writes 404 library_not_found and returns false (the caller rolls
// back).
func setHouseholdLibraries(ctx context.Context, tx *sql.Tx, w http.ResponseWriter, household int64, libs []int64) (bool, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM household_libraries WHERE household_id = ?`, household); err != nil {
		return false, err
	}
	for _, l := range libs {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM libraries WHERE id = ?)`, l).Scan(&exists); err != nil {
			return false, err
		}
		if !exists {
			writeError(w, http.StatusNotFound, apierr.CodeLibraryNotFound, "library not found")
			return false, nil
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO household_libraries(household_id, library_id) VALUES(?, ?)`, household, l); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (a *API) listHouseholds(w http.ResponseWriter, r *http.Request) {
	hs, err := a.households(r.Context(), "")
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, hs)
}

// householdName decodes {name, libraryIds?}, trims it and checks 1 to 40 characters; it
// writes the error response itself.
func householdName(w http.ResponseWriter, r *http.Request) (string, *[]int64, bool) {
	var b struct {
		Name       string   `json:"name"`
		LibraryIDs *[]int64 `json:"libraryIds"`
	}
	if !decode(w, r, &b) {
		return "", nil, false
	}
	n := strings.TrimSpace(b.Name)
	if n == "" || utf8.RuneCountInString(n) > maxHouseholdNameRunes {
		writeError(w, http.StatusBadRequest, apierr.CodeInvalidHouseholdName, "household name must have 1 to 40 characters")
		return "", nil, false
	}
	return n, b.LibraryIDs, true
}

func (a *API) createHousehold(w http.ResponseWriter, r *http.Request) {
	name, libs, ok := householdName(w, r)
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
	res, err := tx.ExecContext(ctx, `INSERT INTO households(name, created_at) VALUES(?, ?)`, name, a.now().Unix())
	if err != nil {
		a.internal(w, err)
		return
	}
	id, _ := res.LastInsertId()
	if libs == nil { // like a new library: everything, unless chosen
		_, err = tx.ExecContext(ctx, `INSERT INTO household_libraries(household_id, library_id) SELECT ?, id FROM libraries`, id)
	} else {
		var done bool
		if done, err = setHouseholdLibraries(ctx, tx, w, id, *libs); err == nil && !done {
			return
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		a.internal(w, err)
		return
	}
	ids, err := a.householdLibraryIDs(ctx, id)
	if err != nil {
		a.internal(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, householdJSON{ID: id, Name: name, LibraryIDs: ids})
}

func (a *API) updateHousehold(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id")
	if !ok {
		return
	}
	name, libs, ok := householdName(w, r)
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
	res, err := tx.ExecContext(ctx, `UPDATE households SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		a.internal(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusNotFound, apierr.CodeHouseholdNotFound, "household not found")
		return
	}
	if libs != nil {
		done, err := setHouseholdLibraries(ctx, tx, w, id, *libs)
		if err != nil {
			a.internal(w, err)
			return
		}
		if !done {
			return
		}
	}
	if err := tx.Commit(); err != nil {
		a.internal(w, err)
		return
	}
	if libs != nil {
		a.stopDisallowedPlays(ctx) // titles of a removed library
	}
	hs, err := a.households(r.Context(), "WHERE h.id = ?", id)
	if err != nil || len(hs) != 1 {
		a.internal(w, errors.Join(err, errors.New("household vanished")))
		return
	}
	writeJSON(w, http.StatusOK, hs[0])
}

// deleteHousehold removes a household without profiles and TVs; its users
// and their browser devices go with it. Unused pairing codes for it are
// dropped (no TV may join a removed household); used ones forget it. A
// household with the last server administrators is kept (409 last_admin).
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
	var exists, others, members, admins, adminsElsewhere int
	err = tx.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM households WHERE id = ?),
		(SELECT COUNT(*) FROM households WHERE id != ?),
		(SELECT COUNT(*) FROM profiles WHERE household_id = ?) + (SELECT COUNT(*) FROM devices WHERE household_id = ? AND kind = 'tv'),
		(SELECT COUNT(*) FROM users WHERE is_admin = 1 AND household_id = ?),
		(SELECT COUNT(*) FROM users WHERE is_admin = 1 AND household_id != ?)`,
		id, id, id, id, id, id).Scan(&exists, &others, &members, &admins, &adminsElsewhere)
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
	case admins > 0 && adminsElsewhere == 0:
		// Its users go with it: the server would have no administrator.
		writeError(w, http.StatusConflict, apierr.CodeLastAdmin, "the household has the last server administrator")
		return
	}
	for _, q := range []string{
		// Browsers go with the household (and its users); TVs keep it.
		`DELETE FROM devices WHERE household_id = ? AND kind = 'browser'`,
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
	a.stopDisallowedPlays(ctx) // of the removed browsers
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

// stopDisallowedPlays stops playback sessions whose device is gone (a
// browser device of a user whose access ended) or whose device and
// profile are no longer in the same household (after moving a device or a
// profile),
// and sessions whose title the profile no longer may see (after changing an
// age limit, a rating or the household's libraries). Moved tokens already stopped working;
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
				a.log.Warn("checking playback access failed", "err", err)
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
