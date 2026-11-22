// Package catalog bevat de leesvragen over de bibliotheek voor de tv-API
// (startscherm, overzicht, detail, zoeken, favorieten) en het bijhouden
// van voortgang per profiel.
package catalog

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/flowan/yomi-server/internal/probe"
)

var (
	// ErrNotFound: het item (of bestand) bestaat niet.
	ErrNotFound = errors.New("item niet gevonden")
	// ErrNotPlayable: het item is geen film of aflevering.
	ErrNotPlayable = errors.New("dit item kan niet worden afgespeeld")
	// ErrInvalidProgress: positie of duur is ongeldig.
	ErrInvalidProgress = errors.New("ongeldige voortgang")
	// ErrInvalidQuery: ongeldige soort, filter of sortering.
	ErrInvalidQuery = errors.New("ongeldige zoekopdracht")
)

const (
	watchedFraction = 0.9
	rowLimit        = 20
	searchLimit     = 50
	defaultPage     = 60
	maxPage         = 200
)

// Catalog beantwoordt vragen over de bibliotheek.
type Catalog struct {
	db  *sql.DB
	now func() time.Time
	// ImageURL maakt van een afbeeldingssleutel een URL ("" blijft "").
	ImageURL func(key string) string
}

// New maakt een Catalog. now is de klok (time.Now in productie).
func New(db *sql.DB, now func() time.Time) *Catalog {
	if now == nil {
		now = time.Now
	}
	return &Catalog{db: db, now: now, ImageURL: func(k string) string { return "/api/v1/images/" + k }}
}

// Images zijn de afbeeldings-URL's van een item. Afleveringen en seizoenen
// erven logo, achtergrond en poster van de serie als ze er zelf geen hebben.
type Images struct {
	Poster   string `json:"poster"`
	Backdrop string `json:"backdrop"`
	Logo     string `json:"logo"`
	Still    string `json:"still"`
}

// Progress is de voortgang van een profiel bij een film of aflevering.
type Progress struct {
	PositionS float64 `json:"positionS"`
	DurationS float64 `json:"durationS"`
	Watched   bool    `json:"watched"`
	updatedAt int64
}

// Item is een film, serie, seizoen of aflevering zoals de tv die toont.
type Item struct {
	ID           int64     `json:"id"`
	Kind         string    `json:"kind"`
	Title        string    `json:"title"`
	Year         int       `json:"year,omitempty"`
	Overview     string    `json:"overview,omitempty"`
	Season       *int      `json:"season,omitempty"`
	Episode      *int      `json:"episode,omitempty"`
	ParentID     int64     `json:"parentId,omitempty"`
	SeriesID     int64     `json:"seriesId,omitempty"`
	SeriesTitle  string    `json:"seriesTitle,omitempty"`
	AddedAt      int64     `json:"addedAt"`
	Images       Images    `json:"images"`
	Progress     *Progress `json:"progress,omitempty"`
	Favorite     bool      `json:"favorite"`
	SeasonCount  int       `json:"seasonCount,omitempty"`
	EpisodeCount int       `json:"episodeCount,omitempty"`
	WatchedCount int       `json:"watchedCount,omitempty"`
}

// AudioTrack is een audiospoor van het af te spelen bestand.
type AudioTrack struct {
	Index    int    `json:"index"`
	Codec    string `json:"codec"`
	Language string `json:"language,omitempty"`
	Title    string `json:"title,omitempty"`
	Channels int    `json:"channels"`
	Default  bool   `json:"default"`
}

// SubtitleTrack is een ondertitelspoor. Image = beeld-ondertitel (alleen
// inbranden, dus video omzetten).
type SubtitleTrack struct {
	Index    int    `json:"index"`
	Codec    string `json:"codec"`
	Language string `json:"language,omitempty"`
	Title    string `json:"title,omitempty"`
	Image    bool   `json:"image"`
	Default  bool   `json:"default"`
	Forced   bool   `json:"forced"`
}

