-- Version 22: default audio and subtitle language per profile.
--
-- profiles.audio_language: ISO 639-1 code, '' = the original audio.
-- profiles.subtitle_mode: 'off', 'always' or 'foreign' (only when the audio
-- is not in subtitle_language). profiles.subtitle_language: ISO 639-1 code,
-- '' when the mode is off.
--
-- track_choices: the audio and subtitle language a profile picked for a
-- title (the movie, or the series for an episode), stored as languages so
-- they apply to every file and episode of the title.
ALTER TABLE profiles ADD COLUMN audio_language TEXT NOT NULL DEFAULT '';
ALTER TABLE profiles ADD COLUMN subtitle_mode TEXT NOT NULL DEFAULT 'off' CHECK (subtitle_mode IN ('off', 'always', 'foreign'));
ALTER TABLE profiles ADD COLUMN subtitle_language TEXT NOT NULL DEFAULT '';

CREATE TABLE track_choices (
    profile_id        INTEGER NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    title_id          INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    audio_language    TEXT NOT NULL DEFAULT '',
    subtitle_language TEXT NOT NULL DEFAULT '',
    updated_at        INTEGER NOT NULL,
    PRIMARY KEY (profile_id, title_id)
);
