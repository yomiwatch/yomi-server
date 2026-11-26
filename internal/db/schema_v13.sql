-- Version 13: a browser session can be confirmed with the user's own
-- password (POST /web/me/confirm-password). Until confirmed_until (unix
-- seconds; 0: never confirmed) the session may change the household and
-- lock TVs. A session that ends takes its confirmation with it.
ALTER TABLE user_sessions ADD COLUMN confirmed_until INTEGER NOT NULL DEFAULT 0;
