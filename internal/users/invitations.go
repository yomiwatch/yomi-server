package users

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/accounts"
)

// NewInvitation describes an invitation to create. HouseholdID 0 means a
// new household called NewHouseholdName with LibraryIDs (then ProfileID
// must be 0); for an existing household LibraryIDs is ignored.
type NewInvitation struct {
	Label                         string
	HouseholdID                   int64
	NewHouseholdName              string
	LibraryIDs                    []int64
	ProfileID                     int64
	CanManage                     bool
	CreatedByAdmin, CreatedByUser int64
}

// Invitation is a stored invitation (never its token).
type Invitation struct {
	ID               int64
	Label            string
	HouseholdID      int64 // 0 = a new household is created on acceptance
	NewHouseholdName string
	LibraryIDs       []int64
	ProfileID        int64
	CanManage        bool
	CreatedAt        time.Time
	ExpiresAt        time.Time
}

const invitationColumns = `id, label, household_id, new_household_name, profile_id, can_manage, created_at, expires_at`

// openSQL matches invitations that can still be accepted; the parameter
// is now.Unix().
const openSQL = `used_at IS NULL AND revoked_at IS NULL AND expires_at > ?`

type rowQuerier interface {
	queryer
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func scanInvitation(row scanner) (Invitation, error) {
	var inv Invitation
	var hh, profile sql.NullInt64
	var created, expires int64
	if err := row.Scan(&inv.ID, &inv.Label, &hh, &inv.NewHouseholdName, &profile, &inv.CanManage, &created, &expires); err != nil {
		return Invitation{}, err
	}
	inv.HouseholdID, inv.ProfileID = hh.Int64, profile.Int64
	inv.CreatedAt, inv.ExpiresAt = time.Unix(created, 0), time.Unix(expires, 0)
	return inv, nil
}

// loadLibraries fills inv.LibraryIDs (ascending).
func loadLibraries(ctx context.Context, q rowQuerier, inv *Invitation) error {
	rows, err := q.QueryContext(ctx, `SELECT library_id FROM invitation_libraries WHERE invitation_id = ? ORDER BY library_id`, inv.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	inv.LibraryIDs = []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		inv.LibraryIDs = append(inv.LibraryIDs, id)
	}
	return rows.Err()
}

// CreateInvitation stores an invitation and returns it with its token (the
// token is only stored as its sha256).
func (s *Store) CreateInvitation(ctx context.Context, n NewInvitation) (Invitation, string, error) {
	newName := strings.TrimSpace(n.NewHouseholdName)
	if n.HouseholdID == 0 {
		if newName == "" || n.ProfileID != 0 {
			return Invitation{}, "", ErrInvalidBinding
		}
	} else {
		newName = ""
	}
	tok, err := accounts.NewToken()
	if err != nil {
		return Invitation{}, "", err
	}
	now := s.now()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Invitation{}, "", err
	}
	defer tx.Rollback()
	if n.HouseholdID != 0 {
		if err := checkBinding(ctx, tx, Binding{HouseholdID: n.HouseholdID, ProfileID: n.ProfileID, CanManage: n.CanManage}); err != nil {
			return Invitation{}, "", err
		}
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO invitations(token_hash, label, household_id, new_household_name, profile_id, can_manage,
		                         created_by_admin, created_by_user, created_at, expires_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		accounts.HashSecret(tok), n.Label, nullID(n.HouseholdID), newName, nullID(n.ProfileID), n.CanManage,
		nullID(n.CreatedByAdmin), nullID(n.CreatedByUser), now.Unix(), now.Add(InviteTTL).Unix())
	if err != nil {
		return Invitation{}, "", err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Invitation{}, "", err
	}
	if n.HouseholdID == 0 {
		for _, lib := range n.LibraryIDs {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO invitation_libraries(invitation_id, library_id) VALUES(?, ?)`, id, lib); err != nil {
				return Invitation{}, "", err
			}
		}
	}
	inv, err := scanInvitation(tx.QueryRowContext(ctx, `SELECT `+invitationColumns+` FROM invitations WHERE id = ?`, id))
	if err != nil {
		return Invitation{}, "", err
	}
	if err := loadLibraries(ctx, tx, &inv); err != nil {
		return Invitation{}, "", err
	}
	if err := tx.Commit(); err != nil {
		return Invitation{}, "", err
	}
	return inv, tok, nil
}

// InvitationByToken returns the invitation of token;
// ErrInvitationInvalid when it is unknown, expired, used or revoked.
func (s *Store) InvitationByToken(ctx context.Context, token string) (Invitation, error) {
	inv, err := scanInvitation(s.rd.QueryRowContext(ctx,
		`SELECT `+invitationColumns+` FROM invitations WHERE token_hash = ? AND `+openSQL,
		accounts.HashSecret(token), s.now().Unix()))
	if errors.Is(err, sql.ErrNoRows) {
		return Invitation{}, ErrInvitationInvalid
	}
	if err != nil {
		return Invitation{}, err
	}
	return inv, loadLibraries(ctx, s.rd, &inv)
}

// OpenInvitations lists the invitations of householdID (0: all, including
// those for new households) that can still be accepted, newest first.
func (s *Store) OpenInvitations(ctx context.Context, householdID int64) ([]Invitation, error) {
	rows, err := s.rd.QueryContext(ctx,
		`SELECT `+invitationColumns+` FROM invitations WHERE `+openSQL+` AND (? = 0 OR household_id = ?)
		 ORDER BY created_at DESC, id DESC`, s.now().Unix(), householdID, householdID)
	if err != nil {
		return nil, err
	}
	list := []Invitation{}
	for rows.Next() {
		inv, err := scanInvitation(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, inv)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close() // before the next queries: a single connection cannot run both
	for i := range list {
		if err := loadLibraries(ctx, s.rd, &list[i]); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// OpenLinks counts the invitations and the password links that can still
// be used: the links people have been given but not used yet.
func (s *Store) OpenLinks(ctx context.Context) (invitations, passwordLinks int, err error) {
	now := s.now().Unix()
	err = s.rd.QueryRowContext(ctx,
		`SELECT (SELECT COUNT(*) FROM invitations WHERE `+openSQL+`),
		        (SELECT COUNT(*) FROM password_links WHERE used_at IS NULL AND expires_at > ?)`,
		now, now).Scan(&invitations, &passwordLinks)
	return invitations, passwordLinks, err
}

// RevokeInvitation withdraws an unused invitation; ErrNotFound if there is
// no such open invitation.
func (s *Store) RevokeInvitation(ctx context.Context, id int64) error {
	now := s.now().Unix()
	res, err := s.db.ExecContext(ctx, `UPDATE invitations SET revoked_at = ? WHERE id = ? AND `+openSQL, now, id, now)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrNotFound
	}
	return nil
}

// ReissueInvitation replaces the token of an open invitation (for when
// the link got lost) and returns the new one; the old token stops working
// and the expiry stays. ErrNotFound if there is no such open invitation.
func (s *Store) ReissueInvitation(ctx context.Context, id int64) (string, error) {
	tok, err := accounts.NewToken()
	if err != nil {
		return "", err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE invitations SET token_hash = ? WHERE id = ? AND `+openSQL,
		accounts.HashSecret(tok), id, s.now().Unix())
	if err != nil {
		return "", err
	}
	if n, err := res.RowsAffected(); err != nil {
		return "", err
	} else if n != 1 {
		return "", ErrNotFound
	}
	return tok, nil
}

// AcceptInvitation turns an invitation into a user, in one transaction:
// the invitation is claimed first (so of concurrent accepts exactly one
// wins), then the household (when new) and the user are created. A bad
// username or password, or a taken name, leaves the invitation usable.
func (s *Store) AcceptInvitation(ctx context.Context, token, username, password string) (User, error) {
	uname, err := accounts.NormalizeUsername(username)
	if err != nil {
		return User{}, err
	}
	if err := accounts.CheckLen(password, MinPasswordLen); err != nil {
		return User{}, err
	}
	hash, err := accounts.HashPassword(password)
	if err != nil {
		return User{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	now := s.now().Unix()
	var invID int64
	var hh, profile, byAdmin, byUser sql.NullInt64
	var newName string
	var manage bool
	err = tx.QueryRowContext(ctx,
		`UPDATE invitations SET used_at = ?
		 WHERE token_hash = ? AND used_at IS NULL AND revoked_at IS NULL AND expires_at > ?
		 RETURNING id, household_id, new_household_name, profile_id, can_manage, created_by_admin, created_by_user`,
		now, accounts.HashSecret(token), now).Scan(&invID, &hh, &newName, &profile, &manage, &byAdmin, &byUser)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrInvitationInvalid
	}
	if err != nil {
		return User{}, err
	}
	household := hh.Int64
	if hh.Valid && profile.Valid {
		// The profile may have moved since the invitation was created.
		var ok bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM profiles WHERE id = ? AND household_id = ?)`,
			profile.Int64, household).Scan(&ok); err != nil {
			return User{}, err
		}
		if !ok {
			return User{}, ErrInvitationInvalid // rolled back: the invitation stays open
		}
	}
	if !hh.Valid {
		res, err := tx.ExecContext(ctx, `INSERT INTO households(name, created_at) VALUES(?, ?)`, newName, now)
		if err != nil {
			return User{}, err
		}
		if household, err = res.LastInsertId(); err != nil {
			return User{}, err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO household_libraries(household_id, library_id)
			 SELECT ?, library_id FROM invitation_libraries WHERE invitation_id = ?`, household, invID); err != nil {
			return User{}, err
		}
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO users(username, password_hash, household_id, profile_id, can_manage, created_at, created_by_admin, created_by_user)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?)`,
		uname, hash, household, profile, manage, now, byAdmin, byUser)
	if isUniqueViolation(err) {
		return User{}, ErrUsernameTaken
	}
	if err != nil {
		return User{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return User{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE invitations SET user_id = ? WHERE id = ?`, id, invID); err != nil {
		return User{}, err
	}
	u, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id))
	if err != nil {
		return User{}, err
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	return u, nil
}
