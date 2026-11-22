-- Version 4: English values for kinds, statuses and pairing sources.
--
--   libraries.kind      'films' -> 'movies'
--   items.kind          'film' -> 'movie', 'serie' -> 'series',
--                       'seizoen' -> 'season', 'aflevering' -> 'episode'
--   items.status        'niet_herkend' -> 'unrecognized', 'probleem' -> 'problem'
--   pairing_codes.source 'lokaal' -> 'local'
--
-- The CHECK constraints change, so SQLite needs a table rebuild. The
-- migration runner disables foreign keys while migrating and runs
-- PRAGMA foreign_key_check before committing.
--
-- Placeholder titles made by the scanner ("Seizoen N", "Aflevering N",
-- "Onbekend") and the stored scanner problems become English as well.

CREATE TABLE new_libraries (
    id   INTEGER PRIMARY KEY AUTOINCREMENT,
    kind TEXT NOT NULL CHECK (kind IN ('movies', 'series')),
    path TEXT NOT NULL UNIQUE
);
INSERT INTO new_libraries(id, kind, path)
    SELECT id, CASE kind WHEN 'films' THEN 'movies' ELSE kind END, path FROM libraries;
-- Keep the AUTOINCREMENT high-water mark: ids of deleted rows must not
-- come back. ALTER TABLE ... RENAME renames the sqlite_sequence row too.
DELETE FROM sqlite_sequence WHERE name = 'new_libraries';
INSERT INTO sqlite_sequence(name, seq)
    SELECT 'new_libraries', MAX(seq) FROM (
        SELECT seq FROM sqlite_sequence WHERE name = 'libraries'
        UNION ALL SELECT MAX(id) FROM new_libraries)
    HAVING MAX(seq) IS NOT NULL;
DELETE FROM sqlite_sequence WHERE name = 'libraries';
DROP TABLE libraries;
ALTER TABLE new_libraries RENAME TO libraries;

CREATE TABLE new_items (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    kind       TEXT NOT NULL CHECK (kind IN ('movie', 'series', 'season', 'episode')),
    parent_id  INTEGER REFERENCES items(id) ON DELETE CASCADE,
    library_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
    title      TEXT NOT NULL DEFAULT '',
    sort_title TEXT NOT NULL DEFAULT '',
    year       INTEGER,
    season     INTEGER,
    episode    INTEGER,
    overview   TEXT NOT NULL DEFAULT '',
    tmdb_id    INTEGER,
    status     TEXT NOT NULL DEFAULT 'ok' CHECK (status IN ('ok', 'unrecognized', 'problem')),
    added_at   INTEGER NOT NULL DEFAULT 0,
    poster     TEXT NOT NULL DEFAULT '',
    backdrop   TEXT NOT NULL DEFAULT '',
    logo       TEXT NOT NULL DEFAULT '',
    still      TEXT NOT NULL DEFAULT ''
);
INSERT INTO new_items(id, kind, parent_id, library_id, title, sort_title, year, season, episode,
                      overview, tmdb_id, status, added_at, poster, backdrop, logo, still)
    SELECT id,
           CASE kind WHEN 'film' THEN 'movie' WHEN 'serie' THEN 'series'
                     WHEN 'seizoen' THEN 'season' WHEN 'aflevering' THEN 'episode' ELSE kind END,
           parent_id, library_id, title, sort_title, year, season, episode,
           overview, tmdb_id,
           CASE status WHEN 'niet_herkend' THEN 'unrecognized' WHEN 'probleem' THEN 'problem' ELSE status END,
           added_at, poster, backdrop, logo, still
    FROM items;
-- Keep the AUTOINCREMENT high-water mark: ids of deleted rows must not
-- come back. ALTER TABLE ... RENAME renames the sqlite_sequence row too.
DELETE FROM sqlite_sequence WHERE name = 'new_items';
INSERT INTO sqlite_sequence(name, seq)
    SELECT 'new_items', MAX(seq) FROM (
        SELECT seq FROM sqlite_sequence WHERE name = 'items'
        UNION ALL SELECT MAX(id) FROM new_items)
    HAVING MAX(seq) IS NOT NULL;
DELETE FROM sqlite_sequence WHERE name = 'items';
DROP TABLE items;
ALTER TABLE new_items RENAME TO items;
CREATE INDEX items_parent_id ON items(parent_id);
CREATE INDEX items_library_id ON items(library_id);
CREATE INDEX items_tmdb_id ON items(tmdb_id);

UPDATE items SET title = 'Season ' || season, sort_title = 'season ' || season
    WHERE kind = 'season' AND tmdb_id IS NULL AND title = 'Seizoen ' || season;
UPDATE items SET title = 'Episode ' || episode, sort_title = 'episode ' || episode
    WHERE kind = 'episode' AND tmdb_id IS NULL AND title = 'Aflevering ' || episode;
UPDATE items SET title = 'Unknown', sort_title = 'unknown'
    WHERE kind = 'series' AND tmdb_id IS NULL AND status = 'unrecognized' AND title = 'Onbekend';

UPDATE files SET problem = 'No video stream found' WHERE problem = 'Geen videospoor gevonden';
UPDATE files SET problem = 'File could not be probed: ' || substr(problem, length('Bestand kon niet worden onderzocht: ') + 1)
    WHERE problem LIKE 'Bestand kon niet worden onderzocht: %';

CREATE TABLE new_pairing_codes (
    code        TEXT PRIMARY KEY,
    source      TEXT NOT NULL CHECK (source IN ('connect', 'local')),
    device_name TEXT NOT NULL DEFAULT '',
    expires_at  INTEGER NOT NULL,
    device_id   INTEGER REFERENCES devices(id) ON DELETE SET NULL,
    approved    INTEGER NOT NULL DEFAULT 0,
    used        INTEGER NOT NULL DEFAULT 0
);
INSERT INTO new_pairing_codes(code, source, device_name, expires_at, device_id, approved, used)
    SELECT code, CASE source WHEN 'lokaal' THEN 'local' ELSE source END,
           device_name, expires_at, device_id, approved, used
    FROM pairing_codes;
DROP TABLE pairing_codes;
ALTER TABLE new_pairing_codes RENAME TO pairing_codes;
