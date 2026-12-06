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

	"github.com/yomiwatch/yomi-server/internal/subs"
)

// record is a new row of the subtitles table, written by Yomi.
type record struct {
	fileID     int64
	kind       string // download | corrected
	path       string
	language   string
	originID   int64 // corrected: the sidecar it replaces
	osFileID   int64 // download: the OpenSubtitles file id
	status     string
	correction string
	score      *float64
	checked    int64
}

// subtitleDir is Yomi's folder for the subtitles of one file.
func (w *Worker) subtitleDir(fileID int64) string {
	return filepath.Join(w.cfg.ConfigDir, "subtitles", strconv.FormatInt(fileID, 10))
}

func nullInt(v int64) any {
	if v == 0 {
		return nil
	}
	return v
}

func (w *Worker) insert(ctx context.Context, r record) (int64, error) {
	res, err := w.db.ExecContext(ctx, `INSERT INTO subtitles(file_id, kind, path, language, forced, written_by_yomi,
		origin_id, opensubtitles_file_id, status, correction, score, checked_mtime, created_at)
		VALUES(?, ?, ?, ?, 0, 1, ?, ?, ?, ?, ?, ?, ?)`,
		r.fileID, r.kind, r.path, r.language, nullInt(r.originID), nullInt(r.osFileID), r.status, r.correction,
		r.score, r.checked, w.now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// pathOwner is the row that has path, if any.
func (w *Worker) pathOwner(ctx context.Context, path string) (subs.Subtitle, bool, error) {
	var s subs.Subtitle
	var byYomi int
	err := w.db.QueryRowContext(ctx, `SELECT id, file_id, kind, written_by_yomi FROM subtitles WHERE path = ?`, path).
		Scan(&s.ID, &s.FileID, &s.Kind, &byYomi)
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	s.Path, s.WrittenByYomi = path, byYomi != 0
	return s, err == nil, err
}

// deleteOwn deletes a row and, when Yomi wrote it, its file. A foreign
// file is never touched.
func (w *Worker) deleteOwn(ctx context.Context, s subs.Subtitle) error {
	if _, err := w.db.ExecContext(ctx, `DELETE FROM subtitles WHERE id = ?`, s.ID); err != nil {
		return err
	}
	if s.WrittenByYomi {
		if err := os.Remove(s.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			w.log.Warn("removing a subtitle file failed", "path", s.Path, "err", err)
		}
	}
	return nil
}

// deleteCopies deletes the corrected copies of a sidecar.
func (w *Worker) deleteCopies(ctx context.Context, originID int64) error {
	rows, err := w.db.QueryContext(ctx, `SELECT id, path, written_by_yomi FROM subtitles WHERE origin_id = ? AND kind = 'corrected'`, originID)
	if err != nil {
		return err
	}
	var list []subs.Subtitle
	for rows.Next() {
		var s subs.Subtitle
		var by int
		if err := rows.Scan(&s.ID, &s.Path, &by); err != nil {
			rows.Close()
			return err
		}
		s.WrittenByYomi = by != 0
		list = append(list, s)
	}
	rows.Close()
	for _, s := range list {
		if err := w.deleteOwn(ctx, s); err != nil {
			return err
		}
	}
	return nil
}

// writeOwn writes data to path in Yomi's own folder (temporary file and
// rename: a reader never sees half a file).
func writeOwn(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*.srt")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after rename
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// writeNew creates path and writes data; it fails when path exists, so a
// file Yomi did not write is never replaced.
func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path) // ours: created above
	}
	return err
}

// storeOwn records r at r.path (which must be in Yomi's folder) and writes
// data there, replacing an earlier file of Yomi's at that path.
func (w *Worker) storeOwn(ctx context.Context, r record, data []byte) (int64, error) {
	if old, ok, err := w.pathOwner(ctx, r.path); err != nil {
		return 0, err
	} else if ok {
		if !old.WrittenByYomi {
			return 0, fmt.Errorf("%s belongs to another subtitle", r.path)
		}
		if _, err := w.db.ExecContext(ctx, `DELETE FROM subtitles WHERE id = ?`, old.ID); err != nil {
			return 0, err
		}
	}
	id, err := w.insert(ctx, r)
	if err != nil {
		return 0, err
	}
	if err := writeOwn(r.path, data); err != nil {
		w.db.ExecContext(ctx, `DELETE FROM subtitles WHERE id = ?`, id)
		return 0, err
	}
	return id, nil
}

