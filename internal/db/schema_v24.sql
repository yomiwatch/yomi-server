-- Version 24: what the admin list needs to find titles without subtitles in
-- SQL. sub_langs: the languages of the embedded non-forced text subtitle
-- tracks, ",nl,en," (ISO 639-1; "" for none), NULL until the scanner or the
-- upgrade task "file_sub_langs" has read the probe. video_width: the width
-- of the video, to find the played file (the widest) in SQL.
ALTER TABLE files ADD COLUMN sub_langs TEXT;
ALTER TABLE files ADD COLUMN video_width INTEGER;
