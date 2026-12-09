-- Version 26: posters and backdrops are chosen by language (the metadata
-- language, then English, then without text), also for collections, whose
-- TMDB default poster was often German. Fetch the posters and logos of the
-- matched movies and series and the texts and images of the collections
-- once more: the marker of the metadata re-fetch (httpapi refetchJob),
-- with a language no server has, starts it over from the first title.
INSERT INTO settings(key, value)
SELECT 'metadata_refetch', '{"language":"","after":0}'
WHERE EXISTS (SELECT 1 FROM items WHERE tmdb_id IS NOT NULL) OR EXISTS (SELECT 1 FROM collections)
ON CONFLICT(key) DO UPDATE SET value = excluded.value;
