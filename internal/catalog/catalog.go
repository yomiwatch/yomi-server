// Package catalog holds the library queries for the TV API (home screen,
// overview, detail, search, favourites) and keeps track of progress per
// profile.
package catalog

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/yomiwatch/yomi-server/internal/probe"
	"github.com/yomiwatch/yomi-server/internal/segments"
)

var (
	// ErrNotFound: the item (or file) does not exist.
	ErrNotFound = errors.New("item not found")
	// ErrNotPlayable: the item is not a movie or episode.
	ErrNotPlayable = errors.New("this item cannot be played")
	// ErrInvalidProgress: position or duration is invalid.
	ErrInvalidProgress = errors.New("invalid progress")
	// ErrInvalidQuery: invalid kind, filter or sort order.
	ErrInvalidQuery = errors.New("invalid query")
	// ErrNotFavoritable: only movies and series can be favourites.
	ErrNotFavoritable = errors.New("only movies and series can be favourites")
)

const (
	watchedFraction = 0.9
	rowLimit        = 20
	searchLimit     = 50
	defaultPage     = 60
	maxPage         = 200
)

// Catalog answers questions about the library.
type Catalog struct {
	db  *sql.DB
	rd  *sql.DB // reads; db unless SetReader
	now func() time.Time
	// ImageURL turns an image key into a URL ("" stays "").
	ImageURL func(key string) string
	// MetadataLanguage (optional) is the server's metadata language, for
	// the label of unchecked subtitles.
	MetadataLanguage func(ctx context.Context) string
	// onNewEpisodeCandidate (tests) runs for every series newEpisodes loads.
	onNewEpisodeCandidate func()
	// shuffle (tests) replaces rand.Shuffle in Screensaver.
	shuffle func(n int, swap func(i, j int))
	// segmentSources (optional) are the enabled segment sources in order; nil: no segments.
	segmentSources func(ctx context.Context) []segments.Source
}

// New creates a Catalog. now is the clock (time.Now in production).
func New(db *sql.DB, now func() time.Time) *Catalog {
	if now == nil {
		now = time.Now
	}
	return &Catalog{db: db, rd: db, now: now, ImageURL: func(k string) string { return "/api/v1/images/" + k }, shuffle: rand.Shuffle}
}

// SetReader makes the catalogue read through r (read-only connections, see
// db.OpenReader), so its reads do not wait behind the single writer
// connection. nil keeps reading through the writer.
func (c *Catalog) SetReader(r *sql.DB) {
	if r != nil {
		c.rd = r
	}
}

// SetSegmentSources sets where the segment sources come from (settings and
// added providers; the catalogue does not know those). Without it items
// have no segments.
func (c *Catalog) SetSegmentSources(f func(ctx context.Context) []segments.Source) {
	c.segmentSources = f
}

// playedSegments are the segments of a file, merged by the sources.
func (c *Catalog) playedSegments(ctx context.Context, fileID int64, durationS float64) ([]segments.Public, error) {
	if c.segmentSources == nil {
		return nil, nil
	}
	return segments.ForFile(ctx, c.rd, fileID, durationS, c.segmentSources(ctx))
}

// Images are the image URLs of an item. Episodes and seasons inherit logo,
// backdrop and poster from the series if they have none of their own.
type Images struct {
	Poster   string `json:"poster"`
	Backdrop string `json:"backdrop"`
	Logo     string `json:"logo"`
	Still    string `json:"still"`
	// BackdropFocus is the point of the backdrop that stays in view when
	// a screen shows only part of it; nil until it is found.
	BackdropFocus *Focus `json:"backdropFocus,omitempty"`
}

// Focus is a point of a picture as fractions of its width and height
// (0..1), for use as the CSS object-position (images.Focus).
type Focus struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// focusOf is the focus read from image_focus, nil when there is none.
func focusOf(x, y sql.NullFloat64) *Focus {
	if !x.Valid || !y.Valid {
		return nil
	}
	return &Focus{X: x.Float64, Y: y.Float64}
}

// Progress is a profile's progress in a movie or episode.
type Progress struct {
	PositionS float64 `json:"positionS"`
	DurationS float64 `json:"durationS"`
	Watched   bool    `json:"watched"`
	updatedAt int64
}

// Item is a movie, series, season or episode as the TV shows it.
type Item struct {
	ID          int64     `json:"id"`
	Kind        string    `json:"kind"`
	Title       string    `json:"title"`
	Year        int       `json:"year,omitempty"`
	Overview    string    `json:"overview,omitempty"`
	Season      *int      `json:"season,omitempty"`
	Episode     *int      `json:"episode,omitempty"`
	ParentID    int64     `json:"parentId,omitempty"`
	SeriesID    int64     `json:"seriesId,omitempty"`
	SeriesTitle string    `json:"seriesTitle,omitempty"`
	AddedAt     int64     `json:"addedAt"`
	Images      Images    `json:"images"`
	Progress    *Progress `json:"progress,omitempty"`
	Favorite    bool      `json:"favorite"`
	// Genres are the names of a movie's or series' genres (TMDB, in the
	// metadata language); only on the screensaver's titles.
	Genres       []string `json:"genres,omitempty"`
	SeasonCount  int      `json:"seasonCount,omitempty"`
	EpisodeCount int      `json:"episodeCount,omitempty"`
	WatchedCount int      `json:"watchedCount,omitempty"`
}

// AudioTrack is an audio track of the file to be played.
type AudioTrack struct {
	Index    int    `json:"index"`
	Codec    string `json:"codec"`
	Language string `json:"language,omitempty"`
	Title    string `json:"title,omitempty"`
	Channels int    `json:"channels"`
	Default  bool   `json:"default"`
}

