CREATE TABLE settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL DEFAULT ''
);

CREATE TABLE libraries (
    id   INTEGER PRIMARY KEY AUTOINCREMENT,
    kind TEXT NOT NULL CHECK (kind IN ('films', 'series')),
    path TEXT NOT NULL UNIQUE
);

CREATE TABLE items (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    kind       TEXT NOT NULL CHECK (kind IN ('film', 'serie', 'seizoen', 'aflevering')),
    parent_id  INTEGER REFERENCES items(id) ON DELETE CASCADE,
    library_id INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
    title      TEXT NOT NULL DEFAULT '',
    sort_title TEXT NOT NULL DEFAULT '',
    year       INTEGER,
    season     INTEGER,
    episode    INTEGER,
    overview   TEXT NOT NULL DEFAULT '',
    tmdb_id    INTEGER,
    status     TEXT NOT NULL DEFAULT 'ok' CHECK (status IN ('ok', 'niet_herkend', 'probleem')),
    added_at   INTEGER NOT NULL DEFAULT 0,
    poster     TEXT NOT NULL DEFAULT '',
    backdrop   TEXT NOT NULL DEFAULT '',
    logo       TEXT NOT NULL DEFAULT '',
    still      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX items_parent_id ON items(parent_id);
CREATE INDEX items_library_id ON items(library_id);
CREATE INDEX items_tmdb_id ON items(tmdb_id);

CREATE TABLE files (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    item_id    INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    path       TEXT NOT NULL UNIQUE,
    size       INTEGER NOT NULL DEFAULT 0,
    mtime      INTEGER NOT NULL DEFAULT 0,
    probe_json TEXT NOT NULL DEFAULT '',
    problem    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX files_item_id ON files(item_id);

CREATE TABLE profiles (
    id       INTEGER PRIMARY KEY AUTOINCREMENT,
    name     TEXT NOT NULL,
    color    TEXT NOT NULL DEFAULT '',
    pin_hash BLOB,
    pin_salt BLOB,
    is_admin INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE devices (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    name              TEXT NOT NULL DEFAULT '',
    token_hash        TEXT NOT NULL UNIQUE,
    capabilities_json TEXT NOT NULL DEFAULT '',
    created_at        INTEGER NOT NULL DEFAULT 0,
    last_seen         INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE progress (
    profile_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    item_id    INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    position_s REAL NOT NULL DEFAULT 0,
    duration_s REAL NOT NULL DEFAULT 0,
    watched    INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (profile_id, item_id)
);
CREATE INDEX progress_profile_updated ON progress(profile_id, updated_at);

CREATE TABLE favorites (
    profile_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    item_id    INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    added_at   INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (profile_id, item_id)
);

CREATE TABLE play_failures (
    device_id INTEGER NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    signature TEXT NOT NULL,
    count     INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (device_id, signature)
);

CREATE TABLE pairing_codes (
    code        TEXT PRIMARY KEY,
    source      TEXT NOT NULL CHECK (source IN ('connect', 'lokaal')),
    device_name TEXT NOT NULL DEFAULT '',
    expires_at  INTEGER NOT NULL,
    device_id   INTEGER REFERENCES devices(id) ON DELETE SET NULL
);
