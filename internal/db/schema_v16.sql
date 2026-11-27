-- Version 16: one account. The administrator accounts are gone: a server
-- administrator is a user with is_admin (version 15). users and
-- invitations lose created_by_admin (created_by_user covers every
-- creator); then admin_sessions and admins are dropped. There is no
-- upgrade path from an administrator account to a user.
--
-- A column with a foreign key cannot be dropped, so both tables are
-- rebuilt (the migration runner disables foreign keys while migrating and
-- runs PRAGMA foreign_key_check before committing). Other tables keep
-- referring to "users" and "invitations" by name, so they point at the
-- new tables after the rename. Dropping users drops its indexes and
-- triggers; they are made again below.

CREATE TABLE new_users (
    id                   INTEGER PRIMARY KEY AUTOINCREMENT,
    username             TEXT NOT NULL UNIQUE,
    password_hash        TEXT NOT NULL,
    household_id         INTEGER NOT NULL REFERENCES households(id) ON DELETE CASCADE,
    profile_id           INTEGER REFERENCES profiles(id) ON DELETE CASCADE,
    can_manage           INTEGER NOT NULL DEFAULT 0 CHECK (can_manage IN (0, 1)),
    created_at           INTEGER NOT NULL,
    last_login_at        INTEGER,
    created_by_user      INTEGER REFERENCES users(id) ON DELETE SET NULL,
    is_admin             INTEGER NOT NULL DEFAULT 0 CHECK (is_admin IN (0,1)),
    must_change_password INTEGER NOT NULL DEFAULT 0 CHECK (must_change_password IN (0,1)),
    CHECK (profile_id IS NULL OR can_manage = 0)
);
INSERT INTO new_users(id, username, password_hash, household_id, profile_id, can_manage, created_at,
                      last_login_at, created_by_user, is_admin, must_change_password)
    SELECT id, username, password_hash, household_id, profile_id, can_manage, created_at,
           last_login_at, created_by_user, is_admin, must_change_password
    FROM users;
-- Keep the AUTOINCREMENT high-water mark: ids of deleted rows must not
-- come back. ALTER TABLE ... RENAME renames the sqlite_sequence row too.
DELETE FROM sqlite_sequence WHERE name = 'new_users';
INSERT INTO sqlite_sequence(name, seq)
    SELECT 'new_users', MAX(seq) FROM (
        SELECT seq FROM sqlite_sequence WHERE name = 'users'
        UNION ALL SELECT MAX(id) FROM new_users)
    HAVING MAX(seq) IS NOT NULL;
DELETE FROM sqlite_sequence WHERE name = 'users';
DROP TABLE users;
ALTER TABLE new_users RENAME TO users;
CREATE INDEX users_household_id ON users(household_id);
CREATE INDEX users_profile_id ON users(profile_id);

CREATE TRIGGER users_admin_no_profile_insert BEFORE INSERT ON users
WHEN NEW.is_admin = 1 AND NEW.profile_id IS NOT NULL
BEGIN
  SELECT RAISE(ABORT, 'a server administrator cannot be bound to a profile');
END;

CREATE TRIGGER users_admin_no_profile_update BEFORE UPDATE OF is_admin, profile_id ON users
WHEN NEW.is_admin = 1 AND NEW.profile_id IS NOT NULL
BEGIN
  SELECT RAISE(ABORT, 'a server administrator cannot be bound to a profile');
END;

CREATE TABLE new_invitations (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    token_hash         TEXT NOT NULL UNIQUE,
    label              TEXT NOT NULL DEFAULT '',
    household_id       INTEGER REFERENCES households(id) ON DELETE CASCADE,
    new_household_name TEXT NOT NULL DEFAULT '',
    profile_id         INTEGER REFERENCES profiles(id) ON DELETE CASCADE,
    can_manage         INTEGER NOT NULL DEFAULT 0,
    created_by_user    INTEGER REFERENCES users(id) ON DELETE CASCADE,
    created_at         INTEGER NOT NULL,
    expires_at         INTEGER NOT NULL,
    used_at            INTEGER,
    revoked_at         INTEGER,
    user_id            INTEGER REFERENCES users(id) ON DELETE SET NULL,
    CHECK ((household_id IS NULL) <> (new_household_name = ''))
);
INSERT INTO new_invitations(id, token_hash, label, household_id, new_household_name, profile_id, can_manage,
                            created_by_user, created_at, expires_at, used_at, revoked_at, user_id)
    SELECT id, token_hash, label, household_id, new_household_name, profile_id, can_manage,
           created_by_user, created_at, expires_at, used_at, revoked_at, user_id
    FROM invitations;
DELETE FROM sqlite_sequence WHERE name = 'new_invitations';
INSERT INTO sqlite_sequence(name, seq)
    SELECT 'new_invitations', MAX(seq) FROM (
        SELECT seq FROM sqlite_sequence WHERE name = 'invitations'
        UNION ALL SELECT MAX(id) FROM new_invitations)
    HAVING MAX(seq) IS NOT NULL;
DELETE FROM sqlite_sequence WHERE name = 'invitations';
DROP TABLE invitations;
ALTER TABLE new_invitations RENAME TO invitations;

DROP TABLE admin_sessions;
DROP TABLE admins;