// SubtitleTrack is a subtitle track. Image = image-based subtitle (burn-in
// only, so the video is transcoded).
type SubtitleTrack struct {
	Index    int    `json:"index"`
	Codec    string `json:"codec"`
	Language string `json:"language,omitempty"`
	Title    string `json:"title,omitempty"`
	Image    bool   `json:"image"`
	Default  bool   `json:"default"`
	Forced   bool   `json:"forced"`
	// Unchecked: an external subtitle the server has not found in sync
	// (not checked yet, or found out of sync); a track choice prefers
	// another one in its language.
	Unchecked bool `json:"-"`
}

// VideoInfo is the picture of the file that is played: its size and HDR
// format ("", "hdr10", "hlg", "dv", "dv-hdr10"), for the quality badges.
type VideoInfo struct {
	Width  int    `json:"width"`
	Height int    `json:"height"`
	HDR    string `json:"hdr,omitempty"`
}

// Detail is an item's detail page.
type Detail struct {
	Item
	DurationS float64 `json:"durationS,omitempty"`
	// Video: of the played file for a movie or episode, of the next
	// episode's file for a series; absent without a usable file.
	Video *VideoInfo `json:"video,omitempty"`
	// Rating: the effective age rating (manual override, else TMDB) of the
	// item's root (the series for a season or episode); absent when unknown.
	Rating      *int            `json:"rating,omitempty"`
	Audio       []AudioTrack    `json:"audio,omitempty"`
	Subtitles   []SubtitleTrack `json:"subtitles,omitempty"`
	Seasons     []Item          `json:"seasons,omitempty"`
	Episodes    []Item          `json:"episodes,omitempty"`
	NextEpisode *Item           `json:"nextEpisode,omitempty"`
	// Segments: of the played file for a movie or episode (see segments.ForFile).
	Segments []segments.Public `json:"segments,omitempty"`
}

// Home holds the rows of the home screen, in the order the apps show them
// (see Catalog.Home).
type Home struct {
	ContinueWatching []Item           `json:"continueWatching"`
	NewEpisodes      []Item           `json:"newEpisodes"`
	Collections      []CollectionCard `json:"collections"`
	Favorites        []Item           `json:"favorites"`
	Discover         []Item           `json:"discover"`
	RecentlyAdded    []Item           `json:"recentlyAdded"`
}

// ListQuery is an overview query. Empty fields get the default (filter
// "all", sort "recent", limit 60).
type ListQuery struct {
	Kind   string // "movie" or "series"
	Filter string // "all" or "unwatched"
	Genre  string // no effect yet: genres are not stored (yet)
	Sort   string // "recent" or "title"
	Offset int
	Limit  int
}

// ListResult is one page of an overview.
type ListResult struct {
	Total int    `json:"total"`
	Items []Item `json:"items"`
}

// File is the file used for playback.
type File struct {
	ID      int64
	ItemID  int64
	Path    string
	Size    int64
	Problem string
	Info    probe.Info
}

// goodFile: a file without a problem. The scanner sets a problem for
// unreadable ffprobe output and for files without a video stream, so this
// matches what PlayableFile considers usable.
const goodFile = `fl.problem = '' AND fl.probe_json != ''`

// profileMaxAge: the age limit of profile @pid (NULL: no limit).
const profileMaxAge = `(SELECT pa.max_age FROM profiles pa WHERE pa.id = @pid)`

// profileKidsOnly: 1 when profile @pid sees only titles for children
// (0 also for an unknown profile).
const profileKidsOnly = `COALESCE((SELECT pk.kids_only FROM profiles pk WHERE pk.id = @pid), 0)`

// libraryOK: item alias x is in a library of profile @pid's household. The
// unary + keeps SQLite from looking items up through items_library_id
// (without statistics it prefers that index): a library holds nearly every
// item, so the episodes of a series (episodesOf) were found by scanning the
// whole library per series instead of through items_parent_id (seconds on
// the home screen with a few hundred series).
func libraryOK(x string) string {
	return `+` + x + `.library_id IN (SELECT hl.library_id FROM household_libraries hl
		WHERE hl.household_id = (SELECT pl.household_id FROM profiles pl WHERE pl.id = @pid))`
}

// KidsGenreList are the TMDB genres of titles for children, for SQL:
// Animation (16), Family (10751) and, for series, Kids (10762).
const KidsGenreList = `16, 10751, 10762`

// ageOK returns the access condition for item alias x and profile @pid. It
// holds if the item's library is one of the profile's household's libraries
// (an episode or season has the library of its series), if the profile
// has no age limit or the effective rating (manual override, else TMDB) of
// the item's root is known and at most the limit, and if the profile does
// not see only titles for children or the root is one: set by hand
// (kids_override), else by one of its genres (KidsGenreList). The root is the
// item itself for a movie or series and its series for a season or
// episode, so a series is visible or hidden as a whole. Every catalogue
// query and Allowed use it, so the rules apply everywhere.
//
// Parameters: SQLite numbers @pid at its first appearance and each
// anonymous ? after the highest number so far, while positional arguments
// bind by position. A query that mixes them must therefore use @pid before
// the first ? (baseSelect does, so query() is safe); otherwise use named
// parameters only.
func ageOK(x string) string {
	root := `CASE ` + x + `.kind WHEN 'season' THEN ` + x + `.parent_id
		WHEN 'episode' THEN COALESCE((SELECT rs.parent_id FROM items rs WHERE rs.id = ` + x + `.parent_id AND rs.kind = 'season'), ` + x + `.parent_id)
		ELSE ` + x + `.id END`
	return `(` + libraryOK(x) + `
		AND (` + profileMaxAge + ` IS NULL OR COALESCE((SELECT COALESCE(r.rating_override, r.rating) FROM items r
		WHERE r.id = ` + root + `) <= ` + profileMaxAge + `, 0))
		AND (` + profileKidsOnly + ` = 0 OR COALESCE((SELECT k.kids_override FROM items k WHERE k.id = ` + root + `),
			EXISTS (SELECT 1 FROM item_genres kg WHERE kg.item_id = ` + root + ` AND kg.genre_id IN (` + KidsGenreList + `))) = 1))`
}

