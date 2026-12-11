// Package events keeps the event log behind the "Recent" list of the admin
// overview. An event is data (a kind plus fields), never a sentence: the
// admin UI translates it. Only the newest MaxEvents events are kept.
//
// Kinds and their data:
//
//	items_added         {count, title?}  libraryId; title when the new items are one movie or all of one series
//	unrecognized        {path, reason}   itemId, libraryId; reason "name" or "no_match"; at most
//	                                     MaxUnrecognized per scan (written after TMDB enrichment),
//	unrecognized        {count}          libraryId; the summary when a scan added more
//	scan_failed         {code}           libraryId
//	device_paired       {name}           deviceId
//	device_removed      {name}           (the device is gone, so deviceId is null)
//	hardware_tested     {kind}
//	certificate_renewed {expiresAt?}
//	certificate_failed  {code}
//	admin_granted       {username, byUser} a user became server administrator
//	admin_revoked       {username, byUser}
//	user_added          {username, household} a user accepted an invitation
//	user_removed        {username}
//	invitation_created  {label, household} household is the name of the new household when the invitation makes one
//	pin_locked          {profile, device} deviceId; repeated wrong PINs locked a profile on a device
//	versions_merged     {title, versions, merged} itemId, libraryId; movies with the same TMDB match became one movie with versions;
//	                                     merged lists each merged-away movie as {itemId, fileIds} (its old id, the files that moved)
//	subtitles_run       {found, notFound, checked, corrected, outOfSync, stopped?, skipped?} a subtitle run that did something;
//	                                     stopped: quota, unavailable, unauthorized, storage or time when it ended early;
//	                                     skipped: [{provider, name, reason}] providers left out for the rest of the run
//	                                     (reason quota, unavailable or unauthorized), also when the run went on
//	segments_run        {found, notFound, stopped?} segment lookups since the last such event, written when the
//	                                     backlog is done or TheIntroDB stopped, and only when something was found or it
//	                                     stopped; stopped: daily_limit or unauthorized (TheIntroDB is not asked for a while)
package events

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/yomiwatch/yomi-server/internal/library"
	"github.com/yomiwatch/yomi-server/internal/scan"
)

// Event kinds.
const (
	KindItemsAdded         = "items_added"
	KindUnrecognized       = "unrecognized"
	KindScanFailed         = "scan_failed"
	KindDevicePaired       = "device_paired"
	KindDeviceRemoved      = "device_removed"
	KindHardwareTested     = "hardware_tested"
	KindCertificateRenewed = "certificate_renewed"
	KindCertificateFailed  = "certificate_failed"
	KindAdminGranted       = "admin_granted"
	KindAdminRevoked       = "admin_revoked"
	KindPINLocked          = "pin_locked"
	KindUserAdded          = "user_added"
	KindUserRemoved        = "user_removed"
	KindInvitationCreated  = "invitation_created"
	KindVersionsMerged     = "versions_merged"
	KindSubtitlesRun       = "subtitles_run"
	KindSegmentsRun        = "segments_run"
)

const (
	// MaxEvents is how many events are kept.
	MaxEvents = 500
	// MaxList is the highest limit of List.
	MaxList = 200
	// MaxUnrecognized is how many unrecognized events one scan writes
	// before a summary.
	MaxUnrecognized = 5
)

// Event is one entry of the log.
type Event struct {
	ID        int64          `json:"id"`
	At        time.Time      `json:"at"`
	Kind      string         `json:"kind"`
	ItemID    *int64         `json:"itemId"`
	LibraryID *int64         `json:"libraryId"`
	DeviceID  *int64         `json:"deviceId"`
	Data      map[string]any `json:"data"`
}

// Log reads and writes the events table.
type Log struct {
	db  *sql.DB
	rd  *sql.DB // reads; db unless SetReader
	now func() time.Time
}

// SetReader makes the log read through r (read-only connections, see
// db.OpenReader), so its reads do not wait behind the single writer
// connection. nil keeps reading through the writer.
func (l *Log) SetReader(r *sql.DB) {
	if r != nil {
		l.rd = r
	}
}

// New creates a Log; now defaults to time.Now.
func New(db *sql.DB, now func() time.Time) *Log {
	if now == nil {
		now = time.Now
	}
	return &Log{db: db, rd: db, now: now}
}

