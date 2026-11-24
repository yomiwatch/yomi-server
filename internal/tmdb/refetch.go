package tmdb

import (
	"context"
	"fmt"
	"strings"
)

// maxRefetchFailed caps the failed items a re-fetch remembers. A pass that
// reaches it stops (with the resume point at the last failed item), so a
// TMDB outage does not run through the whole library for nothing.
var maxRefetchFailed = 100

// refetchPageSize is how many matched items a re-fetch reads at a time; it
// saves its resume point after each page.
const refetchPageSize = 50

// refetchProgress is the progress of RefetchRatings or RefetchMetadata
// (under Matcher.progMu). gen counts runs: only the newest updates it.
type refetchProgress struct {
	done, total int
	running     bool
	gen         int
}

// refetch runs one pass over the matched movies and series for
// RefetchRatings and RefetchMetadata: first the items of retry (failed
// in an earlier pass), then those with an id above after, in order of id.
// process handles one item; the Matcher's lock is held per item, so a
// manual match or an enrichment waits for one item at most. process
// reports a lookup that failed without an answer as transient; its item
// goes into the failed list (at most maxRefetchFailed: then the pass
// stops). After the retries and after each page save is called with the
// resume point and the failed items. An error from process stops the
// pass. Returns how many items were done; incomplete when items failed.
func (m *Matcher) refetch(ctx context.Context, after int64, retry []int64, save func(after int64, failed []int64) error,
	prog *refetchProgress, process func(ctx context.Context, it unrated) (transient bool, err error), incomplete error) (int, error) {
	defer m.imagesChanged()
	if !m.c.HasKey() {
		return 0, ErrNoKey
	}
	retryItems, err := m.matchedByID(ctx, retry)
	if err != nil {
		return 0, err
	}
	var total int
	if err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM items
		WHERE kind IN ('movie', 'series') AND tmdb_id IS NOT NULL AND id > ?`, after).Scan(&total); err != nil {
		return 0, fmt.Errorf("count matched items: %w", err)
	}
	var gen int
	m.setProgress(func() {
		prog.gen++
		gen = prog.gen
		prog.done, prog.total, prog.running = 0, total+len(retryItems), true
	})
	// A run that ends after a newer one started leaves its progress alone.
	defer m.setProgress(func() {
		if prog.gen == gen {
			prog.running = false
		}
	})

	done := 0
	var failed []int64
	// one handles an item; full is true once the failed list is full.
	one := func(it unrated) (full bool, err error) {
		m.mu.Lock()
		transient, err := process(ctx, it)
		m.mu.Unlock()
		if err != nil {
			return false, err
		}
		if transient {
			failed = append(failed, it.id)
		}
		done++
		m.setProgress(func() {
			if prog.gen == gen {
				prog.done++
			}
		})
		return len(failed) >= maxRefetchFailed, nil
	}
	finish := func(at int64) (int, error) {
		if err := save(at, failed); err != nil {
			return done, fmt.Errorf("save the resume point: %w", err)
		}
		if len(failed) > 0 {
			return done, incomplete
		}
		return done, nil
	}

	for _, it := range retryItems {
		full, err := one(it)
		if err != nil {
			return done, err
		}
		if full {
			return finish(after)
		}
	}
	if len(retry) > 0 {
		if err := save(after, failed); err != nil {
			return done, fmt.Errorf("save the resume point: %w", err)
		}
	}
	for {
		page, err := m.matchedAfter(ctx, after, refetchPageSize)
		if err != nil {
			return done, err
		}
		if len(page) == 0 {
			break
		}
		for _, it := range page {
			full, err := one(it)
			if err != nil {
				return done, err
			}
			if full {
				return finish(it.id)
			}
		}
		after = page[len(page)-1].id
		if err := save(after, failed); err != nil {
			return done, fmt.Errorf("save the resume point: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return done, err
		}
	}
	if len(failed) > 0 {
		return done, incomplete
	}
	return done, nil
}

// matchedAfter returns at most n matched movies and series with an id
// above after, in order of id.
func (m *Matcher) matchedAfter(ctx context.Context, after int64, n int) ([]unrated, error) {
	return m.matchedItems(ctx, `id > ? ORDER BY id LIMIT ?`, after, n)
}

// matchedByID returns the items of ids that are still matched movies or
// series, in order of id.
func (m *Matcher) matchedByID(ctx context.Context, ids []int64) ([]unrated, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	return m.matchedItems(ctx, `id IN (?`+strings.Repeat(", ?", len(ids)-1)+`) ORDER BY id`, args...)
}

func (m *Matcher) matchedItems(ctx context.Context, where string, args ...any) ([]unrated, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT id, kind, tmdb_id FROM items
		WHERE kind IN ('movie', 'series') AND tmdb_id IS NOT NULL AND `+where, args...)
	if err != nil {
		return nil, fmt.Errorf("look up matched items: %w", err)
	}
	defer rows.Close()
	var out []unrated
	for rows.Next() {
		var u unrated
		if err := rows.Scan(&u.id, &u.kind, &u.tmdbID); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// tmdbKind is TMDB's kind of an item kind: "movie" or "tv".
func tmdbKind(kind string) string {
	if kind == "series" {
		return "tv"
	}
	return "movie"
}
