-- Version 23: season and episode numbers set by hand.
--
-- episode_numbers: the number an admin gave the episode file at path; it
-- wins over the number in the file name. Keyed by path (not files.id), so
-- it survives the file being removed and added again.
CREATE TABLE episode_numbers (
    path    TEXT PRIMARY KEY,
    season  INTEGER NOT NULL CHECK (season >= 0),
    episode INTEGER NOT NULL CHECK (episode >= 1)
);
