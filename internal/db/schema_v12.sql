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
