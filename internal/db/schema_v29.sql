-- Version 29: genres from TMDB, and profiles that see only titles for
-- children.
-- genres: a TMDB genre id with its name in the metadata language;
-- item_genres: the genres of a movie or series in TMDB's order.
-- items.kids_override: whether a movie or series is for children by hand
-- (1 yes, 0 no; NULL: by its genres, Animation, Family or Kids).
-- profiles.kids_only: the profile sees only titles for children; on for
-- the profiles with an age limit of 9 or lower.
-- The matched movies and series get their genres from the metadata
-- re-fetch: its marker, with a language no server has, starts it over.
CREATE TABLE genres (
    id   INTEGER PRIMARY KEY,
    name TEXT NOT NULL DEFAULT ''
);
CREATE TABLE item_genres (
    item_id  INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    genre_id INTEGER NOT NULL REFERENCES genres(id),
    position INTEGER NOT NULL,
    PRIMARY KEY (item_id, genre_id)
);
CREATE INDEX item_genres_genre ON item_genres(genre_id);
ALTER TABLE items ADD COLUMN kids_override INTEGER CHECK (kids_override IN (0, 1));
ALTER TABLE profiles ADD COLUMN kids_only INTEGER NOT NULL DEFAULT 0 CHECK (kids_only IN (0, 1));
UPDATE profiles SET kids_only = 1 WHERE max_age <= 9;
INSERT INTO settings(key, value)
SELECT 'metadata_refetch', '{"language":"","after":0}'
WHERE EXISTS (SELECT 1 FROM items WHERE tmdb_id IS NOT NULL) OR EXISTS (SELECT 1 FROM collections)
ON CONFLICT(key) DO UPDATE SET value = excluded.value;
