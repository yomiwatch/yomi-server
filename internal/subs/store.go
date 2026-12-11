package subs

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strings"
	"time"
)

// Subtitle is a row of the subtitles table.
type Subtitle struct {
	ID            int64
	FileID        int64
	Kind          string // sidecar | download | corrected
	Path          string
	Language      string // ISO 639-1; "" when unknown
	Forced        bool
	WrittenByYomi bool
	OriginID      *int64
	Provider      string // provider id of a download ("" otherwise)
	ProviderRef   string // the subtitle id at that provider
	Status        string // unchecked | in_sync | corrected | rejected | out_of_sync
	Correction    string // JSON: ratio, offsets, segments
	Score         *float64
	CheckedMtime  int64 // mtime of the file when it was checked; 0 = never
	// CheckNote: why a check left it unchecked (no_reference, no_speech,
	// …); "" when not checked yet or decided.
	CheckNote string
	CreatedAt int64
}

// Store reads and writes subtitle records.
type Store struct{ db *sql.DB }

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

const cols = `id, file_id, kind, path, language, forced, written_by_yomi, origin_id, provider, provider_ref, status, correction, score, checked_mtime, created_at, check_note`

// SyncSidecars makes the sidecar rows of a file match found: new ones are
// inserted, rows of sidecars that are gone are deleted, and a sidecar whose
// file changed since it was checked goes back to 'unchecked'. Nothing is
// written when nothing differs. Rows of other kinds are never touched, and a
// path that belongs to such a row is not added as a sidecar.
//
// A sidecar row of another file moves to this one when that file's video no
// longer exists (A.mkv replaced by A.mp4). When both videos exist (same name,
// different extension) the first file that claimed the sidecar keeps it.
// Entries that cannot be stat'ed are skipped.
func (s *Store) SyncSidecars(ctx context.Context, fileID int64, found []Sidecar) error {
	// Stat outside any transaction.
	cur := make([]Sidecar, 0, len(found))
	for _, sc := range found {
		if sc.Mtime == 0 {
			fi, err := os.Stat(sc.Path)
			if err != nil {
				continue
			}
			sc.Mtime = fi.ModTime().Unix()
		}
		cur = append(cur, sc)
	}
	type row struct {
		id, checked int64
		lang        string
		forced      bool
		kind        string
	}
	own := map[string]row{}
	rows, err := s.db.QueryContext(ctx, `SELECT id, path, kind, language, forced, checked_mtime FROM subtitles WHERE file_id = ?`, fileID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var r row
		var p string
		var f int
		if err := rows.Scan(&r.id, &p, &r.kind, &r.lang, &f, &r.checked); err != nil {
			rows.Close()
			return err
		}
		r.forced = f != 0
		own[p] = r
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}

	type op struct {
		q    string
		args []any
	}
	var ops []op
	keep := map[string]bool{}
	for _, sc := range cur {
		keep[sc.Path] = true
		r, ok := own[sc.Path]
		if ok {
			if r.kind != "sidecar" {
				continue
			}
			changed := r.checked != 0 && r.checked != sc.Mtime
			if r.lang == sc.Language && r.forced == sc.Forced && !changed {
				continue
			}
			ops = append(ops, op{`UPDATE subtitles SET language = ?, forced = ?,
				status = CASE WHEN ?3 THEN 'unchecked' ELSE status END,
				score = CASE WHEN ?3 THEN NULL ELSE score END,
				correction = CASE WHEN ?3 THEN '' ELSE correction END,
				checked_mtime = CASE WHEN ?3 THEN 0 ELSE checked_mtime END WHERE id = ?4`,
				[]any{sc.Language, boolInt(sc.Forced), changed, r.id}})
			continue
		}
		var id, owner int64
		var kind, ownerPath string
		err := s.db.QueryRowContext(ctx, `SELECT s.id, s.kind, s.file_id, f.path FROM subtitles s JOIN files f ON f.id = s.file_id WHERE s.path = ?`, sc.Path).Scan(&id, &kind, &owner, &ownerPath)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			ops = append(ops, op{`INSERT INTO subtitles(file_id, kind, path, language, forced, created_at) VALUES(?, 'sidecar', ?, ?, ?, ?)`,
				[]any{fileID, sc.Path, sc.Language, boolInt(sc.Forced), time.Now().Unix()}})
		case err != nil:
			return err
		case kind == "sidecar":
			if _, statErr := os.Stat(ownerPath); statErr == nil {
				continue // the other video still exists: it keeps its sidecar
			}
			ops = append(ops, op{`UPDATE subtitles SET file_id = ?, language = ?, forced = ? WHERE id = ?`,
				[]any{fileID, sc.Language, boolInt(sc.Forced), id}})
		}
	}
	for p, r := range own {
		if r.kind == "sidecar" && !keep[p] {
			ops = append(ops, op{`DELETE FROM subtitles WHERE id = ?`, []any{r.id}})
		}
	}
	if len(ops) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, o := range ops {
		if _, err := tx.ExecContext(ctx, o.q, o.args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ForFile returns the subtitles of one file, in creation order.
func (s *Store) ForFile(ctx context.Context, fileID int64) ([]Subtitle, error) {
	m, err := s.ForFiles(ctx, []int64{fileID})
	return m[fileID], err
}

// ForFiles returns the subtitles of the given files in creation order,
// keyed by file id (files without subtitles have no entry).
func (s *Store) ForFiles(ctx context.Context, ids []int64) (map[int64][]Subtitle, error) {
	out := map[int64][]Subtitle{}
	const batch = 500
	for i := 0; i < len(ids); i += batch {
		chunk := ids[i:min(i+batch, len(ids))]
		args := make([]any, len(chunk))
		for j, id := range chunk {
			args[j] = id
		}
		rows, err := s.db.QueryContext(ctx, `SELECT `+cols+` FROM subtitles WHERE file_id IN (?`+strings.Repeat(",?", len(chunk)-1)+`) ORDER BY id`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var x Subtitle
			var forced, byYomi int
			var origin sql.NullInt64
			var score sql.NullFloat64
			if err := rows.Scan(&x.ID, &x.FileID, &x.Kind, &x.Path, &x.Language, &forced, &byYomi, &origin, &x.Provider, &x.ProviderRef, &x.Status, &x.Correction, &score, &x.CheckedMtime, &x.CreatedAt, &x.CheckNote); err != nil {
				rows.Close()
				return nil, err
			}
			x.Forced, x.WrittenByYomi = forced != 0, byYomi != 0
			if origin.Valid {
				x.OriginID = &origin.Int64
			}
			if score.Valid {
				x.Score = &score.Float64
			}
			out[x.FileID] = append(out[x.FileID], x)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// RecheckOutOfSync sets the sidecars marked out of sync back to unchecked,
// so the next subtitle run checks them again (upgrade task
// "subsync_staircase": the sync now corrects more of them).
func RecheckOutOfSync(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `UPDATE subtitles SET status = 'unchecked', checked_mtime = 0, check_note = '',
		correction = '', score = NULL WHERE kind = 'sidecar' AND status = 'out_of_sync'`)
	return err
}

// VideoReplaced resets what was checked against the old video of a file
// whose video changed at the same path: its sidecars and downloads are
// checked again (a rejected one stays rejected), its corrected copies go
// (deleting the rows lists Yomi's files in subtitle_orphans, whose sweep
// removes a file only when it is unchanged), and its back-off ends.
func VideoReplaced(ctx context.Context, tx *sql.Tx, fileID int64) error {
	for _, q := range []string{
		`UPDATE subtitles SET status = 'unchecked', checked_mtime = 0, score = NULL, correction = ''
			WHERE file_id = ? AND kind IN ('sidecar', 'download') AND status != 'rejected'`,
		`DELETE FROM subtitles WHERE file_id = ? AND kind = 'corrected'`,
		`UPDATE subtitle_jobs SET next_try = 0 WHERE file_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, fileID); err != nil {
			return err
		}
	}
	return nil
}