// Add stores e (At defaults to now; ID is ignored) and drops everything
// but the newest MaxEvents events, in one transaction.
func (l *Log) Add(ctx context.Context, e Event) error {
	if e.At.IsZero() {
		e.At = l.now()
	}
	if e.Data == nil {
		e.Data = map[string]any{}
	}
	data, err := json.Marshal(e.Data)
	if err != nil {
		return fmt.Errorf("event data: %w", err)
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO events(at, kind, item_id, library_id, device_id, data_json)
		VALUES(?, ?, ?, ?, ?, ?)`, e.At.Unix(), e.Kind, e.ItemID, e.LibraryID, e.DeviceID, string(data)); err != nil {
		return fmt.Errorf("store event: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM events WHERE id NOT IN
		(SELECT id FROM events ORDER BY id DESC LIMIT ?)`, MaxEvents); err != nil {
		return fmt.Errorf("prune events: %w", err)
	}
	return tx.Commit()
}

// RecordVersionsMerged writes a versions_merged event for the movie that
// took over the files of others (m).
func (l *Log) RecordVersionsMerged(ctx context.Context, m library.Merged) error {
	from := make([]map[string]any, 0, len(m.From))
	for _, f := range m.From {
		from = append(from, map[string]any{"itemId": f.ItemID, "fileIds": f.FileIDs})
	}
	return l.Add(ctx, Event{Kind: KindVersionsMerged, ItemID: &m.ItemID, LibraryID: &m.LibraryID,
		Data: map[string]any{"title": m.Title, "versions": m.Versions, "merged": from}})
}

