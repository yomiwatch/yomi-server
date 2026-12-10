package trackpref

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/yomiwatch/yomi-server/internal/catalog"
)

// Sources of a Pref.
const (
	SourceTitle   = "title"   // a per-title choice
	SourceProfile = "profile" // the profile's defaults
)

// Store keeps the per-title track choices (table track_choices).
type Store struct {
	DB  *sql.DB          // the writer
	RD  *sql.DB          // reads; nil: DB
	Now func() time.Time // nil: time.Now
}

func (s Store) rd() *sql.DB {
	if s.RD != nil {
		return s.RD
	}
	return s.DB
}

func (s Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// TitleOf returns the title a choice for item is stored under: the item
// itself for a movie or series, the series for a season or episode (whose
// parent is a season, or the series when it has no season). An unknown
// item is catalog.ErrNotFound.
func (s Store) TitleOf(ctx context.Context, itemID int64) (int64, error) {
	var id int64
	err := s.rd().QueryRowContext(ctx, `SELECT CASE i.kind
		WHEN 'season' THEN i.parent_id
		WHEN 'episode' THEN COALESCE((SELECT p.parent_id FROM items p WHERE p.id = i.parent_id AND p.kind = 'season'), i.parent_id)
		ELSE i.id END
		FROM items i WHERE i.id = ?`, itemID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, catalog.ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("look up title: %w", err)
	}
	return id, nil
}

// Pref returns what to play for item: the profile's choice for its title
// (source "title"), else the profile's defaults (source "profile"), with
// the title's original language.
func (s Store) Pref(ctx context.Context, profileID, itemID int64) (Pref, string, error) {
	title, err := s.TitleOf(ctx, itemID)
	if err != nil {
		return Pref{}, "", err
	}
	var original string
	if err := s.rd().QueryRowContext(ctx, `SELECT original_language FROM items WHERE id = ?`, title).Scan(&original); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Pref{}, "", fmt.Errorf("read original language: %w", err)
	}
	p, source, err := s.pref(ctx, profileID, title)
	p.Original = original
	return p, source, err
}

// pref is Pref without the original language, for title.
func (s Store) pref(ctx context.Context, profileID, title int64) (Pref, string, error) {
	var audio, sub string
	err := s.rd().QueryRowContext(ctx, `SELECT audio_language, subtitle_language FROM track_choices
		WHERE profile_id = ? AND title_id = ?`, profileID, title).Scan(&audio, &sub)
	switch {
	case err == nil:
		mode := "always"
		if sub == "" {
			mode = "off"
		}
		return Pref{AudioLanguage: audio, SubtitleMode: mode, SubtitleLanguage: sub}, SourceTitle, nil
	case !errors.Is(err, sql.ErrNoRows):
		return Pref{}, "", fmt.Errorf("read track choice: %w", err)
	}
	var p Pref
	err = s.rd().QueryRowContext(ctx, `SELECT audio_language, subtitle_mode, subtitle_language FROM profiles WHERE id = ?`,
		profileID).Scan(&p.AudioLanguage, &p.SubtitleMode, &p.SubtitleLanguage)
	if errors.Is(err, sql.ErrNoRows) {
		// An unknown profile plays as today: original audio, no subtitles.
		return Pref{SubtitleMode: "off"}, SourceProfile, nil
	}
	if err != nil {
		return Pref{}, "", fmt.Errorf("read profile languages: %w", err)
	}
	return p, SourceProfile, nil
}

// SetChoice stores the profile's audio and subtitle language for item's
// title ("" = original audio, "" subtitles = none). The caller validates
// the codes and the profile's access to the item.
func (s Store) SetChoice(ctx context.Context, profileID, itemID int64, audio, subtitle string) error {
	title, err := s.TitleOf(ctx, itemID)
	if err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO track_choices(profile_id, title_id, audio_language, subtitle_language, updated_at)
		VALUES(?, ?, ?, ?, ?)
		ON CONFLICT(profile_id, title_id) DO UPDATE SET audio_language = excluded.audio_language,
			subtitle_language = excluded.subtitle_language, updated_at = excluded.updated_at`,
		profileID, title, audio, subtitle, s.now().Unix()); err != nil {
		return fmt.Errorf("store track choice: %w", err)
	}
	return nil
}

// ClearChoice removes the profile's choice for item's title (idempotent),
// so the profile's defaults apply again.
func (s Store) ClearChoice(ctx context.Context, profileID, itemID int64) error {
	title, err := s.TitleOf(ctx, itemID)
	if err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM track_choices WHERE profile_id = ? AND title_id = ?`, profileID, title); err != nil {
		return fmt.Errorf("remove track choice: %w", err)
	}
	return nil
}
