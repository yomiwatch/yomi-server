package httpapi

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/yomiwatch/yomi-server/internal/catalog"
	"github.com/yomiwatch/yomi-server/internal/play"
	"github.com/yomiwatch/yomi-server/internal/subs"
	"github.com/yomiwatch/yomi-server/internal/subsettings"
)

// Subtitle states of a title in one wanted language, as the admin list
// shows them: "ok" (an embedded track or a synced file), "pending" (only
// files that are not checked yet) or "none".
const (
	subOK      = "ok"
	subPending = "pending"
	subNone    = "none"
	subPartial = "partial" // series: some episodes have one, none only unchecked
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
	// Location: "media" (next to the video) or "data" (Yomi's data folder:
	// the media folder is read-only, or the name next to the video is taken).
	Location string `json:"location"`
	// LocationReason: why a download is in the data folder: name_taken |
	// not_writable; "" otherwise (or not known).
	LocationReason string `json:"locationReason"`
	// CheckNote: why an unchecked subtitle stays unchecked after a check:
	// no_reference | no_speech | reference_sparse | subtitle_sparse |
	// audio_inconclusive | error; "" when
	// not checked yet (or decided).
	CheckNote string `json:"checkNote"`
}

// adminSubtitleJobJSON is the outcome of the last search for a file and
// language.
type adminSubtitleJobJSON struct {
	Language   string `json:"language"`
	LastResult string `json:"lastResult"` // found | not_found | no_match | waiting_for_quota | waiting_for_login | waiting_for_provider | reference_failed | write_failed | rejected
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
		rows, err := a.rd.QueryContext(ctx, `SELECT s.file_id, s.id, s.language, s.forced, s.kind, s.status, s.correction, s.score,
			s.path, f.path, s.stored_reason, s.check_note FROM subtitles s JOIN files f ON f.id = s.file_id
			WHERE s.file_id IN (`+placeholders(len(chunk))+`) ORDER BY s.id`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var fid int64
			var s adminSubtitleJSON
			var corr, path, video string
			if err := rows.Scan(&fid, &s.ID, &s.Language, &s.Forced, &s.Kind, &s.Status, &corr, &s.Score, &path, &video, &s.LocationReason, &s.CheckNote); err != nil {
				rows.Close()
				return nil, err
			}
			s.Location = "data"
			if s.Kind == "sidecar" || filepath.Dir(path) == filepath.Dir(video) { // a sidecar may be in a Subs folder
				s.Location = "media"
			}
			s.Correction = json.RawMessage("null")
			var obj map[string]json.RawMessage // only a JSON object counts
			if json.Unmarshal([]byte(corr), &obj) == nil && obj != nil {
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

func fileIDsOf(m map[int64][]catalog.File) []int64 {
	var ids []int64
	for _, fs := range m {
		for _, f := range fs {
			ids = append(ids, f.ID)
		}
	}
	return ids
}

// subtitleLanguagesOn returns the wanted languages, or nil while subtitles
// are off (no active provider): then no subtitle work is done at all.
func (a *API) subtitleLanguagesOn(ctx context.Context) []string {
	if !slices.ContainsFunc(subsettings.Providers(a.subGetter(ctx), a.cfg.SubtitleProviders), subsettings.ProviderState.Active) {
		return nil
	}
	return a.SubtitleLanguages(ctx)
}

// playedFile selects the id of the played file of the movie or episode in
// column col (what catalog.PickPlayable picks: a good file with the widest
// video, else the first one with a problem).
func playedFile(col string) string {
	return `(SELECT f.id FROM files f WHERE f.item_id = ` + col + `
		ORDER BY f.problem != '', COALESCE(f.video_width, 0) DESC, f.id LIMIT 1)`
}

// subtitleNone is true for a playable file pf without a good subtitle in a
// language: no embedded text track and no file that is not forced, out of
// sync or rejected. A file whose probe is not read yet (sub_langs NULL) is
// left out. Placeholders: the LIKE pattern, then the language.
const subtitleNone = `pf.problem = '' AND pf.sub_langs IS NOT NULL AND pf.sub_langs NOT LIKE ? AND NOT EXISTS (
	SELECT 1 FROM subtitles s WHERE s.file_id = pf.id AND s.language = ? AND s.forced = 0
		AND s.status NOT IN ('out_of_sync', 'rejected'))`

// noSubsCond is the condition (on items i) that a movie, or a series with
// an episode, lacks a good subtitle in lang; its arguments follow.
func noSubsCond(kind, lang string) (string, []any) {
	if lang == "" {
		return "0", nil
	}
	like := "%," + lang + ",%"
	if kind == "movie" {
		return `EXISTS (SELECT 1 FROM files pf WHERE pf.id = ` + playedFile("i.id") + ` AND ` + subtitleNone + `)`, []any{like, lang}
	}
	return `EXISTS (SELECT 1 FROM items z JOIN items e ON e.parent_id = z.id AND e.kind = 'episode'
		JOIN files pf ON pf.id = ` + playedFile("e.id") + `
		WHERE z.parent_id = i.id AND z.kind = 'season' AND ` + subtitleNone + `)`, []any{like, lang}
}

// subtitleCoverageJSON counts the episodes of a series (with a playable
// file) that have a synced subtitle, or only unchecked ones, in a language.
type subtitleCoverageJSON struct {
	OK      int `json:"ok"`
	Pending int `json:"pending"`
	Total   int `json:"total"`
}

func (c subtitleCoverageJSON) state() string {
	switch {
	case c.Total == 0:
		return subNone
	case c.OK == c.Total:
		return subOK
	case c.Pending > 0:
		return subPending
	case c.OK > 0:
		return subPartial
	}
	return subNone
}

// seriesCoverage reads the coverage of the given series per language: one
// query per language, whatever the number of episodes.
func (a *API) seriesCoverage(ctx context.Context, seriesIDs []int64, langs []string) (map[int64]map[string]subtitleCoverageJSON, error) {
	out := map[int64]map[string]subtitleCoverageJSON{}
	if len(seriesIDs) == 0 {
		return out, nil
	}
	ok := `(COALESCE(pf.sub_langs, '') LIKE ?1 OR EXISTS (SELECT 1 FROM subtitles s WHERE s.file_id = pf.id AND s.language = ?2
		AND s.forced = 0 AND s.status IN ('in_sync', 'corrected')))`
	unchecked := `EXISTS (SELECT 1 FROM subtitles s WHERE s.file_id = pf.id AND s.language = ?2 AND s.forced = 0 AND s.status = 'unchecked')`
	ids := make([]string, len(seriesIDs))
	for i, id := range seriesIDs {
		ids[i] = strconv.FormatInt(id, 10)
	}
	for _, l := range langs {
		rows, err := a.rd.QueryContext(ctx, `SELECT z.parent_id, COUNT(*), SUM(`+ok+`), SUM(NOT `+ok+` AND `+unchecked+`)
			FROM items z JOIN items e ON e.parent_id = z.id AND e.kind = 'episode'
			JOIN files pf ON pf.id = `+playedFile("e.id")+` AND pf.problem = ''
			WHERE z.kind = 'season' AND z.parent_id IN (`+strings.Join(ids, ",")+`) GROUP BY z.parent_id`, "%,"+l+",%", l)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var c subtitleCoverageJSON
			if err := rows.Scan(&id, &c.Total, &c.OK, &c.Pending); err != nil {
				rows.Close()
				return nil, err
			}
			if out[id] == nil {
				out[id] = map[string]subtitleCoverageJSON{}
			}
			out[id][l] = c
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// pageSubtitles fills subtitleStatus (and for a series subtitleCoverage) of
// the items of one browse page: the movies from their already loaded files,
// the series from one query per language.
func (a *API) pageSubtitles(ctx context.Context, items []adminBrowseItemJSON, movieFiles map[int64][]catalog.File, langs []string) error {
	for i := range items {
		items[i].SubtitleStatus = map[string]string{}
	}
	if len(langs) == 0 {
		return nil
	}
	fs, err := a.loadFileSubs(ctx, fileIDsOf(movieFiles))
	if err != nil {
		return err
	}
	var seriesIDs []int64
	for _, it := range items {
		if it.Kind == "series" {
			seriesIDs = append(seriesIDs, it.ID)
		}
	}
	cov, err := a.seriesCoverage(ctx, seriesIDs, langs)
	if err != nil {
		return err
	}
	for i := range items {
		it := &items[i]
		if it.Kind == "movie" {
			it.SubtitleStatus, _ = playedSubtitleStatus(movieFiles[it.ID], fs, langs)
			continue
		}
		it.SubtitleCoverage = map[string]subtitleCoverageJSON{}
		for _, l := range langs {
			c := cov[it.ID][l]
			it.SubtitleCoverage[l] = c
			it.SubtitleStatus[l] = c.state()
		}
	}
	return nil
}
