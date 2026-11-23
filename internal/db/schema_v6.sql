-- Version 6: repair matched movies and series that a rescan set back to
-- 'unrecognized' (the scanner applied the base status from the file name
-- even when the item had a tmdb_id). A 'problem' stays.
UPDATE items SET status = 'ok'
    WHERE kind IN ('movie', 'series') AND status = 'unrecognized' AND tmdb_id IS NOT NULL;
