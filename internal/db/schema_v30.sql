-- Version 30: segments (intro, recap, credits, preview) per file, and the lookups done per source.
CREATE TABLE segments (file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
  source TEXT NOT NULL, kind TEXT NOT NULL, start_s REAL NOT NULL, end_s REAL, certain INTEGER NOT NULL);
CREATE INDEX segments_file ON segments(file_id);
CREATE TABLE segment_lookups (file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
  source TEXT NOT NULL, checked_at INTEGER NOT NULL, result TEXT NOT NULL, PRIMARY KEY(file_id, source));
