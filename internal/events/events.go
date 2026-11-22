// Package events keeps the event log behind the "Recent" list of the admin
// overview. An event is data (a kind plus fields), never a sentence: the
// admin UI translates it. Only the newest MaxEvents events are kept.
//
// Kinds and their data:
//
//	items_added         {count, title?}  libraryId; title when the new items are one movie or all of one series
//	unrecognized        {path}           itemId, libraryId; at most MaxUnrecognized per scan,
//	unrecognized        {count}          libraryId; the summary when a scan added more
//	scan_failed         {code}           libraryId
//	device_paired       {name}           deviceId
//	device_removed      {name}           (the device is gone, so deviceId is null)
//	hardware_tested     {kind}
//	certificate_renewed {expiresAt?}
//	certificate_failed  {code}
//	admin_added         {username}
//	admin_removed       {username}
package events

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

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
	KindAdminAdded         = "admin_added"
	KindAdminRemoved       = "admin_removed"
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
	now func() time.Time
}

// New creates a Log; now defaults to time.Now.
func New(db *sql.DB, now func() time.Time) *Log {
	if now == nil {
		now = time.Now
	}
	return &Log{db: db, now: now}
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

// List returns the newest events first; limit is clamped to 1..MaxList.
func (l *Log) List(ctx context.Context, limit int) ([]Event, error) {
	limit = max(1, min(limit, MaxList))
	rows, err := l.db.QueryContext(ctx, `SELECT id, at, kind, item_id, library_id, device_id, data_json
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

// RecordScan writes the events of one scan of libraryID that started at
// start: scan_failed when scanErr is set (nothing when ctx was cancelled:
// the server is stopping), otherwise items_added when files were added and
// an unrecognized event per newly added unrecognised movie or episode (at
// most MaxUnrecognized, then one summary with the total count).
//
// The scanner does not report which items it added, so these are the
// newest res.Added movies and episodes of the library with added_at >=
// start (each added file makes at most one; the cap keeps out items of an
// earlier scan this one waited for).
func (l *Log) RecordScan(ctx context.Context, libraryID int64, start time.Time, res scan.Result, scanErr error) error {
	if scanErr != nil {
		if ctx.Err() != nil || errors.Is(scanErr, context.Canceled) {
			return nil
		}
		return l.Add(ctx, Event{Kind: KindScanFailed, LibraryID: &libraryID,
			Data: map[string]any{"code": "scan_failed"}})
	}
	if res.Added <= 0 {
		return nil
	}
	added, err := l.addedItems(ctx, libraryID, start.Unix(), res.Added)
	if err != nil {
		return err
	}
	data := map[string]any{"count": res.Added}
	if title := addedTitle(added, res.Added); title != "" {
		data["title"] = title
	}
	if err := l.Add(ctx, Event{Kind: KindItemsAdded, LibraryID: &libraryID, Data: data}); err != nil {
		return err
	}
	var unrec []addedItem
	for _, it := range added {
		if it.status == "unrecognized" {
			unrec = append(unrec, it)
		}
	}
	for _, it := range unrec[:min(len(unrec), MaxUnrecognized)] {
		if err := l.Add(ctx, Event{Kind: KindUnrecognized, ItemID: &it.id, LibraryID: &libraryID,
			Data: map[string]any{"path": it.path}}); err != nil {
			return err
		}
	}
	if len(unrec) > MaxUnrecognized {
		return l.Add(ctx, Event{Kind: KindUnrecognized, LibraryID: &libraryID, Data: map[string]any{"count": len(unrec)}})
	}
	return nil
}

// addedItem is a movie or episode added by a scan.
type addedItem struct {
	id                  int64
	kind, title, status string
	path                string // first file
	seriesID            int64  // episodes: their series (0 if none)
	seriesTitle         string
	seriesStatus        string
}

// addedItems returns the newest n movies and episodes of lib with
// added_at >= since, oldest first.
func (l *Log) addedItems(ctx context.Context, lib, since int64, n int) ([]addedItem, error) {
	rows, err := l.db.QueryContext(ctx, `SELECT i.id, i.kind, i.title, i.status,
		COALESCE((SELECT f.path FROM files f WHERE f.item_id = i.id ORDER BY f.id LIMIT 1), ''),
		COALESCE(s.id, 0), COALESCE(s.title, ''), COALESCE(s.status, '')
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
		if err := rows.Scan(&it.id, &it.kind, &it.title, &it.status, &it.path,
			&it.seriesID, &it.seriesTitle, &it.seriesStatus); err != nil {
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