// Detail is de detailpagina van een item.
type Detail struct {
	Item
	DurationS   float64         `json:"durationS,omitempty"`
	Audio       []AudioTrack    `json:"audio,omitempty"`
	Subtitles   []SubtitleTrack `json:"subtitles,omitempty"`
	Seasons     []Item          `json:"seasons,omitempty"`
	Episodes    []Item          `json:"episodes,omitempty"`
	NextEpisode *Item           `json:"nextEpisode,omitempty"`
}

// Home zijn de rijen van het startscherm.
type Home struct {
	VerderKijken     []Item `json:"verderKijken"`
	RecentToegevoegd []Item `json:"recentToegevoegd"`
}

// ListQuery is een overzichtsvraag. Lege velden krijgen de standaard
// (filter "alle", sortering "recent", limiet 60).
type ListQuery struct {
	Kind   string // "film" of "serie"
	Filter string // "alle" of "nietGezien"
	Genre  string // nog zonder werking: genres worden (nog) niet opgeslagen
	Sort   string // "recent" of "titel"
	Offset int
	Limit  int
}

// ListResult is één pagina van een overzicht.
type ListResult struct {
	Total int    `json:"total"`
	Items []Item `json:"items"`
}

// File is het bestand dat bij afspelen gebruikt wordt.
type File struct {
	ID      int64
	ItemID  int64
	Path    string
	Problem string
	Info    probe.Info
}

// goodFile: een bestand zonder probleem. De scanner zet een probleem bij
// onleesbare ffprobe-uitvoer en bij bestanden zonder videospoor, dus dit
// valt samen met wat PlayableFile als bruikbaar ziet.
const goodFile = `fl.problem = '' AND fl.probe_json != ''`

// playableCond: film of aflevering i met minstens één bruikbaar bestand.
const playableCond = `EXISTS (SELECT 1 FROM files fl WHERE fl.item_id = i.id AND ` + goodFile + `)`

// playableEp: aflevering e met minstens één bruikbaar bestand.
const playableEp = `EXISTS (SELECT 1 FROM files fl WHERE fl.item_id = e.id AND ` + goodFile + `)`

// visibleCond: wat de tv toont: films en afleveringen met een bruikbaar
// bestand, series en seizoenen met minstens één zo'n aflevering.
const visibleCond = `(CASE WHEN i.kind IN ('serie', 'seizoen') THEN EXISTS (SELECT 1 ` + episodesOf + `) ELSE ` + playableCond + ` END)`

// sortAdded: voor een serie telt de nieuwste aflevering.
const sortAdded = `(CASE WHEN i.kind = 'serie' THEN COALESCE((SELECT MAX(e.added_at) FROM items e
	JOIN items s2 ON e.parent_id = s2.id WHERE s2.parent_id = i.id), i.added_at) ELSE i.added_at END)`

// episodesOf: afspeelbare afleveringen van serie of seizoen i.
const episodesOf = `FROM items e WHERE e.kind = 'aflevering' AND (e.parent_id = i.id
	OR e.parent_id IN (SELECT s3.id FROM items s3 WHERE s3.parent_id = i.id AND s3.kind = 'seizoen'))
	AND ` + playableEp

