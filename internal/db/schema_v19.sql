-- Version 19: profiles.hide_spoilers, per profile whether episodes not yet
-- watched show no image or description (on by default, also for existing profiles).
ALTER TABLE profiles ADD COLUMN hide_spoilers INTEGER NOT NULL DEFAULT 1 CHECK (hide_spoilers IN (0, 1));
