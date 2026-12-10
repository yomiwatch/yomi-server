-- Version 28: the original language of a movie or series from TMDB
-- (items.original_language, ISO 639-1; "" = unknown), so "Original" audio
-- plays the track in that language rather than the file's default track.
-- The matched movies and series get it from the metadata re-fetch: its
-- marker, with a language no server has, starts it over from the first
-- title.
ALTER TABLE items ADD COLUMN original_language TEXT NOT NULL DEFAULT '';
INSERT INTO settings(key, value)
SELECT 'metadata_refetch', '{"language":"","after":0}'
WHERE EXISTS (SELECT 1 FROM items WHERE tmdb_id IS NOT NULL) OR EXISTS (SELECT 1 FROM collections)
ON CONFLICT(key) DO UPDATE SET value = excluded.value;
