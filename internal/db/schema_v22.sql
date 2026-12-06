-- Version 22: files Yomi wrote for subtitles whose record is gone (also when
-- the record went with its media file: cascades fire triggers). The
-- subtitle worker removes these files and empties the list.
CREATE TABLE subtitle_orphans (
    path TEXT PRIMARY KEY
);

CREATE TRIGGER subtitles_orphan AFTER DELETE ON subtitles
WHEN OLD.written_by_yomi = 1
BEGIN
    INSERT OR IGNORE INTO subtitle_orphans(path) VALUES (OLD.path);
END;
