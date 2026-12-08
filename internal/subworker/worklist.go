package subworker

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/play"
	"github.com/yomiwatch/yomi-server/internal/subs"
)

// target is the played file of a movie or episode with what the searches
// need.
type target struct {
	itemID     int64
	kind       string // movie | episode
	tmdbID     int64  // movie
	seriesTMDB int64  // episode: the series' TMDB id
	title      string // movie, or the series of an episode
	year       int    // of title; 0: unknown
	season     int
	episode    int
	addedAt    int64
	file       catalog.File
	subs       []subs.Subtitle
}

const idChunk = 500

// targets loads the played files of all movies and episodes (scope nil) or
// of the given ones, newest added first. Files with a problem are left out.
func (w *Worker) targets(ctx context.Context, scope []int64) ([]target, error) {
	const q = `SELECT i.id, i.kind, COALESCE(i.tmdb_id, 0), COALESCE(i.season, 0), COALESCE(i.episode, 0), i.added_at,
		COALESCE(s.tmdb_id, 0), CASE WHEN i.kind = 'episode' THEN COALESCE(s.title, '') ELSE i.title END,
		COALESCE(CASE WHEN i.kind = 'episode' THEN s.year ELSE i.year END, 0)
		FROM items i LEFT JOIN items s ON i.kind = 'episode' AND s.kind = 'series' AND (s.id = i.parent_id
			OR s.id = (SELECT z.parent_id FROM items z WHERE z.id = i.parent_id AND z.kind = 'season'))
		WHERE i.kind IN ('movie', 'episode')`
	var items []target
	scan := func(rows *sql.Rows) error {
		defer rows.Close()
		for rows.Next() {
			var t target
			if err := rows.Scan(&t.itemID, &t.kind, &t.tmdbID, &t.season, &t.episode, &t.addedAt, &t.seriesTMDB, &t.title, &t.year); err != nil {
				return err
			}
			items = append(items, t)
		}
		return rows.Err()
	}
	if scope == nil {
		rows, err := w.rd.QueryContext(ctx, q+` ORDER BY i.added_at DESC, i.id DESC`)
		if err != nil {
			return nil, err
		}
		if err := scan(rows); err != nil {
			return nil, err
		}
	} else {
		for i := 0; i < len(scope); i += idChunk {
			chunk := scope[i:min(i+idChunk, len(scope))]
			rows, err := w.rd.QueryContext(ctx, q+` AND i.id IN (?`+strings.Repeat(",?", len(chunk)-1)+`)`, anys(chunk)...)
			if err != nil {
				return nil, err
			}
			if err := scan(rows); err != nil {
				return nil, err
			}
		}
		sortTargets(items)
	}
	ids := make([]int64, len(items))
	for i, t := range items {
		ids[i] = t.itemID
	}
	files, err := w.cat.FilesOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := items[:0]
	var fileIDs []int64
	for _, t := range items {
		f, ok := catalog.PickPlayable(files[t.itemID])
		if !ok || f.Problem != "" {
			continue
		}
		t.file = f
		out = append(out, t)
		fileIDs = append(fileIDs, f.ID)
	}
	recs, err := w.store.ForFiles(ctx, fileIDs)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].subs = recs[out[i].file.ID]
	}
	return out, nil
}

// sortTargets orders newest added first (as the full query does).
func sortTargets(ts []target) {
	slices.SortFunc(ts, func(a, b target) int {
		if c := cmp.Compare(b.addedAt, a.addedAt); c != 0 {
			return c
		}
		return cmp.Compare(b.itemID, a.itemID)
	})
}

func anys(ids []int64) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

// hasEmbedded reports whether the file has an embedded text subtitle in
// lang that is not forced.
func hasEmbedded(f catalog.File, lang string) bool {
	for _, s := range f.Info.Subtitles {
		if !s.Image && play.IsTextSubtitle(s.Codec) && !s.Forced && subs.ISO1(s.Language) == lang {
			return true
		}
	}
	return false
}

// covered reports whether the file has a good subtitle in lang: an
// embedded text track, or a record that is not forced and neither out of
// sync nor rejected (a sidecar still to be checked counts: it is checked,
// not replaced by a download).
func covered(t target, lang string) bool {
	if hasEmbedded(t.file, lang) {
		return true
	}
	for _, s := range t.subs {
		if s.Language == lang && !s.Forced && s.Status != "out_of_sync" && s.Status != "rejected" {
			return true
		}
	}
	return false
}

// job is a row of subtitle_jobs.
type job struct {
	fileID   int64
	language string
	tries    int
	lastTry  int64
	nextTry  int64
	result   string
	rejected []string // RejectKeys of subtitles not to try again
}

type jobKey struct {
	fileID int64
	lang   string
}

// jobs loads the job rows of the given files.
func (w *Worker) jobs(ctx context.Context, fileIDs []int64) (map[jobKey]*job, error) {
	out := map[jobKey]*job{}
	for i := 0; i < len(fileIDs); i += idChunk {
		chunk := fileIDs[i:min(i+idChunk, len(fileIDs))]
		rows, err := w.rd.QueryContext(ctx, `SELECT file_id, language, tries, last_try, next_try, last_result, rejected
			FROM subtitle_jobs WHERE file_id IN (?`+strings.Repeat(",?", len(chunk)-1)+`)`, anys(chunk)...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			j := &job{}
			var rej string
			if err := rows.Scan(&j.fileID, &j.language, &j.tries, &j.lastTry, &j.nextTry, &j.result, &rej); err != nil {
				rows.Close()
				return nil, err
			}
			_ = json.Unmarshal([]byte(rej), &j.rejected)
			out[jobKey{j.fileID, j.language}] = j
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// saveJob writes a job row.
func (w *Worker) saveJob(ctx context.Context, j *job) error {
	rej, _ := json.Marshal(nonNil(j.rejected))
	_, err := w.db.ExecContext(ctx, `INSERT INTO subtitle_jobs(file_id, language, tries, last_try, next_try, last_result, rejected)
		VALUES(?, ?, ?, ?, ?, ?, ?) ON CONFLICT(file_id, language) DO UPDATE SET tries = excluded.tries,
		last_try = excluded.last_try, next_try = excluded.next_try, last_result = excluded.last_result, rejected = excluded.rejected`,
		j.fileID, j.language, j.tries, j.lastTry, j.nextTry, j.result, string(rej))
	return err
}

func nonNil(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

func (j *job) isRejected(key string) bool {
	for _, r := range j.rejected {
		if r == key {
			return true
		}
	}
	return false
}

func (j *job) reject(key string) {
	if !j.isRejected(key) {
		j.rejected = append(j.rejected, key)
	}
}