// playableCond: movie or episode i with at least one usable file, allowed
// for profile @pid.
var playableCond = ageOK("i") + ` AND EXISTS (SELECT 1 FROM files fl WHERE fl.item_id = i.id AND ` + goodFile + `)`

// playableEp: episode e with at least one usable file, allowed for
// profile @pid.
var playableEp = ageOK("e") + ` AND EXISTS (SELECT 1 FROM files fl WHERE fl.item_id = e.id AND ` + goodFile + `)`

// visibleCond: what the TV shows profile @pid: movies and episodes with a
// usable file, series and seasons with at least one such episode, all
// within the profile's age limit.
var visibleCond = `(` + ageOK("i") + ` AND (CASE WHEN i.kind IN ('series', 'season') THEN EXISTS (SELECT 1 ` + episodesOf + `) ELSE ` + playableCond + ` END))`

// SortAdded: for a series the newest episode counts.
const SortAdded = `(CASE WHEN i.kind = 'series' THEN COALESCE((SELECT MAX(e.added_at) FROM items e
	JOIN items s2 ON e.parent_id = s2.id WHERE s2.parent_id = i.id), i.added_at) ELSE i.added_at END)`

// episodesOf: playable episodes of series or season i (for profile @pid).
// The unary + keeps SQLite from looking the episodes up through an
// automatic index on kind (every series against every episode: seconds
// with a few thousand episodes) instead of through items_parent_id.
var episodesOf = `FROM items e WHERE +e.kind = 'episode' AND (e.parent_id = i.id
	OR e.parent_id IN (SELECT s3.id FROM items s3 WHERE s3.parent_id = i.id AND s3.kind = 'season'))
	AND ` + playableEp

var baseSelect = `SELECT i.id, i.kind, i.title, COALESCE(i.year, 0), i.overview, i.season, i.episode,
	COALESCE(i.parent_id, 0), i.added_at, i.poster, i.backdrop, i.logo, i.still,
	COALESCE(sr.id, 0), COALESCE(sr.title, ''), COALESCE(sr.poster, ''), COALESCE(sr.backdrop, ''), COALESCE(sr.logo, ''),
	p.position_s, p.duration_s, p.watched, COALESCE(p.updated_at, 0), fav.item_id IS NOT NULL,
	CASE WHEN i.kind = 'series' THEN (SELECT COUNT(*) FROM items c WHERE c.parent_id = i.id AND c.kind = 'season'
		AND EXISTS (SELECT 1 FROM items e WHERE e.parent_id = c.id AND e.kind = 'episode' AND ` + playableEp + `)) ELSE 0 END,
	CASE WHEN i.kind IN ('series', 'season') THEN (SELECT COUNT(*) ` + episodesOf + `) ELSE 0 END,
	CASE WHEN i.kind IN ('series', 'season') THEN (SELECT COUNT(*) ` + episodesOf + `
		AND EXISTS (SELECT 1 FROM progress pw WHERE pw.item_id = e.id AND pw.profile_id = @pid AND pw.watched = 1)) ELSE 0 END,
	bf.x, bf.y
	FROM items i
	LEFT JOIN items par ON par.id = i.parent_id
	LEFT JOIN items sr ON sr.id = CASE i.kind WHEN 'episode' THEN par.parent_id WHEN 'season' THEN i.parent_id END
	LEFT JOIN progress p ON p.item_id = i.id AND p.profile_id = @pid
	LEFT JOIN favorites fav ON fav.item_id = i.id AND fav.profile_id = @pid
	LEFT JOIN image_focus bf ON bf.key = CASE WHEN i.backdrop != '' THEN i.backdrop ELSE COALESCE(sr.backdrop, '') END `

// episodeOrder: special episodes (season 0) last.
const episodeOrder = ` ORDER BY CASE WHEN i.season = 0 THEN 1 ELSE 0 END, i.season, i.episode, i.id`

