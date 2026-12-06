package httpapi

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/play"
	"github.com/yomiwatch/yomi-server/internal/subs"
)

// Subtitle states of a title in one wanted language, as the admin list
// shows them: "ok" (an embedded track or a synced file), "pending" (only
// files that are not checked yet) or "none".
const (
	subOK      = "ok"
	subPending = "pending"
	subNone    = "none"
)

// adminSubtitleJSON is a subtitle file next to a media file (sidecar,
// downloaded or corrected copy). Embedded tracks are in adminFileJSON.Subtitles.
type adminSubtitleJSON struct {
	ID         int64           `json:"id"`
	Language   string          `json:"language"` // ISO 639-1; "" when unknown
	Forced     bool            `json:"forced"`
	Kind       string          `json:"kind"`   // sidecar | download | corrected
	Status     string          `json:"status"` // unchecked | in_sync | corrected | rejected | out_of_sync
	Correction json.RawMessage `json:"correction"`
	Score      *float64        `json:"score"`
}

// adminSubtitleJobJSON is the outcome of the last search for a file and
// language.
type adminSubtitleJobJSON struct {
	Language   string `json:"language"`
	LastResult string `json:"lastResult"` // found | not_found | no_match | waiting_for_quota | reference_failed | write_failed | rejected
	NextTry    int64  `json:"nextTry"`    // unix seconds; 0 = none planned
}

type fileSubs struct {
	files []adminSubtitleJSON
	jobs  []adminSubtitleJobJSON
}

func placeholders(n int) string { return "?" + strings.Repeat(",?", n-1) }

