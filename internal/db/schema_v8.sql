-- Version 8: the TMDB source (image URL) of each stored image, so a
-- re-fetch keeps an image whose source did not change instead of
-- downloading it again. Empty for images from before this version: those
-- are downloaded once more on their next re-fetch.
ALTER TABLE items ADD COLUMN poster_src TEXT NOT NULL DEFAULT '';
ALTER TABLE items ADD COLUMN backdrop_src TEXT NOT NULL DEFAULT '';
ALTER TABLE items ADD COLUMN logo_src TEXT NOT NULL DEFAULT '';
ALTER TABLE items ADD COLUMN still_src TEXT NOT NULL DEFAULT '';
