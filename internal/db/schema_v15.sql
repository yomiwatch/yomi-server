-- Version 15: one account. A user can be a server administrator
-- (is_admin) and can be made to choose a new password at the next
-- sign-in (must_change_password). Only a user for the whole household
-- (profile_id IS NULL) can be an administrator. The admins tables stay
-- until the HTTP API has switched over.
ALTER TABLE users ADD COLUMN is_admin INTEGER NOT NULL DEFAULT 0 CHECK (is_admin IN (0,1));
ALTER TABLE users ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0 CHECK (must_change_password IN (0,1));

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
