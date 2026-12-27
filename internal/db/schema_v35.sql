-- Version 35: continue_hidden, the films and series a profile removed from
-- Continue watching. hidden_at is in the unit of progress.updated_at (Unix
-- seconds): progress up to then stays hidden, newer progress brings it back.
CREATE TABLE continue_hidden (
    profile_id INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    item_id    INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    hidden_at  INTEGER NOT NULL,
    PRIMARY KEY (profile_id, item_id)
);
