-- Version 18: one-off upgrade tasks that have run (internal/upgrade).
CREATE TABLE upgrade_tasks (name TEXT PRIMARY KEY, done_at TEXT NOT NULL);