const baseSelect = `SELECT i.id, i.kind, i.title, COALESCE(i.year, 0), i.overview, i.season, i.episode,
	COALESCE(i.parent_id, 0), i.added_at, i.poster, i.backdrop, i.logo, i.still,
	COALESCE(sr.id, 0), COALESCE(sr.title, ''), COALESCE(sr.poster, ''), COALESCE(sr.backdrop, ''), COALESCE(sr.logo, ''),
	p.position_s, p.duration_s, p.watched, COALESCE(p.updated_at, 0), fav.item_id IS NOT NULL,
	CASE WHEN i.kind = 'serie' THEN (SELECT COUNT(*) FROM items c WHERE c.parent_id = i.id AND c.kind = 'seizoen'
		AND EXISTS (SELECT 1 FROM items e WHERE e.parent_id = c.id AND e.kind = 'aflevering' AND ` + playableEp + `)) ELSE 0 END,
	CASE WHEN i.kind IN ('serie', 'seizoen') THEN (SELECT COUNT(*) ` + episodesOf + `) ELSE 0 END,
	CASE WHEN i.kind IN ('serie', 'seizoen') THEN (SELECT COUNT(*) ` + episodesOf + `
		AND EXISTS (SELECT 1 FROM progress pw WHERE pw.item_id = e.id AND pw.profile_id = @pid AND pw.watched = 1)) ELSE 0 END
	FROM items i
	LEFT JOIN items par ON par.id = i.parent_id
	LEFT JOIN items sr ON sr.id = CASE i.kind WHEN 'aflevering' THEN par.parent_id WHEN 'seizoen' THEN i.parent_id END
	LEFT JOIN progress p ON p.item_id = i.id AND p.profile_id = @pid
	LEFT JOIN favorites fav ON fav.item_id = i.id AND fav.profile_id = @pid `

// episodeOrder: speciale afleveringen (seizoen 0) achteraan.
const episodeOrder = ` ORDER BY CASE WHEN i.season = 0 THEN 1 ELSE 0 END, i.season, i.episode, i.id`

