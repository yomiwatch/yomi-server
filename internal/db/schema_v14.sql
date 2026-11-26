-- Version 14: the fallback metadata language and rating country (used
-- when none is stored) become en-US and US instead of nl-NL and NL. A
-- server that has already been set up (it has an administrator; that is
-- what GET /setup checks, and the first start, POST /setup, then stores
-- both settings) but never stored one, keeps what it used: nl-NL and NL
-- are stored now. A stored choice is kept. A new or not yet set up
-- database gets nothing: POST /setup stores both settings for it.
INSERT INTO settings(key, value)
    SELECT 'metadata_language', 'nl-NL' WHERE EXISTS (SELECT 1 FROM admins)
    ON CONFLICT(key) DO NOTHING;
INSERT INTO settings(key, value)
    SELECT 'rating_country', 'NL' WHERE EXISTS (SELECT 1 FROM admins)
    ON CONFLICT(key) DO NOTHING;