// query runs baseSelect + rest. rest may use anonymous ? (bound to args in
// order) because baseSelect already uses @pid before them (see ageOK).
func (c *Catalog) query(ctx context.Context, profileID int64, rest string, args ...any) ([]Item, error) {
	args = append([]any{sql.Named("pid", profileID)}, args...)
	rows, err := c.rd.QueryContext(ctx, baseSelect+rest, args...)
	if err != nil {
		return nil, fmt.Errorf("query items: %w", err)
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		var it Item
		var season, episode sql.NullInt64
		var poster, backdrop, logo, still, srPoster, srBackdrop, srLogo string
		var pos, dur sql.NullFloat64
		var watched sql.NullBool
		var updated int64
		var fx, fy sql.NullFloat64
		if err := rows.Scan(&it.ID, &it.Kind, &it.Title, &it.Year, &it.Overview, &season, &episode,
			&it.ParentID, &it.AddedAt, &poster, &backdrop, &logo, &still,
			&it.SeriesID, &it.SeriesTitle, &srPoster, &srBackdrop, &srLogo,
			&pos, &dur, &watched, &updated, &it.Favorite,
			&it.SeasonCount, &it.EpisodeCount, &it.WatchedCount, &fx, &fy); err != nil {
			return nil, fmt.Errorf("read item: %w", err)
		}
		if season.Valid {
			n := int(season.Int64)
			it.Season = &n
		}
		if episode.Valid {
			n := int(episode.Int64)
			it.Episode = &n
		}
		if pos.Valid {
			it.Progress = &Progress{PositionS: pos.Float64, DurationS: dur.Float64, Watched: watched.Bool, updatedAt: updated}
		}
		it.Images = Images{
			Poster:   c.url(first(poster, srPoster)),
			Backdrop: c.url(first(backdrop, srBackdrop)),
			Logo:     c.url(first(logo, srLogo)),
			Still:    c.url(still),
		}
		if it.Images.Backdrop != "" {
			it.Images.BackdropFocus = focusOf(fx, fy)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (c *Catalog) url(key string) string {
	if key == "" {
		return ""
	}
	return c.ImageURL(key)
}

// Home returns the rows of the home screen.
//
// Continue watching: movies with progress that have not been watched yet,
// and one episode per series: the most recently touched one if it is not
// finished, otherwise the next unwatched one (see nextEpisode); if there is
// none left, the series is not included. Order: most recently updated
// progress first. A series in new episodes is left out.
//
// New episodes, collections, favourites, discover: see newEpisodes,
// collectionCards, Favorites and discover. Recently added: movies and
// series, newest first.
func (c *Catalog) Home(ctx context.Context, profileID int64) (Home, error) {
	var h Home
	var err error
	if h.NewEpisodes, err = c.newEpisodes(ctx, profileID); err != nil {
		return Home{}, err
	}
	skip := map[int64]bool{}
	for _, e := range h.NewEpisodes {
		skip[e.SeriesID] = true
	}
	if h.ContinueWatching, err = c.continueWatching(ctx, profileID, skip); err != nil {
		return Home{}, err
	}
	if h.Collections, err = c.collectionCards(ctx, profileID); err != nil {
		return Home{}, err
	}
	if h.Favorites, err = c.favorites(ctx, profileID, rowLimit); err != nil {
		return Home{}, err
	}
	if h.Discover, err = c.discover(ctx, profileID); err != nil {
		return Home{}, err
	}
	h.RecentlyAdded, err = c.query(ctx, profileID,
		`WHERE i.kind IN ('movie', 'series') AND `+visibleCond+` ORDER BY `+SortAdded+` DESC, i.id DESC LIMIT ?`, rowLimit)
	if err != nil {
		return Home{}, err
	}
	return h, nil
}

// listClauses builds List's WHERE (with one ? for the kind) and ORDER BY.
func listClauses(q ListQuery) (where, order string, err error) {
	where = `WHERE i.kind = ? AND ` + visibleCond
	switch q.Filter {
	case "", "all":
	case "unwatched":
		if q.Kind == "movie" {
			where += ` AND COALESCE(p.watched, 0) = 0`
		} else {
			where += ` AND EXISTS (SELECT 1 ` + episodesOf + ` AND NOT EXISTS (SELECT 1 FROM progress pw
				WHERE pw.item_id = e.id AND pw.profile_id = @pid AND pw.watched = 1))`
		}
	default:
		return "", "", ErrInvalidQuery
	}
	switch q.Sort {
	case "", "recent":
		order = ` ORDER BY ` + SortAdded + ` DESC, i.id DESC`
	case "title":
		order = ` ORDER BY i.sort_title, i.id`
	default:
		return "", "", ErrInvalidQuery
	}
	return where, order, nil
}

// List returns a page of the overview of movies or series.
func (c *Catalog) List(ctx context.Context, profileID int64, q ListQuery) (ListResult, error) {
	if q.Kind != "movie" && q.Kind != "series" {
		return ListResult{}, ErrInvalidQuery
	}
	where, order, err := listClauses(q)
	if err != nil {
		return ListResult{}, err
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	if q.Limit <= 0 {
		q.Limit = defaultPage
	}
	q.Limit = min(q.Limit, maxPage)

	var res ListResult
	if err := c.rd.QueryRowContext(ctx, `SELECT COUNT(*) FROM items i
		LEFT JOIN progress p ON p.item_id = i.id AND p.profile_id = @pid `+where,
		sql.Named("pid", profileID), q.Kind).Scan(&res.Total); err != nil {
		return ListResult{}, fmt.Errorf("count items: %w", err)
	}
	items, err := c.query(ctx, profileID, where+order+` LIMIT ? OFFSET ?`, q.Kind, q.Limit, q.Offset)
	if err != nil {
		return ListResult{}, err
	}
	res.Items = items
	return res, nil
}

// Search finds movies and series by title (case-insensitive, literal).
func (c *Catalog) Search(ctx context.Context, profileID int64, q string) ([]Item, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return []Item{}, nil
	}
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	like := "%" + r.Replace(strings.ToLower(q)) + "%"
	return c.query(ctx, profileID,
		`WHERE i.kind IN ('movie', 'series') AND `+visibleCond+`
		 AND (lower(i.title) LIKE ? ESCAPE '\' OR i.sort_title LIKE ? ESCAPE '\')
		 ORDER BY i.sort_title, i.id LIMIT ?`, like, like, searchLimit)
}

// Detail returns an item's detail page: a movie or episode with tracks (of
// the file that is played), a series with seasons and the next episode, a
// season with episodes.
func (c *Catalog) Detail(ctx context.Context, profileID, id int64) (Detail, error) {
	items, err := c.query(ctx, profileID, `WHERE i.id = ? AND `+ageOK("i"), id)
	if err != nil {
		return Detail{}, err
	}
	if len(items) == 0 {
		return Detail{}, ErrNotFound
	}
	d := Detail{Item: items[0]}
	switch d.Kind {
	case "movie", "episode":
		f, err := c.PlayableFile(ctx, id)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return Detail{}, err
		}
		if err == nil && f.Problem == "" {
			d.DurationS = f.Info.DurationS
			d.Audio, d.Subtitles = Tracks(f.Info)
			ext, err := c.ExternalTracks(ctx, f.ID, d.Subtitles)
			if err != nil {
				return Detail{}, err
			}
			for _, e := range ext {
				d.Subtitles = append(d.Subtitles, e.Track)
			}
			d.Video = VideoOf(f.Info)
			if d.Segments, err = c.playedSegments(ctx, f.ID, f.Info.DurationS); err != nil {
				return Detail{}, err
			}
		}
		if d.Kind == "episode" {
			eps, err := c.seriesEpisodes(ctx, profileID, d.SeriesID)
			if err != nil {
				return Detail{}, err
			}
			reg := regularEpisodes(eps)
			for i, e := range reg {
				if e.ID == id && i+1 < len(reg) {
					next := reg[i+1]
					d.NextEpisode = &next
				}
			}
		}
	case "series":
		if d.Seasons, err = c.query(ctx, profileID, `WHERE i.parent_id = ? AND i.kind = 'season' AND `+visibleCond+episodeOrder, id); err != nil {
			return Detail{}, err
		}
		eps, err := c.seriesEpisodes(ctx, profileID, id)
		if err != nil {
			return Detail{}, err
		}
		if len(eps) > 0 && !hasProgress(eps) {
			d.NextEpisode = &regularEpisodes(eps)[0]
		} else {
			d.NextEpisode = nextEpisode(eps)
		}
		if d.NextEpisode != nil {
			f, err := c.PlayableFile(ctx, d.NextEpisode.ID)
			if err != nil && !errors.Is(err, ErrNotFound) {
				return Detail{}, err
			}
			if err == nil && f.Problem == "" {
				d.Video = VideoOf(f.Info)
			}
		}
	case "season":
		if d.Episodes, err = c.query(ctx, profileID,
			`WHERE i.parent_id = ? AND i.kind = 'episode' AND `+playableCond+episodeOrder, id); err != nil {
			return Detail{}, err
		}
	}
	if d.Rating, err = c.rootRating(ctx, d.Item); err != nil {
		return Detail{}, err
	}
	return d, nil
}

// rootRating returns the effective rating (override, else TMDB) of its
// root: the item itself for a movie or series, the series for a season or
// episode. Nil when unknown.
func (c *Catalog) rootRating(ctx context.Context, it Item) (*int, error) {
	root := it.ID
	switch it.Kind {
	case "season":
		root = it.ParentID
	case "episode":
		root = it.SeriesID
		if root == 0 {
			root = it.ParentID
		}
	}
	var r sql.NullInt64
	err := c.rd.QueryRowContext(ctx, `SELECT COALESCE(rating_override, rating) FROM items WHERE id = ?`, root).Scan(&r)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !r.Valid) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read rating: %w", err)
	}
	n := int(r.Int64)
	return &n, nil
}

