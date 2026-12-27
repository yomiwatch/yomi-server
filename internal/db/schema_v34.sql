-- Version 34: trailers, the trailer files the scanner found next to a movie
-- or in a trailers folder, per movie or series; and items.trailer_key.
-- trailers: trailer files found by the scanner, per movie or series.
CREATE TABLE trailers (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    item_id    INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    path       TEXT NOT NULL UNIQUE,
    size       INTEGER NOT NULL DEFAULT 0,
    mtime      INTEGER NOT NULL DEFAULT 0,
    probe_json TEXT NOT NULL DEFAULT '',
    problem    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX trailers_item_id ON trailers(item_id);
-- The YouTube trailer of a movie or series (TMDB videos): its key, '' for
-- none; NULL while not looked up yet.
ALTER TABLE items ADD COLUMN trailer_key TEXT;
