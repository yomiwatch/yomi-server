package subworker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	fpcache "github.com/yomiwatch/yomi-server/internal/fingerprint"
)

// record is a new row of the subtitles table, written by Yomi.
type record struct {
	fileID      int64
	kind        string // download | corrected
	path        string
	language    string
	originID    int64  // corrected: the sidecar it replaces
	provider    string // download: the provider's id
	providerRef string // download: the provider's id of the subtitle
	status      string
	correction  string
	score       *float64
	checked     int64
	reason      string // download in the data folder: name_taken | not_writable
	note        string // unchecked: why (check_note, e.g. no_reference)
}

// SubtitleDir is Yomi's folder for the subtitles (and the speech cache) of
// one file, under the config folder.
func SubtitleDir(configDir string, fileID int64) string {
	return filepath.Join(configDir, "subtitles", strconv.FormatInt(fileID, 10))
}

// subtitleDir is SubtitleDir of this worker's config folder.
func (w *Worker) subtitleDir(fileID int64) string { return SubtitleDir(w.cfg.ConfigDir, fileID) }

func nullInt(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

// fingerprint identifies a version of a file: size and modification time.
// "" when the file cannot be read.
func fingerprint(path string) string {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	return fmt.Sprintf("%d:%d", fi.Size(), fi.ModTime().UnixNano())
}

// ours reports whether the file at path is still the one Yomi wrote (fp
// is the fingerprint recorded then; "" never matches).
func ours(path, fp string) bool { return fp != "" && fingerprint(path) == fp }

// insertTx adds the row of a file Yomi wrote; fp is its fingerprint.
func (w *Worker) insertTx(ctx context.Context, tx *sql.Tx, r record, fp string) (int64, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO subtitles(file_id, kind, path, language, forced, written_by_yomi,
		origin_id, provider, provider_ref, status, correction, score, checked_mtime, created_at, fingerprint, stored_reason, check_note)
		VALUES(?, ?, ?, ?, 0, 1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.fileID, r.kind, r.path, r.language, nullInt(r.originID), r.provider, r.providerRef, r.status, r.correction,
		r.score, r.checked, w.now().Unix(), fp, r.reason, r.note)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// forgetTx deletes a row without listing its file as an orphan: the file
// is left as it is (it is not Yomi's, or Yomi takes care of it itself).
func forgetTx(ctx context.Context, tx *sql.Tx, id int64) error {
	if _, err := tx.ExecContext(ctx, `UPDATE subtitles SET written_by_yomi = 0 WHERE id = ?`, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM subtitles WHERE id = ?`, id)
	return err
}

// inTx runs f in a transaction on the writer.
func (w *Worker) inTx(ctx context.Context, f func(tx *sql.Tx) error) error {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// owned is what deleting or replacing a row needs to know.
type owned struct {
	id, fileID int64
	path, fp   string
	byYomi     bool
	kind       string
}

func (w *Worker) ownedBy(ctx context.Context, where string, arg any) ([]owned, error) {
	rows, err := w.db.QueryContext(ctx, `SELECT id, file_id, path, fingerprint, written_by_yomi, kind FROM subtitles WHERE `+where, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []owned
	for rows.Next() {
		var o owned
		if err := rows.Scan(&o.id, &o.fileID, &o.path, &o.fp, &o.byYomi, &o.kind); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// deleteOwn deletes a row and, when Yomi wrote the file and it is unchanged
// since, the file. A file that is not (or no longer) Yomi's is never
// touched; its row is just forgotten.
func (w *Worker) deleteOwn(ctx context.Context, id int64) error {
	l, err := w.ownedBy(ctx, `id = ?`, id)
	if err != nil || len(l) == 0 {
		return err
	}
	o := l[0]
	remove := o.byYomi && ours(o.path, o.fp)
	if remove {
		if err := os.Remove(o.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err // row kept: tried again later
		}
	} else if o.byYomi {
		w.log.Info("a subtitle file Yomi wrote was changed by someone else; leaving it", "path", o.path)
	}
	return w.inTx(ctx, func(tx *sql.Tx) error { return forgetTx(ctx, tx, o.id) })
}

// deleteCopies deletes the corrected copies of a sidecar.
func (w *Worker) deleteCopies(ctx context.Context, originID int64) error {
	l, err := w.ownedBy(ctx, `kind = 'corrected' AND origin_id = ?`, originID)
	if err != nil {
		return err
	}
	for _, o := range l {
		if err := w.deleteOwn(ctx, o.id); err != nil {
			return err
		}
	}
	return nil
}

// writeTemp writes data to a temporary file in dir (a dot file: the
// scanner skips it) and returns its path.
func writeTemp(dir string, data []byte) (string, error) {
	tmp, err := os.CreateTemp(dir, ".yomi-tmp-*.srt")
	if err != nil {
		return "", err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o644)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}

// placeNew writes data to path only when path does not exist, so a file
// Yomi did not write is never replaced, and returns its fingerprint. The
// data goes to a temporary file first and is hard-linked to its name
// (nobody sees half a file); where hard links are not supported it is
// created with O_EXCL and written in place.
func placeNew(path string, data []byte) (string, error) {
	tmp, err := writeTemp(filepath.Dir(path), data)
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp)
	fp := fingerprint(tmp)
	err = os.Link(tmp, path)
	if err == nil || errors.Is(err, os.ErrExist) {
		return fp, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path) // created above: ours
		return "", err
	}
	return fingerprint(path), nil
}

// storeOwn writes data to r.path in Yomi's folder (temporary file and
// rename), replacing an earlier file of Yomi's at that path, and records
// it with its fingerprint.
func (w *Worker) storeOwn(ctx context.Context, r record, data []byte) (int64, error) {
	l, err := w.ownedBy(ctx, `path = ?`, r.path)
	if err != nil {
		return 0, err
	}
	if len(l) > 0 && !l[0].byYomi {
		return 0, fmt.Errorf("%s belongs to another subtitle", r.path)
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return 0, err
	}
	tmp, err := writeTemp(filepath.Dir(r.path), data)
	if err != nil {
		return 0, err
	}
	defer os.Remove(tmp)   // no-op after rename
	fp := fingerprint(tmp) // a rename keeps size and mtime
	if err := os.Rename(tmp, r.path); err != nil {
		return 0, err
	}
	var id int64
	err = w.inTx(ctx, func(tx *sql.Tx) error {
		if len(l) > 0 {
			if err := forgetTx(ctx, tx, l[0].id); err != nil { // its file was just replaced
				return err
			}
		}
		var err error
		id, err = w.insertTx(ctx, tx, r, fp)
		return err
	})
	if err != nil {
		os.Remove(r.path) // ours, unrecorded
		return 0, err
	}
	return id, nil
}

// storeDownload stores a downloaded subtitle: next to the video as
// Name.<lang>.srt when that name is free (or Yomi's own, unchanged) and
// the folder is writable, else in Yomi's folder.
func (w *Worker) storeDownload(ctx context.Context, t target, r record, data []byte) (int64, error) {
	video := t.file.Path
	stem := strings.TrimSuffix(filepath.Base(video), filepath.Ext(video))
	next := filepath.Join(filepath.Dir(video), stem+"."+r.language+".srt")
	r.fileID = t.file.ID
	id, ok, reason := w.tryNextToVideo(ctx, next, r, data)
	if ok {
		return id, nil
	}
	r.reason = reason
	r.path = filepath.Join(w.subtitleDir(t.file.ID), r.language+".srt")
	return w.storeOwn(ctx, r, data)
}

// tryNextToVideo writes the file first (under a temporary name, then
// linked to its name only if that is free) and records it after: no row
// ever points at a name Yomi has not written, so a crash in between
// cannot make Yomi claim someone else's file later.
// Why a download is stored in Yomi's data folder (subtitles.stored_reason).
const (
	reasonNameTaken   = "name_taken"   // a file next to the video has the name
	reasonNotWritable = "not_writable" // the media folder cannot be written
)

func (w *Worker) tryNextToVideo(ctx context.Context, path string, r record, data []byte) (int64, bool, string) {
	l, err := w.ownedBy(ctx, `path = ?`, path)
	if err != nil {
		return 0, false, reasonNotWritable
	}
	if len(l) > 0 {
		// Yomi's own unchanged file of this video may be replaced; anything
		// else (a sidecar, another video's file, a changed file) stays.
		o := l[0]
		if !o.byYomi || o.fileID != r.fileID || !ours(o.path, o.fp) {
			return 0, false, reasonNameTaken
		}
		if err := w.deleteOwn(ctx, o.id); err != nil {
			return 0, false, reasonNotWritable
		}
	}
	fp, err := placeNew(path, data)
	if errors.Is(err, os.ErrExist) {
		return 0, false, reasonNameTaken // a file the scanner has not seen yet
	}
	if err != nil {
		return 0, false, reasonNotWritable
	}
	r.path = path
	var id int64
	err = w.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = w.insertTx(ctx, tx, r, fp)
		return err
	})
	if err != nil {
		// The scanner recorded the new file as a sidecar in between: it
		// stays one (it gets checked like any sidecar).
		w.log.Info("a downloaded subtitle was taken up as a sidecar", "path", path, "err", err)
		return 0, true, ""
	}
	return id, true, ""
}

// sweepOrphans removes the files Yomi wrote whose record is gone (the
// subtitle_orphans trigger lists them with their fingerprint, also when
// the media file's record was deleted). A file that changed since Yomi
// wrote it, or whose path has a record again, is left alone.
func (w *Worker) sweepOrphans(ctx context.Context) error {
	rows, err := w.db.QueryContext(ctx, `SELECT o.path, o.fingerprint, EXISTS (SELECT 1 FROM subtitles s WHERE s.path = o.path) FROM subtitle_orphans o`)
	if err != nil {
		return err
	}
	type orphan struct {
		path, fp string
		used     bool
	}
	var list []orphan
	for rows.Next() {
		var o orphan
		if err := rows.Scan(&o.path, &o.fp, &o.used); err != nil {
			rows.Close()
			return err
		}
		list = append(list, o)
	}
	rows.Close()
	for _, o := range list {
		if !o.used && ours(o.path, o.fp) {
			if err := os.Remove(o.path); err != nil && !errors.Is(err, os.ErrNotExist) {
				w.log.Warn("removing a subtitle file failed", "path", o.path, "err", err)
				continue // tried again later
			}
		}
		if _, err := w.db.ExecContext(ctx, `DELETE FROM subtitle_orphans WHERE path = ?`, o.path); err != nil {
			return err
		}
	}
	return nil
}

// inOwnFolder reports whether path lies in Yomi's subtitle folder
// (<ConfigDir>/subtitles), where only Yomi writes.
func (w *Worker) inOwnFolder(path string) bool {
	rel, err := filepath.Rel(filepath.Join(w.cfg.ConfigDir, "subtitles"), path)
	return err == nil && rel != "." && !strings.HasPrefix(rel, "..")
}

// verifyOwn looks at every file Yomi wrote: one that someone else replaced
// is no longer Yomi's, except in Yomi's own folder, where a changed file
// only gets its fingerprint refreshed. A download becomes a sidecar that still has to be
// checked; a corrected copy is forgotten (left on disk).
func (w *Worker) verifyOwn(ctx context.Context) error {
	l, err := w.ownedBy(ctx, `written_by_yomi = ?`, 1)
	if err != nil {
		return err
	}
	for _, o := range l {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		cur := fingerprint(o.path)
		if o.fp == "" || cur == o.fp {
			continue
		}
		if cur == "" { // gone: nothing to offer
			if err := w.inTx(ctx, func(tx *sql.Tx) error { return forgetTx(ctx, tx, o.id) }); err != nil {
				return err
			}
			continue
		}
		if w.inOwnFolder(o.path) {
			// Nobody else writes there: still Yomi's (a restore, a touch).
			if _, err := w.db.ExecContext(ctx, `UPDATE subtitles SET fingerprint = ? WHERE id = ?`, cur, o.id); err != nil {
				return err
			}
			continue
		}
		w.log.Info("a subtitle file Yomi wrote was replaced by someone else; treating it as a sidecar", "path", o.path)
		if o.kind == "download" {
			_, err = w.db.ExecContext(ctx, `UPDATE subtitles SET kind = 'sidecar', written_by_yomi = 0, fingerprint = '',
				status = 'unchecked', correction = '', score = NULL, checked_mtime = 0, origin_id = NULL WHERE id = ?`, o.id)
		} else {
			err = w.inTx(ctx, func(tx *sql.Tx) error { return forgetTx(ctx, tx, o.id) })
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// cleanup removes what Yomi wrote for subtitles that are gone: corrected
// copies whose original was deleted, and the folders of deleted files.
func (w *Worker) cleanup(ctx context.Context) error {
	rows, err := w.db.QueryContext(ctx, `SELECT id, path, written_by_yomi FROM subtitles WHERE kind = 'corrected' AND origin_id IS NULL`)
	if err != nil {
		return err
	}
	var orphans []int64
	for rows.Next() {
		var id int64
		var path string
		var by int
		if err := rows.Scan(&id, &path, &by); err != nil {
			rows.Close()
			return err
		}
		orphans = append(orphans, id)
	}
	rows.Close()
	for _, id := range orphans {
		if err := w.deleteOwn(ctx, id); err != nil {
			return err
		}
	}
	if err := w.verifyOwn(ctx); err != nil {
		return err
	}
	if err := w.sweepOrphans(ctx); err != nil {
		return err
	}
	// The per-file folders of the subtitles and of the audio fingerprints.
	for _, dir := range []string{"subtitles", fpcache.DirName} {
		if err := w.removeOrphanDirs(ctx, filepath.Join(w.cfg.ConfigDir, dir)); err != nil {
			return err
		}
	}
	return nil
}

// removeOrphanDirs removes the folders <root>/<fileID> whose file row is gone.
func (w *Worker) removeOrphanDirs(ctx context.Context, root string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil // nothing written yet
	}
	for _, e := range entries {
		id, err := strconv.ParseInt(e.Name(), 10, 64)
		if err != nil || !e.IsDir() {
			continue
		}
		var one int
		err = w.db.QueryRowContext(ctx, `SELECT 1 FROM files WHERE id = ?`, id).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			os.RemoveAll(filepath.Join(root, e.Name()))
		} else if err != nil {
			return err
		}
	}
	return nil
}