// VideoOf is the picture of info, or nil when it has no size.
func VideoOf(info probe.Info) *VideoInfo {
	if info.Video.Width == 0 || info.Video.Height == 0 {
		return nil
	}
	return &VideoInfo{Width: info.Video.Width, Height: info.Video.Height, HDR: info.Video.HDR}
}

// continueWatching builds the continue watching row (see Home), without the
// series in skip.
func (c *Catalog) continueWatching(ctx context.Context, profileID int64, skip map[int64]bool) ([]Item, error) {
	type entry struct {
		ts   int64
		item Item
	}
	var entries []entry
	movies, err := c.query(ctx, profileID,
		`WHERE i.kind = 'movie' AND p.position_s > 0 AND p.position_s < p.duration_s AND `+playableCond+`
		 AND NOT EXISTS (SELECT 1 FROM continue_hidden h WHERE h.profile_id = @pid AND h.item_id = i.id AND h.hidden_at >= p.updated_at)
		 ORDER BY p.updated_at DESC, i.id DESC LIMIT ?`, rowLimit)
	if err != nil {
		return nil, err
	}
	for _, f := range movies {
		entries = append(entries, entry{f.Progress.updatedAt, f})
	}
	// The age filter and the hidden series come before the LIMIT, so they
	// cannot crowd allowed ones out.
	rows, err := c.rd.QueryContext(ctx, `SELECT s.parent_id, MAX(p.updated_at) FROM progress p
		JOIN items e ON e.id = p.item_id AND e.kind = 'episode'
		JOIN items s ON s.id = e.parent_id
		WHERE p.profile_id = @pid AND s.parent_id IS NOT NULL AND `+ageOK("e")+`
		GROUP BY s.parent_id
		HAVING MAX(p.updated_at) > COALESCE((SELECT h.hidden_at FROM continue_hidden h WHERE h.profile_id = @pid AND h.item_id = s.parent_id), -1)
		ORDER BY 2 DESC LIMIT @lim`, sql.Named("pid", profileID), sql.Named("lim", rowLimit+len(skip)))
	if err != nil {
		return nil, fmt.Errorf("series with progress: %w", err)
	}
	type seriesTS struct{ id, ts int64 }
	var series []seriesTS
	for rows.Next() {
		var st seriesTS
		if err := rows.Scan(&st.id, &st.ts); err != nil {
			rows.Close()
			return nil, err
		}
		series = append(series, st)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, st := range series {
		if skip[st.id] {
			continue
		}
		eps, err := c.seriesEpisodes(ctx, profileID, st.id)
		if err != nil {
			return nil, err
		}
		if next := nextEpisode(eps); next != nil {
			entries = append(entries, entry{st.ts, *next})
		}
	}
	slices.SortStableFunc(entries, func(a, b entry) int { return cmp.Compare(b.ts, a.ts) })
	out := []Item{}
	for _, e := range entries {
		if len(out) == rowLimit {
			break
		}
		out = append(out, e.item)
	}
	return out, nil
}

// Tracks lists the audio and subtitle tracks of info.
func Tracks(info probe.Info) ([]AudioTrack, []SubtitleTrack) {
	audio := []AudioTrack{}
	for _, a := range info.Audio {
		audio = append(audio, AudioTrack{Index: a.Index, Codec: a.Codec, Language: a.Language, Title: a.Title,
			Channels: a.Channels, Default: a.Default})
	}
	subs := []SubtitleTrack{}
	for _, s := range info.Subtitles {
		subs = append(subs, SubtitleTrack{Index: s.Index, Codec: s.Codec, Language: s.Language, Title: s.Title,
			Image: s.Image, Default: s.Default, Forced: s.Forced})
	}
	return audio, subs
}

func (c *Catalog) seriesEpisodes(ctx context.Context, profileID, seriesID int64) ([]Item, error) {
	return c.query(ctx, profileID, `WHERE i.kind = 'episode' AND par.parent_id = ? AND `+playableCond+episodeOrder, seriesID)
}

func hasProgress(eps []Item) bool {
	return slices.ContainsFunc(eps, func(e Item) bool { return e.Progress != nil })
}

func unfinished(e Item) bool {
	return e.Progress != nil && e.Progress.inProgress()
}

// inProgress: started and not finished (a finished item's position is at
// its end, see SaveProgress), also when watched before.
func (p *Progress) inProgress() bool {
	return p.PositionS > 0 && p.PositionS < p.DurationS
}

// regularEpisodes leaves out season 0 (specials and unrecognised files),
// unless the series only has season 0. eps is in viewing order.
func regularEpisodes(eps []Item) []Item {
	reg := slices.DeleteFunc(slices.Clone(eps), func(e Item) bool { return e.Season != nil && *e.Season == 0 })
	if len(reg) == 0 {
		return eps
	}
	return reg
}

// latest returns the index of the most recently touched episode, or -1.
func latest(eps []Item) int {
	last := -1
	for i, e := range eps {
		if e.Progress != nil && (last < 0 || e.Progress.updatedAt >= eps[last].Progress.updatedAt) {
			last = i
		}
	}
	return last
}

// nextEpisode picks what to continue watching in a series: the most
// recently touched episode if it is not finished (a special too),
// otherwise the first unwatched episode after the most recently touched
// regular episode. Season 0 is skipped there (see regularEpisodes). nil if
// there is nothing left to watch or there is no progress yet.
func nextEpisode(eps []Item) *Item {
	if i := latest(eps); i < 0 {
		return nil
	} else if unfinished(eps[i]) {
		return &eps[i]
	}
	reg := regularEpisodes(eps)
	from := latest(reg) + 1 // -1 + 1 = 0: only specials touched
	for i := from; i < len(reg); i++ {
		if reg[i].Progress == nil || !reg[i].Progress.Watched {
			return &reg[i]
		}
	}
	return nil
}

// SaveProgress stores a profile's position in a movie or episode. From
// 90 % on, or from a certain credits segment on, the item counts as watched
// (and stays so) and its position goes to the end: finished, it starts
// over. A position before the end is "in progress" (inProgress), also for
// an item watched before, so watching it again resumes where it stopped.
func (c *Catalog) SaveProgress(ctx context.Context, profileID, itemID int64, positionS, durationS float64) error {
	if !finite(positionS) || !finite(durationS) || positionS < 0 || durationS <= 0 {
		return ErrInvalidProgress
	}
	positionS = min(positionS, durationS)
	kind, err := c.allowedKind(ctx, profileID, itemID)
	if err != nil {
		return err
	}
	if kind != "movie" && kind != "episode" {
		return ErrNotPlayable
	}
	watched := 0
	if positionS >= watchedFraction*durationS {
		watched = 1
	} else if c.atCredits(ctx, itemID, positionS, durationS) {
		watched = 1
	}
	if watched == 1 {
		positionS = durationS
	}
	if _, err := c.db.ExecContext(ctx, `INSERT INTO progress(profile_id, item_id, position_s, duration_s, watched, updated_at)
		VALUES(?, ?, ?, ?, ?, ?)
		ON CONFLICT(profile_id, item_id) DO UPDATE SET position_s = excluded.position_s,
			duration_s = excluded.duration_s, watched = MAX(progress.watched, excluded.watched),
			updated_at = excluded.updated_at`,
		profileID, itemID, positionS, durationS, watched, c.now().Unix()); err != nil {
		return fmt.Errorf("store progress: %w", err)
	}
	return nil
}

// creditsMinFraction: credits that start before this fraction of the
// duration are not the end credits (the SDK's CREDITS_MIN_FRACTION, where
// the players put the Next card).
const creditsMinFraction = 0.8

// atCredits: the position is at or past the start of the certain end
// credits of the played file (starting at 80 % of durationS or later).
func (c *Catalog) atCredits(ctx context.Context, itemID int64, positionS, durationS float64) bool {
	if c.segmentSources == nil {
		return false
	}
	f, err := c.PlayableFile(ctx, itemID)
	if err != nil || f.Problem != "" {
		return false
	}
	segs, err := c.playedSegments(ctx, f.ID, f.Info.DurationS)
	if err != nil {
		return false
	}
	for _, s := range segs {
		if s.Kind == segments.KindCredits && s.Auto && s.StartS >= creditsMinFraction*durationS && positionS >= s.StartS {
			return true
		}
	}
	return false
}

// SetWatched marks a movie or episode watched or not for a profile; for a
// season or series it does so for every playable episode the profile may
// see (specials included). Watched keeps a known duration and puts the
// position at its end, so the item leaves continue watching and counts as
// watched for the next-episode pick; not watched deletes the progress
// (not started). A hidden or unknown item is ErrNotFound.
func (c *Catalog) SetWatched(ctx context.Context, profileID, itemID int64, watched bool) error {
	kind, err := c.allowedKind(ctx, profileID, itemID)
	if err != nil {
		return err
	}
	ids := []int64{itemID}
	if kind == "season" || kind == "series" {
		rows, err := c.rd.QueryContext(ctx, `SELECT e.id FROM items e WHERE +e.kind = 'episode' AND (e.parent_id = @iid
			OR e.parent_id IN (SELECT s3.id FROM items s3 WHERE s3.parent_id = @iid AND s3.kind = 'season')) AND `+playableEp,
			sql.Named("pid", profileID), sql.Named("iid", itemID))
		if err != nil {
			return fmt.Errorf("list episodes: %w", err)
		}
		defer rows.Close()
		ids = ids[:0]
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return fmt.Errorf("list episodes: %w", err)
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("list episodes: %w", err)
		}
		rows.Close()
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("mark watched: %w", err)
	}
	defer tx.Rollback()
	now := c.now().Unix()
	for _, id := range ids {
		if watched {
			_, err = tx.ExecContext(ctx, `INSERT INTO progress(profile_id, item_id, position_s, duration_s, watched, updated_at)
				VALUES(?, ?, 0, 0, 1, ?)
				ON CONFLICT(profile_id, item_id) DO UPDATE SET position_s = progress.duration_s,
					watched = 1, updated_at = excluded.updated_at`, profileID, id, now)
		} else {
			_, err = tx.ExecContext(ctx, `DELETE FROM progress WHERE profile_id = ? AND item_id = ?`, profileID, id)
		}
		if err != nil {
			return fmt.Errorf("mark watched: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("mark watched: %w", err)
	}
	return nil
}

// HideFromContinue removes a movie or series from the profile's continue
// watching row until it is played again (progress newer than the removal
// brings it back). An episode or season hides its series. The progress
// itself stays. An unknown or hidden item is ErrNotFound, and so is a kind
// that has no place in the row (a collection). Idempotent.
func (c *Catalog) HideFromContinue(ctx context.Context, profileID, itemID int64) error {
	kind, err := c.allowedKind(ctx, profileID, itemID)
	if err != nil {
		return err
	}
	target := itemID
	switch kind {
	case "movie", "series":
	case "season":
		err = c.rd.QueryRowContext(ctx, `SELECT parent_id FROM items WHERE id = ?`, itemID).Scan(&target)
	case "episode":
		err = c.rd.QueryRowContext(ctx, `SELECT s.parent_id FROM items e JOIN items s ON s.id = e.parent_id
			WHERE e.id = ?`, itemID).Scan(&target)
	default:
		return ErrNotFound
	}
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("look up series: %w", err)
	}
	if _, err := c.db.ExecContext(ctx, `INSERT INTO continue_hidden(profile_id, item_id, hidden_at) VALUES(?, ?, ?)
		ON CONFLICT(profile_id, item_id) DO UPDATE SET hidden_at = excluded.hidden_at`,
		profileID, target, c.now().Unix()); err != nil {
		return fmt.Errorf("hide from continue watching: %w", err)
	}
	return nil
}

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// AddFavorite adds a movie or series to the favourites (idempotent).
func (c *Catalog) AddFavorite(ctx context.Context, profileID, itemID int64) error {
	kind, err := c.allowedKind(ctx, profileID, itemID)
	if err != nil {
		return err
	}
	if kind != "movie" && kind != "series" {
		return ErrNotFavoritable
	}
	if _, err := c.db.ExecContext(ctx, `INSERT INTO favorites(profile_id, item_id, added_at) VALUES(?, ?, ?)
		ON CONFLICT DO NOTHING`, profileID, itemID, c.now().Unix()); err != nil {
		return fmt.Errorf("store favourite: %w", err)
	}
	return nil
}

// allowedKind returns the kind of an item the profile may see; a hidden
// item is ErrNotFound, so a limited profile cannot probe ids.
func (c *Catalog) allowedKind(ctx context.Context, profileID, itemID int64) (string, error) {
	var kind string
	var ok bool
	err := c.rd.QueryRowContext(ctx, `SELECT i.kind, `+ageOK("i")+` FROM items i WHERE i.id = @id`,
		sql.Named("pid", profileID), sql.Named("id", itemID)).Scan(&kind, &ok)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !ok) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("look up item: %w", err)
	}
	return kind, nil
}

