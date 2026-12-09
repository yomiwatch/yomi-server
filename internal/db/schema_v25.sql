-- Version 25: OpenSubtitles is on by default. It works without an account
-- (a few downloads a day), so a new server finds subtitles at once; the
-- admin can switch it off under Settings → Subtitles.
UPDATE settings SET value = '[{"id":"opensubtitles","enabled":true}]'
WHERE key = 'subtitle_providers' AND value = '[{"id":"opensubtitles","enabled":false}]';
