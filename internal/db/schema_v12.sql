-- Version 12: wrong PINs of browsers are counted per user, not per
-- device. Every web sign-in makes a new browser device, so counting per
-- device would let a user reset the lock by signing in again. A row goes
-- with the user or the profile, and is removed when the right PIN is
-- entered or the PIN changes (like pin_failures, which TVs keep using).
CREATE TABLE user_pin_failures (
    user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    profile_id   INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    failures     INTEGER NOT NULL DEFAULT 0,
    locked_until INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, profile_id)
);
CREATE INDEX user_pin_failures_profile_id ON user_pin_failures(profile_id);

-- A pairing code can lock the TV to a profile (profile_id; the TV joins
-- the code's household locked to it) and remember the user who claimed it
-- (claimed_by_user_id; NULL: an administrator). Exchanging the code copies
-- them to the device: locked_profile_id and paired_by_user_id (NULL: paired
-- by an administrator). paired_by_user_id has no foreign key: after the
-- user is removed the device still shows it was paired by a user (ids are
-- never reused, AUTOINCREMENT).
ALTER TABLE pairing_codes ADD COLUMN profile_id INTEGER REFERENCES profiles(id) ON DELETE CASCADE;
ALTER TABLE pairing_codes ADD COLUMN claimed_by_user_id INTEGER REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE devices ADD COLUMN paired_by_user_id INTEGER;
