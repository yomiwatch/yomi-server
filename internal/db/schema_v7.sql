-- Version 7: age ratings by country. The age CHECK constraints widen to
-- the ages of all supported rating systems (Kijkwijzer, MPA / TV Parental
-- Guidelines, BBFC, FSK, CNC / CSA): items.rating and rating_override
-- 0, 6, 7, 8, 9, 10, 12, 13, 14, 15, 16, 17, 18; profiles.max_age the
-- same without 0 and 18. Stored values stay as they are.
--
-- The CHECK constraints change, so SQLite needs a table rebuild (as in
-- version 4). The migration runner disables foreign keys while migrating
-- and runs PRAGMA foreign_key_check before committing; references from
-- other tables name the table and keep working after the rename.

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
    still      TEXT NOT NULL DEFAULT '',
    rating          INTEGER CHECK (rating IN (0, 6, 7, 8, 9, 10, 12, 13, 14, 15, 16, 17, 18)),
    rating_override INTEGER CHECK (rating_override IN (0, 6, 7, 8, 9, 10, 12, 13, 14, 15, 16, 17, 18))
);
INSERT INTO new_items(id, kind, parent_id, library_id, title, sort_title, year, season, episode,
                      overview, tmdb_id, status, added_at, poster, backdrop, logo, still,
                      rating, rating_override)
    SELECT id, kind, parent_id, library_id, title, sort_title, year, season, episode,
           overview, tmdb_id, status, added_at, poster, backdrop, logo, still,
           rating, rating_override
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

CREATE TABLE new_profiles (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    name         TEXT NOT NULL,
    color        TEXT NOT NULL DEFAULT '',
    pin_hash     BLOB,
    pin_salt     BLOB,
    household_id INTEGER NOT NULL DEFAULT 1 REFERENCES households(id),
    max_age      INTEGER CHECK (max_age IN (6, 7, 8, 9, 10, 12, 13, 14, 15, 16, 17))
);
INSERT INTO new_profiles(id, name, color, pin_hash, pin_salt, household_id, max_age)
    SELECT id, name, color, pin_hash, pin_salt, household_id, max_age FROM profiles;
DELETE FROM sqlite_sequence WHERE name = 'new_profiles';
INSERT INTO sqlite_sequence(name, seq)
    SELECT 'new_profiles', MAX(seq) FROM (
        SELECT seq FROM sqlite_sequence WHERE name = 'profiles'
        UNION ALL SELECT MAX(id) FROM new_profiles)
    HAVING MAX(seq) IS NOT NULL;
DELETE FROM sqlite_sequence WHERE name = 'profiles';
DROP TABLE profiles;
ALTER TABLE new_profiles RENAME TO profiles;
CREATE INDEX profiles_household_id ON profiles(household_id);

-- The US fallback is now converted to the stricter level of the rating
-- country, so the ratings of matched titles are looked up again once, in
-- the background (see httpapi: the rating_refetch marker, which also
-- resumes an interrupted re-fetch).
INSERT INTO settings(key, value)
    SELECT 'rating_refetch', json_object('country',
               COALESCE((SELECT value FROM settings WHERE key = 'rating_country'), 'NL'), 'after', 0)
    WHERE EXISTS (SELECT 1 FROM items WHERE kind IN ('movie', 'series') AND tmdb_id IS NOT NULL)
    ON CONFLICT(key) DO UPDATE SET value = excluded.value;