// List returns the newest events first; limit is clamped to 1..MaxList.
func (l *Log) List(ctx context.Context, limit int) ([]Event, error) {
	limit = max(1, min(limit, MaxList))
	rows, err := l.rd.QueryContext(ctx, `SELECT id, at, kind, item_id, library_id, device_id, data_json
		FROM events ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		var at int64
		var item, lib, dev sql.NullInt64
		var data string
		if err := rows.Scan(&e.ID, &at, &e.Kind, &item, &lib, &dev, &data); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0).UTC()
		e.ItemID, e.LibraryID, e.DeviceID = ptr(item), ptr(lib), ptr(dev)
		if err := json.Unmarshal([]byte(data), &e.Data); err != nil || e.Data == nil {
			e.Data = map[string]any{}
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func ptr(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	v := n.Int64
	return &v
}

// ScanFollowUp is what RecordScan remembers of a scan for
// RecordUnrecognized.
type ScanFollowUp struct {
	libraryID int64
	items     []int64        // added movies and episodes and the new series of added episodes
	byName    map[int64]bool // already unrecognized right after the scan: the name was not understood
}

// RecordScan writes the events of one scan of libraryID that started at
// start: scan_failed when scanErr is set (nothing when ctx was cancelled:
// the server is stopping), otherwise items_added when files were added.
// Call RecordUnrecognized with the result after TMDB enrichment; the result
// is nil when there is nothing to follow up.
//
// The scanner does not report which items it added, so these are the
// newest res.Added movies and episodes of the library with added_at >=
// start (each added file makes at most one; the cap keeps out items of an
// earlier scan this one waited for), plus the series those episodes
// created.
func (l *Log) RecordScan(ctx context.Context, libraryID int64, start time.Time, res scan.Result, scanErr error) (*ScanFollowUp, error) {
	if scanErr != nil {
		if ctx.Err() != nil || errors.Is(scanErr, context.Canceled) {
			return nil, nil
		}
		return nil, l.Add(ctx, Event{Kind: KindScanFailed, LibraryID: &libraryID,
			Data: map[string]any{"code": "scan_failed"}})
	}
	if res.Added <= 0 {
		return nil, nil
	}
	since := start.Unix()
	added, err := l.addedItems(ctx, libraryID, since, res.Added)
	if err != nil {
		return nil, err
	}
	data := map[string]any{"count": res.Added}
	if title := addedTitle(added, res.Added); title != "" {
		data["title"] = title
	}
	if err := l.Add(ctx, Event{Kind: KindItemsAdded, LibraryID: &libraryID, Data: data}); err != nil {
		return nil, err
	}
	f := &ScanFollowUp{libraryID: libraryID, byName: map[int64]bool{}}
	seen := map[int64]bool{}
	for _, it := range added {
		// A series this scan created and that is still recognised may get
		// no TMDB match. (An unrecognised one is the placeholder for
		// unparseable names; its episodes are reported instead.)
		if it.seriesID != 0 && it.seriesAddedAt >= since && it.seriesStatus != "unrecognized" && !seen[it.seriesID] {
			seen[it.seriesID] = true
			f.items = append(f.items, it.seriesID)
		}
		f.items = append(f.items, it.id)
		if it.status == "unrecognized" {
			f.byName[it.id] = true
		}
	}
	return f, nil
}

// RecordUnrecognized writes, after TMDB enrichment, an unrecognized event
// {path, reason} for each item of the scan f that is now 'unrecognized':
// reason "name" when it already was right after the scan (the scanner
// could not parse the file name), "no_match" when the enrichment marked it
// (TMDB found nothing). At most MaxUnrecognized, then one summary with the
// total count. path is the item's first file (of a series: of its
// episodes). f may be nil.
func (l *Log) RecordUnrecognized(ctx context.Context, f *ScanFollowUp) error {
	if f == nil || len(f.items) == 0 {
		return nil
	}
	ids, err := json.Marshal(f.items)
	if err != nil {
		return err
	}
	rows, err := l.db.QueryContext(ctx, `SELECT i.id, COALESCE(CASE i.kind
			WHEN 'series' THEN (SELECT fl.path FROM files fl JOIN items ep ON ep.id = fl.item_id
				JOIN items z ON z.id = ep.parent_id WHERE z.parent_id = i.id ORDER BY fl.id LIMIT 1)
			ELSE (SELECT fl.path FROM files fl WHERE fl.item_id = i.id ORDER BY fl.id LIMIT 1)
		END, '')
		FROM items i WHERE i.status = 'unrecognized' AND i.id IN (SELECT value FROM json_each(?))`, string(ids))
	if err != nil {
		return fmt.Errorf("read unrecognized items: %w", err)
	}
	paths := map[int64]string{}
	for rows.Next() {
		var id int64
		var path string
		if err := rows.Scan(&id, &path); err != nil {
			rows.Close()
			return err
		}
		paths[id] = path
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	n := 0
	for _, id := range f.items {
		path, ok := paths[id]
		if !ok {
			continue
		}
		n++
		if n > MaxUnrecognized {
			continue
		}
		reason := "no_match"
		if f.byName[id] {
			reason = "name"
		}
		if err := l.Add(ctx, Event{Kind: KindUnrecognized, ItemID: &id, LibraryID: &f.libraryID,
			Data: map[string]any{"path": path, "reason": reason}}); err != nil {
			return err
		}
	}
	if n > MaxUnrecognized {
		return l.Add(ctx, Event{Kind: KindUnrecognized, LibraryID: &f.libraryID, Data: map[string]any{"count": n}})
	}
	return nil
}

// addedItem is a movie or episode added by a scan.
type addedItem struct {
	id                  int64
	kind, title, status string
	seriesID            int64 // episodes: their series (0 if none)
	seriesTitle         string
	seriesStatus        string
	seriesAddedAt       int64
}

// addedItems returns the newest n movies and episodes of lib with
// added_at >= since, oldest first.
func (l *Log) addedItems(ctx context.Context, lib, since int64, n int) ([]addedItem, error) {
	rows, err := l.db.QueryContext(ctx, `SELECT i.id, i.kind, i.title, i.status,
		COALESCE(s.id, 0), COALESCE(s.title, ''), COALESCE(s.status, ''), COALESCE(s.added_at, 0)
		FROM items i
		LEFT JOIN items z ON i.kind = 'episode' AND z.id = i.parent_id
		LEFT JOIN items s ON s.id = z.parent_id
		WHERE i.library_id = ? AND i.added_at >= ? AND i.kind IN ('movie', 'episode')
		ORDER BY i.id DESC LIMIT ?`, lib, since, n)
	if err != nil {
		return nil, fmt.Errorf("read added items: %w", err)
	}
	defer rows.Close()
	var out []addedItem
	for rows.Next() {
		var it addedItem
		if err := rows.Scan(&it.id, &it.kind, &it.title, &it.status,
			&it.seriesID, &it.seriesTitle, &it.seriesStatus, &it.seriesAddedAt); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.Reverse(out)
	return out, nil
}

// addedTitle is the title for items_added: the movie when count is 1 and
// that is a movie, the series when all added items are episodes of one
// recognised series, otherwise "".
func addedTitle(added []addedItem, count int) string {
	if len(added) == 0 {
		return ""
	}
	if count == 1 && len(added) == 1 && added[0].kind == "movie" {
		return added[0].title
	}
	first := added[0]
	for _, it := range added {
		if it.kind != "episode" || it.seriesID == 0 || it.seriesID != first.seriesID || it.seriesStatus == "unrecognized" {
			return ""
		}
	}
	return first.seriesTitle
}
