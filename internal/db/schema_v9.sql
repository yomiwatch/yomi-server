-- Version 9: wrong PINs per device and profile, so the lock after repeated
-- wrong PINs grows (1, 2, 4 ... minutes, at most a day) and survives a
-- restart. A row is removed when the right PIN is entered or the PIN
-- changes.
CREATE TABLE pin_failures (
    device_id    INTEGER NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    profile_id   INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    failures     INTEGER NOT NULL DEFAULT 0,
    locked_until INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (device_id, profile_id)
);
CREATE INDEX pin_failures_profile_id ON pin_failures(profile_id);
