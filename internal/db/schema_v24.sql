-- Version 24: provider-neutral subtitles.
--
-- subtitles.provider, provider_ref: the subtitle provider a download came
-- from and its id there ('opensubtitles', the file id as text); '' for
-- files that did not come from a provider. Replaces opensubtitles_file_id.
--
-- subtitle_jobs.rejected: provider-qualified keys, ["opensubtitles:123"],
-- instead of bare OpenSubtitles file ids.
--
-- settings: subtitle_providers is the provider order and on/off state (the
-- OpenSubtitles provider is on when both the key and the user name were
-- stored); the quota moves to subtitle_quota.opensubtitles; the built-in
-- API key replaces the stored one. subtitle_login_needed = '1' marks a key
-- without a user name (the worker asks for a login).
ALTER TABLE subtitles ADD COLUMN provider TEXT NOT NULL DEFAULT '';
ALTER TABLE subtitles ADD COLUMN provider_ref TEXT NOT NULL DEFAULT '';
UPDATE subtitles SET provider = 'opensubtitles', provider_ref = CAST(opensubtitles_file_id AS TEXT)
    WHERE opensubtitles_file_id IS NOT NULL;
ALTER TABLE subtitles DROP COLUMN opensubtitles_file_id;

UPDATE subtitle_jobs SET rejected = COALESCE(
    (SELECT json_group_array('opensubtitles:' || CAST(value AS TEXT)) FROM json_each(subtitle_jobs.rejected)), '[]')
    WHERE rejected != '[]';

INSERT OR REPLACE INTO settings(key, value) VALUES('subtitle_providers',
    '[{"id":"opensubtitles","enabled":' ||
    CASE WHEN COALESCE((SELECT value FROM settings WHERE key = 'opensubtitles_api_key'), '') != ''
          AND COALESCE((SELECT value FROM settings WHERE key = 'opensubtitles_username'), '') != ''
         THEN 'true' ELSE 'false' END || '}]');
INSERT OR REPLACE INTO settings(key, value)
    SELECT 'subtitle_login_needed', '1'
    WHERE COALESCE((SELECT value FROM settings WHERE key = 'opensubtitles_api_key'), '') != ''
      AND COALESCE((SELECT value FROM settings WHERE key = 'opensubtitles_username'), '') = '';
UPDATE settings SET key = 'subtitle_quota.opensubtitles' WHERE key = 'subtitle_quota_state';
DELETE FROM settings WHERE key = 'opensubtitles_api_key';
