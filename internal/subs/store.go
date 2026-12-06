package subs

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"time"
)

// Subtitle is a row of the subtitles table.
type Subtitle struct {
	ID                  int64
	FileID              int64
	Kind                string // sidecar | download | corrected
	Path                string
	Language            string // ISO 639-1; "" when unknown
	Forced              bool
	WrittenByYomi       bool
	OriginID            *int64
	OpenSubtitlesFileID *int64
	Status              string // unchecked | in_sync | corrected | rejected | out_of_sync
	Correction          string // JSON: ratio, offsets, segments
	Score               *float64
	CheckedMtime        int64 // mtime of the file when it was checked; 0 = never
	CreatedAt           int64
}

// Store reads and writes subtitle records.
type Store struct{ db *sql.DB }

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

const cols = `id, file_id, kind, path, language, forced, written_by_yomi, origin_id, opensubtitles_file_id, status, correction, score, checked_mtime, created_at`

// SyncSidecars makes the sidecar rows of a file match found: new ones are
// inserted, rows of sidecars that are gone are deleted, and a sidecar whose
// file changed since it was checked goes back to 'unchecked'. Rows of other
// kinds are never touched, and a path that already belongs to such a row is
// not added as a sidecar.
func (s *Store) SyncSidecars(ctx context.Context, fileID int64, found []Sidecar) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	created := time.Now().Unix()
	keep := map[string]bool{}
	for _, sc := range found {
		keep[sc.Path] = true
		var mtime int64
		if fi, err := os.Stat(sc.Path); err == nil {
			mtime = fi.ModTime().Unix()
		}
		forced := 0
		if sc.Forced {
			forced = 1
		}
		// New row, or refresh a sidecar row: a changed file is checked again.
		if _, err := tx.ExecContext(ctx, `INSERT INTO subtitles(file_id, kind, path, language, forced, created_at)
			VALUES(?, 'sidecar', ?, ?, ?, ?)
			ON CONFLICT(path) DO UPDATE SET
				language = excluded.language, forced = excluded.forced,
				status = CASE WHEN checked_mtime != 0 AND checked_mtime != ?6 THEN 'unchecked' ELSE status END,
				score = CASE WHEN checked_mtime != 0 AND checked_mtime != ?6 THEN NULL ELSE score END,
				correction = CASE WHEN checked_mtime != 0 AND checked_mtime != ?6 THEN '' ELSE correction END,
				checked_mtime = CASE WHEN checked_mtime != 0 AND checked_mtime != ?6 THEN 0 ELSE checked_mtime END
			WHERE kind = 'sidecar' AND file_id = excluded.file_id`,
			fileID, sc.Path, sc.Language, forced, created, mtime); err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, path FROM subtitles WHERE file_id = ? AND kind = 'sidecar'`, fileID)
	if err != nil {
		return err
	}
	var gone []int64
	for rows.Next() {
		var id int64
		var p string
		if err := rows.Scan(&id, &p); err != nil {
			rows.Close()
			return err
		}
		if !keep[p] {
			gone = append(gone, id)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, id := range gone {
		if _, err := tx.ExecContext(ctx, `DELETE FROM subtitles WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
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
			var origin, osID sql.NullInt64
			var score sql.NullFloat64
			if err := rows.Scan(&x.ID, &x.FileID, &x.Kind, &x.Path, &x.Language, &forced, &byYomi, &origin, &osID, &x.Status, &x.Correction, &score, &x.CheckedMtime, &x.CreatedAt); err != nil {
				rows.Close()
				return nil, err
			}
			x.Forced, x.WrittenByYomi = forced != 0, byYomi != 0
			if origin.Valid {
				x.OriginID = &origin.Int64
			}
			if osID.Valid {
				x.OpenSubtitlesFileID = &osID.Int64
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
