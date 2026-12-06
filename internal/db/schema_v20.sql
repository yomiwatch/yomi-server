-- Version 20: TMDB collections (belongs_to_collection of a movie) for the home
-- screen. Images are keys in the image store, like those of items; *_src is
-- the TMDB URL each was downloaded from.
CREATE TABLE collections (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    tmdb_id      INTEGER NOT NULL UNIQUE,
    name         TEXT NOT NULL DEFAULT '',
    overview     TEXT NOT NULL DEFAULT '',
    poster       TEXT NOT NULL DEFAULT '',
    poster_src   TEXT NOT NULL DEFAULT '',
    backdrop     TEXT NOT NULL DEFAULT '',
    backdrop_src TEXT NOT NULL DEFAULT ''
);
ALTER TABLE items ADD COLUMN collection_id INTEGER REFERENCES collections(id) ON DELETE SET NULL;
CREATE INDEX items_collection_id ON items(collection_id);
