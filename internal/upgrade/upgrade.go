// Package upgrade runs one-off work after an upgrade (for example looking up
// all ratings again). Each task runs once; it is recorded in the database
// when it succeeds and retried at the next start when it fails.
package upgrade

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"
)

// Task is one piece of one-off work. Name identifies it in the database and
// must never change or be reused.
type Task struct {
	Name string
	Run  func(ctx context.Context) error
}

// Run runs, in order, each task that is not recorded as done, and records it
// on success. A failure is logged and skipped; the task runs again at the
// next start.
func Run(ctx context.Context, d *sql.DB, tasks []Task, log *slog.Logger) {
	for _, t := range tasks {
		if ctx.Err() != nil {
			return
		}
		var one int
		err := d.QueryRowContext(ctx, `SELECT 1 FROM upgrade_tasks WHERE name = ?`, t.Name).Scan(&one)
		if err == nil {
			continue
		}
		if err != sql.ErrNoRows {
			log.Warn("upgrade task skipped", "task", t.Name, "err", err)
			continue
		}
		log.Info("upgrade task starting", "task", t.Name)
		if err := t.Run(ctx); err != nil {
			log.Warn("upgrade task failed, will retry at the next start", "task", t.Name, "err", err)
			continue
		}
		if err := record(ctx, d, t.Name); err != nil {
			log.Warn("upgrade task done but not recorded", "task", t.Name, "err", err)
			continue
		}
		log.Info("upgrade task done", "task", t.Name)
	}
}

// MarkAllDone records every task as done without running it: a new database
// has nothing to upgrade.
func MarkAllDone(ctx context.Context, d *sql.DB, tasks []Task) error {
	for _, t := range tasks {
		if err := record(ctx, d, t.Name); err != nil {
			return err
		}
	}
	return nil
}

func record(ctx context.Context, d *sql.DB, name string) error {
	_, err := d.ExecContext(ctx, `INSERT OR IGNORE INTO upgrade_tasks(name, done_at) VALUES(?, ?)`,
		name, time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return fmt.Errorf("record upgrade task %s: %w", name, err)
	}
	return nil
}