// Allowed reports whether the profile's household has the item's library
// and the profile's age limit allows the item (false for an unknown item). For play and subtitles, which address items and
// files directly.
func (c *Catalog) Allowed(ctx context.Context, profileID, itemID int64) (bool, error) {
	_, err := c.allowedKind(ctx, profileID, itemID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// InLibrary reports whether the item is in a library of the profile's
// household (false for an unknown item), apart from any age limit. Play uses
// it to answer "not found" for a hidden library but "age restricted" for a
// title the household has.
func (c *Catalog) InLibrary(ctx context.Context, profileID, itemID int64) (bool, error) {
	var ok bool
	err := c.rd.QueryRowContext(ctx, `SELECT `+libraryOK("i")+` FROM items i WHERE i.id = @id`,
		sql.Named("pid", profileID), sql.Named("id", itemID)).Scan(&ok)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("look up item library: %w", err)
	}
	return ok, nil
}

// RemoveFavorite removes an item from the favourites (idempotent).
func (c *Catalog) RemoveFavorite(ctx context.Context, profileID, itemID int64) error {
	if _, err := c.db.ExecContext(ctx, `DELETE FROM favorites WHERE profile_id = ? AND item_id = ?`, profileID, itemID); err != nil {
		return fmt.Errorf("remove favourite: %w", err)
	}
	return nil
}

// Favorites returns the favourites, most recently added first.
func (c *Catalog) Favorites(ctx context.Context, profileID int64) ([]Item, error) {
	return c.favorites(ctx, profileID, -1)
}

// favorites returns at most limit favourites (all for a negative limit),
// most recently added first.
func (c *Catalog) favorites(ctx context.Context, profileID int64, limit int) ([]Item, error) {
	return c.query(ctx, profileID, `WHERE fav.item_id IS NOT NULL AND `+visibleCond+` ORDER BY fav.added_at DESC, i.id DESC LIMIT ?`, limit)
}

// PlayableFile picks the file to play: the usable file with the widest
// video. If an item only has files with a problem, the first of those is
// returned (with Problem set). A file without readable ffprobe data or
// without video counts as a problem.
func (c *Catalog) PlayableFile(ctx context.Context, itemID int64) (File, error) {
	files, err := c.ItemFiles(ctx, itemID)
	if err != nil {
		return File{}, err
	}
	if f, ok := PickPlayable(files); ok {
		return f, nil
	}
	return File{}, ErrNotFound
}

// PickPlayable is the choice PlayableFile makes, on files that are already
// loaded: the good file with the widest video (the first of equals), else the
// first file with a problem; false when there are no files.
func PickPlayable(files []File) (File, bool) {
	var best, bad *File
	for i := range files {
		f := &files[i]
		switch {
		case f.Problem != "":
			if bad == nil {
				bad = f
			}
		case best == nil || f.Info.Video.Width > best.Info.Video.Width:
			best = f
		}
	}
	switch {
	case best != nil:
		return *best, true
	case bad != nil:
		return *bad, true
	}
	return File{}, false
}

// FileByID returns a file by id (for subtitles).
func (c *Catalog) FileByID(ctx context.Context, id int64) (File, error) {
	f := File{ID: id}
	var pj string
	err := c.rd.QueryRowContext(ctx, `SELECT item_id, path, probe_json, problem FROM files WHERE id = ?`, id).
		Scan(&f.ItemID, &f.Path, &pj, &f.Problem)
	if errors.Is(err, sql.ErrNoRows) {
		return File{}, ErrNotFound
	}
	if err != nil {
		return File{}, fmt.Errorf("look up file: %w", err)
	}
	fillInfo(&f, pj)
	return f, nil
}

func fillInfo(f *File, probeJSON string) {
	if f.Problem != "" {
		return
	}
	info, err := probe.Parse([]byte(probeJSON))
	switch {
	case err != nil:
		f.Problem = "file data unreadable"
	case info.Video.Codec == "":
		f.Problem = "no video stream"
	default:
		f.Info = info
	}
}

// Counts holds how many movies, series and episodes can be played.
type Counts struct {
	Movies   int `json:"movies"`
	Series   int `json:"series"`
	Episodes int `json:"episodes"`
}

// hasGoodFile: item x has at least one usable file.
func hasGoodFile(x string) string {
	return `EXISTS (SELECT 1 FROM files fl WHERE fl.item_id = ` + x + `.id AND ` + goodFile + `)`
}

// countsQuery counts playable movies, series and episodes. A series counts
// when an episode right under it, or under one of its seasons, has a good
// file; both lookups go through items_parent_id, so the cost grows with the
// number of items, not with series times episodes.
var countsQuery = `SELECT
		(SELECT COUNT(*) FROM items i WHERE i.kind = 'movie' AND ` + hasGoodFile("i") + `),
		(SELECT COUNT(*) FROM items i WHERE i.kind = 'series' AND (
			EXISTS (SELECT 1 FROM items e WHERE e.parent_id = i.id AND e.kind = 'episode' AND ` + hasGoodFile("e") + `)
			OR EXISTS (SELECT 1 FROM items z JOIN items e ON e.parent_id = z.id
				WHERE z.parent_id = i.id AND z.kind = 'season' AND e.kind = 'episode' AND ` + hasGoodFile("e") + `))),
		(SELECT COUNT(*) FROM items i WHERE i.kind = 'episode' AND ` + hasGoodFile("i") + `)`

// Counts counts playable movies, series with at least one playable episode
// and playable episodes, for the admin overview: without age limits.
func (c *Catalog) Counts(ctx context.Context) (Counts, error) {
	var n Counts
	err := c.rd.QueryRowContext(ctx, countsQuery).Scan(&n.Movies, &n.Series, &n.Episodes)
	return n, err
}

// ItemFiles returns all files of a movie or episode, ordered by id, with
// Info filled.
func (c *Catalog) ItemFiles(ctx context.Context, itemID int64) ([]File, error) {
	rows, err := c.rd.QueryContext(ctx, `SELECT id, path, size, probe_json, problem FROM files WHERE item_id = ? ORDER BY id`, itemID)
	if err != nil {
		return nil, fmt.Errorf("query files: %w", err)
	}
	defer rows.Close()
	var out []File
	for rows.Next() {
		f := File{ItemID: itemID}
		var pj string
		if err := rows.Scan(&f.ID, &f.Path, &f.Size, &pj, &f.Problem); err != nil {
			return nil, err
		}
		fillInfo(&f, pj)
		out = append(out, f)
	}
	return out, rows.Err()
}

// TrailerFile returns the local trailer of a movie or series (the
// trailers the scanner found): the first by path that plays (no problem,
// readable probe data with a video stream). ID is the trailer's id in the
// trailers table, not a file id. ErrNotFound when the item has none or is
// not a movie or series.
func (c *Catalog) TrailerFile(ctx context.Context, itemID int64) (File, error) {
	rows, err := c.rd.QueryContext(ctx, `SELECT t.id, t.path, t.size, t.probe_json, t.problem FROM trailers t
		JOIN items i ON i.id = t.item_id WHERE t.item_id = ? AND i.kind IN ('movie', 'series') AND t.problem = '' ORDER BY t.path`, itemID)
	if err != nil {
		return File{}, fmt.Errorf("query trailers: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		f := File{ItemID: itemID}
		var pj string
		if err := rows.Scan(&f.ID, &f.Path, &f.Size, &pj, &f.Problem); err != nil {
			return File{}, err
		}
		if fillInfo(&f, pj); f.Problem == "" {
			return f, nil
		}
	}
	if err := rows.Err(); err != nil {
		return File{}, err
	}
	return File{}, ErrNotFound
}

// HasTrailerFile reports whether TrailerFile finds a trailer for the item.
func (c *Catalog) HasTrailerFile(ctx context.Context, itemID int64) (bool, error) {
	_, err := c.TrailerFile(ctx, itemID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// filesOfChunk keeps FilesOf well below SQLite's bound-variable limit.
const filesOfChunk = 500

// FilesOf returns the files of the given items in one query per chunk of ids,
// with Info filled and ordered by id per item. Items without files are absent.
func (c *Catalog) FilesOf(ctx context.Context, ids []int64) (map[int64][]File, error) {
	out := map[int64][]File{}
	for start := 0; start < len(ids); start += filesOfChunk {
		chunk := ids[start:min(start+filesOfChunk, len(ids))]
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := c.rd.QueryContext(ctx, `SELECT id, item_id, path, size, probe_json, problem FROM files
			WHERE item_id IN (?`+strings.Repeat(`,?`, len(chunk)-1)+`) ORDER BY id`, args...)
		if err != nil {
			return nil, fmt.Errorf("query files: %w", err)
		}
		for rows.Next() {
			var f File
			var pj string
			if err := rows.Scan(&f.ID, &f.ItemID, &f.Path, &f.Size, &pj, &f.Problem); err != nil {
				rows.Close()
				return nil, err
			}
			fillInfo(&f, pj)
			out[f.ItemID] = append(out[f.ItemID], f)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
