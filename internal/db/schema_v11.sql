-- Version 11: watcher accounts. A user signs in with a username and
-- password, belongs to one household and is either tied to one profile
-- (a watcher: profile_id set, never can_manage) or free to pick profiles
-- (profile_id NULL, optionally can_manage). New tables:
--   users                  the accounts
--   user_sessions          browser sessions, one per user and device
--   invitations            single-use links that create a user (and
--                          optionally a household)
--   invitation_libraries   libraries a new household gets from an invitation
--   password_links         single-use links to set a new password
--   household_libraries    the libraries a household may use; seeded with
--                          every existing (household, library) pair
-- devices gets kind ('tv' or 'browser'), locked_profile_id (a device that
-- can only use one profile; deleting the profile deletes the device, so a
-- lock never turns into "whole household") and user_id (browser devices).
--
-- ADD COLUMN with REFERENCES is allowed because the migration runner
-- disables foreign keys while migrating and runs PRAGMA foreign_key_check
-- before committing.

CREATE TABLE users (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    username         TEXT NOT NULL UNIQUE,
    password_hash    TEXT NOT NULL,
    household_id     INTEGER NOT NULL REFERENCES households(id) ON DELETE CASCADE,
    profile_id       INTEGER REFERENCES profiles(id) ON DELETE CASCADE,
    can_manage       INTEGER NOT NULL DEFAULT 0 CHECK (can_manage IN (0, 1)),
    created_at       INTEGER NOT NULL,
    last_login_at    INTEGER,
    created_by_admin INTEGER REFERENCES admins(id) ON DELETE SET NULL,
    created_by_user  INTEGER REFERENCES users(id) ON DELETE SET NULL,
    CHECK (profile_id IS NULL OR can_manage = 0)
);
CREATE INDEX users_household_id ON users(household_id);
CREATE INDEX users_profile_id ON users(profile_id);

CREATE TABLE user_sessions (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    token_hash     TEXT NOT NULL UNIQUE,
    user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    device_id      INTEGER NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    created_at     INTEGER NOT NULL,
    last_seen_at   INTEGER NOT NULL,
    user_agent     TEXT NOT NULL DEFAULT '',
    stay_signed_in INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX user_sessions_user_id ON user_sessions(user_id);

CREATE TABLE invitations (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    token_hash         TEXT NOT NULL UNIQUE,
    label              TEXT NOT NULL DEFAULT '',
    household_id       INTEGER REFERENCES households(id) ON DELETE CASCADE,
    new_household_name TEXT NOT NULL DEFAULT '',
    profile_id         INTEGER REFERENCES profiles(id) ON DELETE CASCADE,
    can_manage         INTEGER NOT NULL DEFAULT 0,
    created_by_admin   INTEGER REFERENCES admins(id) ON DELETE SET NULL,
    created_by_user    INTEGER REFERENCES users(id) ON DELETE CASCADE,
    created_at         INTEGER NOT NULL,
    expires_at         INTEGER NOT NULL,
    used_at            INTEGER,
    revoked_at         INTEGER,
    user_id            INTEGER REFERENCES users(id) ON DELETE SET NULL,
    CHECK ((household_id IS NULL) <> (new_household_name = ''))
);

CREATE TABLE invitation_libraries (
    invitation_id INTEGER NOT NULL REFERENCES invitations(id) ON DELETE CASCADE,
    library_id    INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
    PRIMARY KEY (invitation_id, library_id)
);

CREATE TABLE password_links (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    token_hash TEXT NOT NULL UNIQUE,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    used_at    INTEGER
);

CREATE TABLE household_libraries (
    household_id INTEGER NOT NULL REFERENCES households(id) ON DELETE CASCADE,
    library_id   INTEGER NOT NULL REFERENCES libraries(id) ON DELETE CASCADE,
    PRIMARY KEY (household_id, library_id)
);
INSERT INTO household_libraries(household_id, library_id)
    SELECT h.id, l.id FROM households h CROSS JOIN libraries l;

ALTER TABLE devices ADD COLUMN kind TEXT NOT NULL DEFAULT 'tv' CHECK (kind IN ('tv', 'browser'));
ALTER TABLE devices ADD COLUMN locked_profile_id INTEGER REFERENCES profiles(id) ON DELETE CASCADE;
ALTER TABLE devices ADD COLUMN user_id INTEGER REFERENCES users(id) ON DELETE CASCADE;
