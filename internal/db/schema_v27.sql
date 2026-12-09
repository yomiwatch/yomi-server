-- Version 27: why a subtitle stays unchecked (subtitles.check_note), so
-- the admin screen can say it: no_reference (no embedded text subtitle to
-- compare with), reference_sparse, subtitle_sparse or error; "" otherwise.
-- The subtitles that are unchecked now are checked once more (checked_mtime
-- 0), so they get their note.
ALTER TABLE subtitles ADD COLUMN check_note TEXT NOT NULL DEFAULT '';
UPDATE subtitles SET checked_mtime = 0 WHERE status = 'unchecked' AND kind IN ('sidecar', 'download');
