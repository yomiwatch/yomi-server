ALTER TABLE pairing_codes ADD COLUMN approved INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pairing_codes ADD COLUMN used INTEGER NOT NULL DEFAULT 0;

CREATE TABLE session_tokens (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    token_hash TEXT NOT NULL UNIQUE,
    device_id  INTEGER NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    profile_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL DEFAULT 0,
    last_seen  INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX session_tokens_device_id ON session_tokens(device_id);
CREATE INDEX session_tokens_profile_id ON session_tokens(profile_id);
