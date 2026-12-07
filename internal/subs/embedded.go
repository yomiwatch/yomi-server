package subs

import (
	"context"
	"database/sql"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/play"
	"github.com/yomiwatch/yomi-server/internal/probe"
)

// EmbeddedLangs is the value of files.sub_langs: the ISO 639-1 languages of
// the embedded non-forced text subtitle tracks as ",nl,en," ("" for none),
// so SQL can ask whether a file has one with LIKE '%,nl,%'.
func EmbeddedLangs(info probe.Info) string {
	var seen []string
	for _, s := range info.Subtitles {
		l := ISO1(s.Language)
		if s.Image || s.Forced || !play.IsTextSubtitle(s.Codec) || l == "" {
			continue
		}
		dup := false
		for _, x := range seen {
			dup = dup || x == l
		}
		if !dup {
			seen = append(seen, l)
		}
	}
	if len(seen) == 0 {
		return ""
	}
	return "," + strings.Join(seen, ",") + ","
}

// ProbeColumns returns files.sub_langs and files.video_width of a stored
// ffprobe document ("" and 0 when it has none).
func ProbeColumns(probeJSON string) (subLangs string, width int) {
	if probeJSON == "" {
		return "", 0
	}
	info, err := probe.Parse([]byte(probeJSON))
	if err != nil {
		return "", 0
	}
	return EmbeddedLangs(info), info.Video.Width
}

// BackfillProbeColumns fills sub_langs and video_width of the files that
// have none yet (upgrade task "file_sub_langs"), in id order. A file the
// scanner filled in meanwhile keeps the scanner's values.
func BackfillProbeColumns(ctx context.Context, db *sql.DB) error {
	var last int64
	for {
		rows, err := db.QueryContext(ctx, `SELECT id, probe_json FROM files WHERE sub_langs IS NULL AND id > ? ORDER BY id LIMIT 500`, last)
		if err != nil {
			return err
		}
		type row struct {
			id    int64
			langs string
			w     int
		}
		var batch []row
		for rows.Next() {
			var r row
			var pj string
			if err := rows.Scan(&r.id, &pj); err != nil {
				rows.Close()
				return err
			}
			r.langs, r.w = ProbeColumns(pj)
			batch = append(batch, r)
			last = r.id
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		for _, r := range batch {
			if _, err := tx.ExecContext(ctx, `UPDATE files SET sub_langs = ?, video_width = ? WHERE id = ? AND sub_langs IS NULL`, r.langs, r.w, r.id); err != nil {
				tx.Rollback()
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
}