func (c *Catalog) query(ctx context.Context, profileID int64, rest string, args ...any) ([]Item, error) {
	args = append([]any{sql.Named("pid", profileID)}, args...)
	rows, err := c.db.QueryContext(ctx, baseSelect+rest, args...)
	if err != nil {
		return nil, fmt.Errorf("items opvragen: %w", err)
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
		if err := rows.Scan(&it.ID, &it.Kind, &it.Title, &it.Year, &it.Overview, &season, &episode,
			&it.ParentID, &it.AddedAt, &poster, &backdrop, &logo, &still,
			&it.SeriesID, &it.SeriesTitle, &srPoster, &srBackdrop, &srLogo,
			&pos, &dur, &watched, &updated, &it.Favorite,
			&it.SeasonCount, &it.EpisodeCount, &it.WatchedCount); err != nil {
			return nil, fmt.Errorf("item lezen: %w", err)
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

// Home geeft de rijen van het startscherm: verder kijken en recent
// toegevoegd (films en series).
//
// Verder kijken: films met voortgang die nog niet gezien zijn, en per serie
// één aflevering: de laatst aangeraakte als die nog niet af is, anders de
// eerstvolgende niet-geziene (zie nextEpisode); is er geen meer, dan staat
// de serie er niet in. Volgorde: laatst bijgewerkte voortgang eerst.
func (c *Catalog) Home(ctx context.Context, profileID int64) (Home, error) {
	var h Home
	var err error
	if h.VerderKijken, err = c.continueWatching(ctx, profileID); err != nil {
		return Home{}, err
	}
	h.RecentToegevoegd, err = c.query(ctx, profileID,
		`WHERE i.kind IN ('film', 'serie') AND `+visibleCond+` ORDER BY `+sortAdded+` DESC, i.id DESC LIMIT ?`, rowLimit)
	if err != nil {
		return Home{}, err
	}
	return h, nil
}

// List geeft een pagina van het overzicht van films of series.
func (c *Catalog) List(ctx context.Context, profileID int64, q ListQuery) (ListResult, error) {
	if q.Kind != "film" && q.Kind != "serie" {
		return ListResult{}, ErrInvalidQuery
	}
	where := `WHERE i.kind = ? AND ` + visibleCond
	switch q.Filter {
	case "", "alle":
	case "nietGezien":
		if q.Kind == "film" {
			where += ` AND COALESCE(p.watched, 0) = 0`
		} else {
			where += ` AND EXISTS (SELECT 1 ` + episodesOf + ` AND NOT EXISTS (SELECT 1 FROM progress pw
				WHERE pw.item_id = e.id AND pw.profile_id = @pid AND pw.watched = 1))`
		}
	default:
		return ListResult{}, ErrInvalidQuery
	}
	var order string
	switch q.Sort {
	case "", "recent":
		order = ` ORDER BY ` + sortAdded + ` DESC, i.id DESC`
	case "titel":
		order = ` ORDER BY i.sort_title, i.id`
	default:
		return ListResult{}, ErrInvalidQuery
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	if q.Limit <= 0 {
		q.Limit = defaultPage
	}
	q.Limit = min(q.Limit, maxPage)

	var res ListResult
	if err := c.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM items i
		LEFT JOIN progress p ON p.item_id = i.id AND p.profile_id = @pid `+where,
		sql.Named("pid", profileID), q.Kind).Scan(&res.Total); err != nil {
		return ListResult{}, fmt.Errorf("items tellen: %w", err)
	}
	items, err := c.query(ctx, profileID, where+order+` LIMIT ? OFFSET ?`, q.Kind, q.Limit, q.Offset)
	if err != nil {
		return ListResult{}, err
	}
	res.Items = items
	return res, nil
}

// Search zoekt films en series op titel (hoofdletterongevoelig, letterlijk).
func (c *Catalog) Search(ctx context.Context, profileID int64, q string) ([]Item, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return []Item{}, nil
	}
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	like := "%" + r.Replace(strings.ToLower(q)) + "%"
	return c.query(ctx, profileID,
		`WHERE i.kind IN ('film', 'serie') AND `+visibleCond+`
		 AND (lower(i.title) LIKE ? ESCAPE '\' OR i.sort_title LIKE ? ESCAPE '\')
		 ORDER BY i.sort_title, i.id LIMIT ?`, like, like, searchLimit)
}

// Detail geeft de detailpagina van een item: een film of aflevering met
// sporen (van het bestand dat afgespeeld wordt), een serie met seizoenen en
// de volgende aflevering, een seizoen met afleveringen.
func (c *Catalog) Detail(ctx context.Context, profileID, id int64) (Detail, error) {
	items, err := c.query(ctx, profileID, `WHERE i.id = ?`, id)
	if err != nil {
		return Detail{}, err
	}
	if len(items) == 0 {
		return Detail{}, ErrNotFound
	}
	d := Detail{Item: items[0]}
	switch d.Kind {
	case "film", "aflevering":
		f, err := c.PlayableFile(ctx, id)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return Detail{}, err
		}
		if err == nil && f.Problem == "" {
			d.DurationS = f.Info.DurationS
			d.Audio, d.Subtitles = tracks(f.Info)
		}
		if d.Kind == "aflevering" {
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
	case "serie":
		if d.Seasons, err = c.query(ctx, profileID, `WHERE i.parent_id = ? AND i.kind = 'seizoen' AND `+visibleCond+episodeOrder, id); err != nil {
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
	case "seizoen":
		if d.Episodes, err = c.query(ctx, profileID,
			`WHERE i.parent_id = ? AND i.kind = 'aflevering' AND `+playableCond+episodeOrder, id); err != nil {
			return Detail{}, err
		}
	}
	return d, nil
}

func (c *Catalog) continueWatching(ctx context.Context, profileID int64) ([]Item, error) {
	type entry struct {
		ts   int64
		item Item
	}
	var entries []entry
	films, err := c.query(ctx, profileID,
		`WHERE i.kind = 'film' AND p.position_s > 0 AND p.watched = 0 AND `+playableCond+`
		 ORDER BY p.updated_at DESC, i.id DESC LIMIT ?`, rowLimit)
	if err != nil {
		return nil, err
	}
	for _, f := range films {
		entries = append(entries, entry{f.Progress.updatedAt, f})
	}
	rows, err := c.db.QueryContext(ctx, `SELECT s.parent_id, MAX(p.updated_at) FROM progress p
		JOIN items e ON e.id = p.item_id AND e.kind = 'aflevering'
		JOIN items s ON s.id = e.parent_id
		WHERE p.profile_id = ? AND s.parent_id IS NOT NULL
		GROUP BY s.parent_id ORDER BY 2 DESC LIMIT ?`, profileID, rowLimit)
	if err != nil {
		return nil, fmt.Errorf("series met voortgang: %w", err)
	}
	type serieTS struct{ id, ts int64 }
	var series []serieTS
	for rows.Next() {
		var st serieTS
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

func tracks(info probe.Info) ([]AudioTrack, []SubtitleTrack) {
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
	return c.query(ctx, profileID, `WHERE i.kind = 'aflevering' AND par.parent_id = ? AND `+playableCond+episodeOrder, seriesID)
}

func hasProgress(eps []Item) bool {
	return slices.ContainsFunc(eps, func(e Item) bool { return e.Progress != nil })
}

func unfinished(e Item) bool {
	return e.Progress != nil && !e.Progress.Watched && e.Progress.PositionS > 0
}

// regularEpisodes laat seizoen 0 (specials en onherkende bestanden) weg,
// tenzij de serie alleen seizoen 0 heeft. eps staat in kijkvolgorde.
func regularEpisodes(eps []Item) []Item {
	reg := slices.DeleteFunc(slices.Clone(eps), func(e Item) bool { return e.Season != nil && *e.Season == 0 })
	if len(reg) == 0 {
		return eps
	}
	return reg
}

// latest geeft de index van de laatst aangeraakte aflevering, of -1.
func latest(eps []Item) int {
	last := -1
	for i, e := range eps {
		if e.Progress != nil && (last < 0 || e.Progress.updatedAt >= eps[last].Progress.updatedAt) {
			last = i
		}
	}
	return last
}

// nextEpisode kiest wat je bij een serie verder kijkt: de laatst
// aangeraakte aflevering als die nog niet af is (ook een special), anders
// de eerste niet-geziene aflevering na de laatst aangeraakte gewone
// aflevering. Seizoen 0 wordt daarbij overgeslagen (zie regularEpisodes).
// nil als er niets meer te kijken is of er nog geen voortgang is.
func nextEpisode(eps []Item) *Item {
	if i := latest(eps); i < 0 {
		return nil
	} else if unfinished(eps[i]) {
		return &eps[i]
	}
	reg := regularEpisodes(eps)
	from := latest(reg) + 1 // -1 + 1 = 0: alleen specials aangeraakt
	for i := from; i < len(reg); i++ {
		if reg[i].Progress == nil || !reg[i].Progress.Watched {
			return &reg[i]
		}
	}
	return nil
}

// SaveProgress bewaart de positie van een profiel bij een film of
// aflevering. Vanaf 90 % geldt het item als gezien (en blijft dat).
func (c *Catalog) SaveProgress(ctx context.Context, profileID, itemID int64, positionS, durationS float64) error {
	if !finite(positionS) || !finite(durationS) || positionS < 0 || durationS <= 0 {
		return ErrInvalidProgress
	}
	positionS = min(positionS, durationS)
	var kind string
	err := c.db.QueryRowContext(ctx, `SELECT kind FROM items WHERE id = ?`, itemID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("item opzoeken: %w", err)
	}
	if kind != "film" && kind != "aflevering" {
		return ErrNotPlayable
	}
	watched := 0
	if positionS >= watchedFraction*durationS {
		watched = 1
	}
	if _, err := c.db.ExecContext(ctx, `INSERT INTO progress(profile_id, item_id, position_s, duration_s, watched, updated_at)
		VALUES(?, ?, ?, ?, ?, ?)
		ON CONFLICT(profile_id, item_id) DO UPDATE SET position_s = excluded.position_s,
			duration_s = excluded.duration_s, watched = MAX(progress.watched, excluded.watched),
			updated_at = excluded.updated_at`,
		profileID, itemID, positionS, durationS, watched, c.now().Unix()); err != nil {
		return fmt.Errorf("voortgang opslaan: %w", err)
	}
	return nil
}

func finite(f float64) bool { return !math.IsNaN(f) && !math.IsInf(f, 0) }

// AddFavorite voegt een film of serie toe aan de favorieten (idempotent).
func (c *Catalog) AddFavorite(ctx context.Context, profileID, itemID int64) error {
	var kind string
	err := c.db.QueryRowContext(ctx, `SELECT kind FROM items WHERE id = ?`, itemID).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("item opzoeken: %w", err)
	}
	if kind != "film" && kind != "serie" {
		return ErrInvalidQuery
	}
	if _, err := c.db.ExecContext(ctx, `INSERT INTO favorites(profile_id, item_id, added_at) VALUES(?, ?, ?)
		ON CONFLICT DO NOTHING`, profileID, itemID, c.now().Unix()); err != nil {
		return fmt.Errorf("favoriet opslaan: %w", err)
	}
	return nil
}

// RemoveFavorite haalt een item uit de favorieten (idempotent).
func (c *Catalog) RemoveFavorite(ctx context.Context, profileID, itemID int64) error {
	if _, err := c.db.ExecContext(ctx, `DELETE FROM favorites WHERE profile_id = ? AND item_id = ?`, profileID, itemID); err != nil {
		return fmt.Errorf("favoriet verwijderen: %w", err)
	}
	return nil
}

// Favorites geeft de favorieten, laatst toegevoegd eerst.
func (c *Catalog) Favorites(ctx context.Context, profileID int64) ([]Item, error) {
	return c.query(ctx, profileID, `WHERE fav.item_id IS NOT NULL AND `+visibleCond+` ORDER BY fav.added_at DESC, i.id DESC`)
}

// PlayableFile kiest het bestand om af te spelen: het bruikbare bestand
// met de breedste video. Heeft een item alleen bestanden met een probleem,
// dan komt het eerste daarvan terug (met Problem gevuld). Een bestand
// zonder leesbare ffprobe-gegevens of zonder video telt als probleem.
func (c *Catalog) PlayableFile(ctx context.Context, itemID int64) (File, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT id, path, probe_json, problem FROM files WHERE item_id = ? ORDER BY id`, itemID)
	if err != nil {
		return File{}, fmt.Errorf("bestanden opvragen: %w", err)
	}
	defer rows.Close()
	var best, bad *File
	for rows.Next() {
		f := File{ItemID: itemID}
		var pj string
		if err := rows.Scan(&f.ID, &f.Path, &pj, &f.Problem); err != nil {
			return File{}, err
		}
		fillInfo(&f, pj)
		if f.Problem != "" {
			if bad == nil {
				bad = &f
			}
			continue
		}
		if best == nil || f.Info.Video.Width > best.Info.Video.Width {
			best = &f
		}
	}
	if err := rows.Err(); err != nil {
		return File{}, err
	}
	switch {
	case best != nil:
		return *best, nil
	case bad != nil:
		return *bad, nil
	}
	return File{}, ErrNotFound
}

// FileByID geeft een bestand op id (voor ondertitels).
func (c *Catalog) FileByID(ctx context.Context, id int64) (File, error) {
	f := File{ID: id}
	var pj string
	err := c.db.QueryRowContext(ctx, `SELECT item_id, path, probe_json, problem FROM files WHERE id = ?`, id).
		Scan(&f.ItemID, &f.Path, &pj, &f.Problem)
	if errors.Is(err, sql.ErrNoRows) {
		return File{}, ErrNotFound
	}
	if err != nil {
		return File{}, fmt.Errorf("bestand opzoeken: %w", err)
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
		f.Problem = "bestandsgegevens onleesbaar"
	case info.Video.Codec == "":
		f.Problem = "geen videospoor"
	default:
		f.Info = info
	}
}
