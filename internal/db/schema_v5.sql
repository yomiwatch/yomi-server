-- Version 5: schema for the admin web UI.
--
--   admins, admin_sessions  administrator accounts and their sign-in sessions
--   households              groups of profiles and devices
--   profiles                household_id, max_age; is_admin dropped;
--                           colours become one of the eight colour keys
--   devices                 household_id
--   pairing_codes           household_id (optional: the household to pair into)
--   items                   rating, rating_override (Kijkwijzer ages)
--   libraries               last_scan_at, last_scan_result (JSON)
--   events                  event log
--
-- Foreign keys are off while migrating, so ADD COLUMN with REFERENCES and
-- a non-NULL default is allowed; the runner runs PRAGMA foreign_key_check
-- before committing. No table is rebuilt, so AUTOINCREMENT counters stay.

CREATE TABLE admins (
    id                   INTEGER PRIMARY KEY AUTOINCREMENT,
    username             TEXT NOT NULL UNIQUE,
    password_hash        TEXT NOT NULL,
    must_change_password INTEGER NOT NULL DEFAULT 0,
    created_at           INTEGER NOT NULL,
    last_login_at        INTEGER
);

CREATE TABLE admin_sessions (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    token_hash     TEXT NOT NULL UNIQUE,
    admin_id       INTEGER NOT NULL REFERENCES admins(id) ON DELETE CASCADE,
    created_at     INTEGER NOT NULL,
    last_seen_at   INTEGER NOT NULL,
    user_agent     TEXT NOT NULL DEFAULT '',
    stay_signed_in INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX admin_sessions_admin_id ON admin_sessions(admin_id);

CREATE TABLE households (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
INSERT INTO households(id, name, created_at) VALUES(1, 'Home', CAST(strftime('%s', 'now') AS INTEGER));

-- Existing profiles and devices land in household 1 through the default.
ALTER TABLE profiles ADD COLUMN household_id INTEGER NOT NULL DEFAULT 1 REFERENCES households(id);
ALTER TABLE profiles ADD COLUMN max_age INTEGER CHECK (max_age IN (6, 9, 12, 14, 16));
ALTER TABLE profiles DROP COLUMN is_admin;
CREATE INDEX profiles_household_id ON profiles(household_id);
UPDATE profiles SET color = CASE upper(color)
    WHEN '#F2B544' THEN 'amber'
    WHEN '#7CC8B8' THEN 'green'
    WHEN '#8FB3F0' THEN 'blue'
    WHEN '#C3A8F0' THEN 'purple'
    WHEN '#F0A8C0' THEN 'pink'
    ELSE 'amber' END;

ALTER TABLE devices ADD COLUMN household_id INTEGER NOT NULL DEFAULT 1 REFERENCES households(id);
CREATE INDEX devices_household_id ON devices(household_id);

ALTER TABLE pairing_codes ADD COLUMN household_id INTEGER REFERENCES households(id);

ALTER TABLE items ADD COLUMN rating INTEGER CHECK (rating IN (0, 6, 9, 12, 14, 16, 18));
ALTER TABLE items ADD COLUMN rating_override INTEGER CHECK (rating_override IN (0, 6, 9, 12, 14, 16, 18));

ALTER TABLE libraries ADD COLUMN last_scan_at INTEGER;
ALTER TABLE libraries ADD COLUMN last_scan_result TEXT NOT NULL DEFAULT '';

CREATE TABLE events (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    at         INTEGER NOT NULL,
    kind       TEXT NOT NULL,
    item_id    INTEGER REFERENCES items(id) ON DELETE SET NULL,
    library_id INTEGER REFERENCES libraries(id) ON DELETE SET NULL,
    device_id  INTEGER REFERENCES devices(id) ON DELETE SET NULL,
    data_json  TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX events_at ON events(at);

-- The old single admin password becomes the account "admin"; an install
-- that already had a password has finished onboarding. An empty value
-- (no password set yet) is not migrated: setup is then still pending.
INSERT INTO admins(username, password_hash, must_change_password, created_at)
    SELECT 'admin', value, 0, CAST(strftime('%s', 'now') AS INTEGER)
    FROM settings WHERE key = 'admin_password' AND value != '';
INSERT INTO settings(key, value)
    SELECT 'onboarding_done', 'true' FROM settings WHERE key = 'admin_password' AND value != ''
    ON CONFLICT(key) DO UPDATE SET value = 'true';
DELETE FROM settings WHERE key = 'admin_password';