// loadFileSubs loads the subtitle records and search jobs of the files.
func (a *API) loadFileSubs(ctx context.Context, fileIDs []int64) (map[int64]*fileSubs, error) {
	out := map[int64]*fileSubs{}
	get := func(id int64) *fileSubs {
		if out[id] == nil {
			out[id] = &fileSubs{}
		}
		return out[id]
	}
	for i := 0; i < len(fileIDs); i += 500 {
		chunk := fileIDs[i:min(i+500, len(fileIDs))]
		args := make([]any, len(chunk))
		for j, id := range chunk {
			args[j] = id
		}
		rows, err := a.rd.QueryContext(ctx, `SELECT file_id, id, language, forced, kind, status, correction, score
			FROM subtitles WHERE file_id IN (`+placeholders(len(chunk))+`) ORDER BY id`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var fid int64
			var s adminSubtitleJSON
			var corr string
			if err := rows.Scan(&fid, &s.ID, &s.Language, &s.Forced, &s.Kind, &s.Status, &corr, &s.Score); err != nil {
				rows.Close()
				return nil, err
			}
			s.Correction = json.RawMessage("null")
			if json.Valid([]byte(corr)) && corr != "" {
				s.Correction = json.RawMessage(corr)
			}
			get(fid).files = append(get(fid).files, s)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		rows, err = a.rd.QueryContext(ctx, `SELECT file_id, language, last_result, next_try
			FROM subtitle_jobs WHERE file_id IN (`+placeholders(len(chunk))+`) ORDER BY language`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var fid int64
			var j adminSubtitleJobJSON
			if err := rows.Scan(&fid, &j.Language, &j.LastResult, &j.NextTry); err != nil {
				rows.Close()
				return nil, err
			}
			get(fid).jobs = append(get(fid).jobs, j)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// fileSubtitleState is the state of a file in one language: an embedded
// text track or a synced file is ok; a file still to be checked is pending.
func fileSubtitleState(f catalog.File, fs *fileSubs, lang string) string {
	if f.Problem == "" {
		for _, s := range f.Info.Subtitles {
			if !s.Image && play.IsTextSubtitle(s.Codec) && !s.Forced && subs.ISO1(s.Language) == lang {
				return subOK
			}
		}
	}
	state := subNone
	if fs != nil {
		for _, s := range fs.files {
			if s.Language != lang || s.Forced {
				continue
			}
			switch s.Status {
			case "in_sync", "corrected":
				return subOK
			case "unchecked":
				state = subPending
			}
		}
	}
	return state
}

// playedSubtitleStatus is the state per wanted language of the played file
// of a movie or episode; playable is false without a usable file.
func playedSubtitleStatus(files []catalog.File, fs map[int64]*fileSubs, langs []string) (st map[string]string, playable bool) {
	st = map[string]string{}
	pf, ok := catalog.PickPlayable(files)
	ok = ok && pf.Problem == ""
	for _, l := range langs {
		if !ok {
			st[l] = subNone
			continue
		}
		st[l] = fileSubtitleState(pf, fs[pf.ID], l)
	}
	return st, ok
}

// attachSubtitles fills subtitleFiles/subtitleJobs of the given file JSONs.
func attachSubtitles(files []adminFileJSON, fs map[int64]*fileSubs) {
	for i := range files {
		files[i].SubtitleFiles, files[i].SubtitleJobs = []adminSubtitleJSON{}, []adminSubtitleJobJSON{}
		if s := fs[files[i].ID]; s != nil {
			if s.files != nil {
				files[i].SubtitleFiles = s.files
			}
			if s.jobs != nil {
				files[i].SubtitleJobs = s.jobs
			}
		}
	}
}

// combineStatus folds the states of the episodes of a series.
func combineStatus(states []string) string {
	if len(states) == 0 {
		return subNone
	}
	ok, none := 0, 0
	for _, s := range states {
		switch s {
		case subOK:
			ok++
		case subNone:
			none++
		}
	}
	switch {
	case ok == len(states):
		return subOK
	case none == len(states):
		return subNone
	}
	return subPending
}

func fileIDsOf(m map[int64][]catalog.File) []int64 {
	var ids []int64
	for _, fs := range m {
		for _, f := range fs {
			ids = append(ids, f.ID)
		}
	}
	return ids
}

// browseSubtitles computes the subtitle state of the browse items matched
// by where/args (an items i WHERE clause): per item id the state per wanted
// language, and the ids whose played file lacks the first language.
func (a *API) browseSubtitles(ctx context.Context, kind, where string, args []any, langs []string) (status map[int64]map[string]string, noSubs map[int64]bool, err error) {
	status, noSubs = map[int64]map[string]string{}, map[int64]bool{}
	if len(langs) == 0 {
		return
	}
	// owner maps a movie or episode id to the browse item it belongs to.
	owner := map[int64]int64{}
	var q string
	if kind == "movie" {
		q = `SELECT i.id, i.id FROM items i` + where
	} else {
		q = `SELECT e.id, i.id FROM items i JOIN items z ON z.parent_id = i.id AND z.kind = 'season'
			JOIN items e ON e.parent_id = z.id AND e.kind = 'episode'` + where
	}
	rows, err := a.rd.QueryContext(ctx, q, args...)
	if err != nil {
		return
	}
	var ids []int64
	for rows.Next() {
		var child, parent int64
		if err = rows.Scan(&child, &parent); err != nil {
			rows.Close()
			return
		}
		owner[child] = parent
		ids = append(ids, child)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return
	}
	var files map[int64][]catalog.File
	if files, err = a.catalog.FilesOf(ctx, ids); err != nil {
		return
	}
	var fs map[int64]*fileSubs
	if fs, err = a.loadFileSubs(ctx, fileIDsOf(files)); err != nil {
		return
	}
	per := map[int64][]map[string]string{}
	for _, id := range ids {
		st, playable := playedSubtitleStatus(files[id], fs, langs)
		per[owner[id]] = append(per[owner[id]], st)
		if playable && st[langs[0]] == subNone {
			noSubs[owner[id]] = true
		}
	}
	for item, list := range per {
		m := map[string]string{}
		for _, l := range langs {
			states := make([]string, len(list))
			for i, st := range list {
				states[i] = st[l]
			}
			m[l] = combineStatus(states)
		}
		status[item] = m
	}
	return
}
