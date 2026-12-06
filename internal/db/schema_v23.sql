-- Version 23: a fingerprint (size and mtime) of every subtitle file Yomi
-- wrote, so a file someone else replaced since is never removed, and the
-- orphan list carries it along.
ALTER TABLE subtitles ADD COLUMN fingerprint TEXT NOT NULL DEFAULT '';
ALTER TABLE subtitle_orphans ADD COLUMN fingerprint TEXT NOT NULL DEFAULT '';

DROP TRIGGER subtitles_orphan;
CREATE TRIGGER subtitles_orphan AFTER DELETE ON subtitles
WHEN OLD.written_by_yomi = 1
BEGIN
    INSERT OR REPLACE INTO subtitle_orphans(path, fingerprint) VALUES (OLD.path, OLD.fingerprint);
END;