// storeDownload stores a downloaded subtitle: next to the video as
// Name.<lang>.srt when that name is free (or Yomi's own) and the folder is
// writable, else in Yomi's folder. The row is written before the file, so
// the scanner never mistakes the file for a sidecar.
func (w *Worker) storeDownload(ctx context.Context, t target, r record, data []byte) (int64, error) {
	video := t.file.Path
	stem := strings.TrimSuffix(filepath.Base(video), filepath.Ext(video))
	next := filepath.Join(filepath.Dir(video), stem+"."+r.language+".srt")
	r.fileID = t.file.ID
	if id, ok := w.tryNextToVideo(ctx, next, r, data); ok {
		return id, nil
	}
	r.path = filepath.Join(w.subtitleDir(t.file.ID), r.language+".srt")
	return w.storeOwn(ctx, r, data)
}

func (w *Worker) tryNextToVideo(ctx context.Context, path string, r record, data []byte) (int64, bool) {
	old, ok, err := w.pathOwner(ctx, path)
	if err != nil {
		return 0, false
	}
	if ok {
		// Yomi's own file of this video may be replaced; anything else
		// (a sidecar, another video's file) is left alone.
		if !old.WrittenByYomi || old.FileID != r.fileID {
			return 0, false
		}
		if err := w.deleteOwn(ctx, old); err != nil {
			return 0, false
		}
	}
	r.path = path
	id, err := w.insert(ctx, r)
	if err != nil {
		return 0, false
	}
	if err := writeNew(path, data); err != nil {
		// Exists (a file the scanner has not seen yet), read-only, ...
		w.db.ExecContext(ctx, `DELETE FROM subtitles WHERE id = ?`, id)
		return 0, false
	}
	return id, true
}

// sweepOrphans removes the files Yomi wrote whose record is gone (the
// subtitle_orphans trigger lists them, also when the media file's record
// was deleted). A path that has a record again (Yomi replaced its own
// file, or the scanner found it) is left alone.
func (w *Worker) sweepOrphans(ctx context.Context) error {
	rows, err := w.db.QueryContext(ctx, `SELECT o.path, EXISTS (SELECT 1 FROM subtitles s WHERE s.path = o.path) FROM subtitle_orphans o`)
	if err != nil {
		return err
	}
	type orphan struct {
		path string
		used bool
	}
	var list []orphan
	for rows.Next() {
		var o orphan
		if err := rows.Scan(&o.path, &o.used); err != nil {
			rows.Close()
			return err
		}
		list = append(list, o)
	}
	rows.Close()
	for _, o := range list {
		if !o.used {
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

// cleanup removes what Yomi wrote for subtitles that are gone: corrected
// copies whose original was deleted, and the folders of deleted files.
func (w *Worker) cleanup(ctx context.Context) error {
	rows, err := w.db.QueryContext(ctx, `SELECT id, path, written_by_yomi FROM subtitles WHERE kind = 'corrected' AND origin_id IS NULL`)
	if err != nil {
		return err
	}
	var orphans []subs.Subtitle
	for rows.Next() {
		var s subs.Subtitle
		var by int
		if err := rows.Scan(&s.ID, &s.Path, &by); err != nil {
			rows.Close()
			return err
		}
		s.WrittenByYomi = by != 0
		orphans = append(orphans, s)
	}
	rows.Close()
	for _, s := range orphans {
		if err := w.deleteOwn(ctx, s); err != nil {
			return err
		}
	}
	if err := w.sweepOrphans(ctx); err != nil {
		return err
	}
	root := filepath.Join(w.cfg.ConfigDir, "subtitles")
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
