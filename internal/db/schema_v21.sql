-- Version 21: subtitles.
--
-- subtitles: the subtitle files of a media file (sidecar, downloaded,
-- corrected). fingerprint is the size and mtime of a file Yomi wrote, so a
-- file someone else replaced since is never removed. stored_reason says why
-- a download is in Yomi's data folder instead of next to the video:
-- name_taken or not_writable ("" otherwise).
--
-- subtitle_jobs: the per file/language work list of the subtitle worker.
--
-- subtitle_orphans: files Yomi wrote for subtitles whose record is gone
-- (also when the record went with its media file: cascades fire triggers),
-- with their fingerprint. The subtitle worker removes these files and
-- empties the list.
--
-- files.sub_langs: the languages of the embedded non-forced text subtitle
-- tracks, ",nl,en," (ISO 639-1; "" for none), NULL until the scanner or the
-- upgrade task "file_sub_langs" has read the probe. files.video_width: the
-- width of the video, to find the played file (the widest) in SQL. Both are
-- for the admin list, which finds titles without subtitles in SQL.
CREATE TABLE subtitles (
    id                    INTEGER PRIMARY KEY AUTOINCREMENT,
    file_id               INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    kind                  TEXT NOT NULL CHECK (kind IN ('sidecar', 'download', 'corrected')),
    path                  TEXT NOT NULL UNIQUE,
    language              TEXT NOT NULL DEFAULT '',
    forced                INTEGER NOT NULL DEFAULT 0,
    written_by_yomi       INTEGER NOT NULL DEFAULT 0,
    origin_id             INTEGER REFERENCES subtitles(id) ON DELETE SET NULL,
    opensubtitles_file_id INTEGER,
    status                TEXT NOT NULL DEFAULT 'unchecked' CHECK (status IN ('unchecked', 'in_sync', 'corrected', 'rejected', 'out_of_sync')),
    correction            TEXT NOT NULL DEFAULT '',
    score                 REAL,
    checked_mtime         INTEGER NOT NULL DEFAULT 0,
    created_at            INTEGER NOT NULL DEFAULT 0,
    fingerprint           TEXT NOT NULL DEFAULT '',
    stored_reason         TEXT NOT NULL DEFAULT ''
);
CREATE INDEX subtitles_file_language ON subtitles(file_id, language);
CREATE INDEX subtitles_kind_status ON subtitles(kind, status);
CREATE INDEX subtitles_origin_id ON subtitles(origin_id);

CREATE TABLE subtitle_jobs (
    file_id     INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    language    TEXT NOT NULL,
    tries       INTEGER NOT NULL DEFAULT 0,
    last_try    INTEGER NOT NULL DEFAULT 0,
    next_try    INTEGER NOT NULL DEFAULT 0,
    last_result TEXT NOT NULL DEFAULT '',
    rejected    TEXT NOT NULL DEFAULT '[]',
    PRIMARY KEY (file_id, language)
);
CREATE INDEX subtitle_jobs_next_try ON subtitle_jobs(next_try);

CREATE TABLE subtitle_orphans (
    path        TEXT PRIMARY KEY,
    fingerprint TEXT NOT NULL DEFAULT ''
);

CREATE TRIGGER subtitles_orphan AFTER DELETE ON subtitles
WHEN OLD.written_by_yomi = 1
BEGIN
    INSERT OR REPLACE INTO subtitle_orphans(path, fingerprint) VALUES (OLD.path, OLD.fingerprint);
END;

ALTER TABLE files ADD COLUMN sub_langs TEXT;
ALTER TABLE files ADD COLUMN video_width INTEGER;
