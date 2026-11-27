-- Version 17: app sessions. The native app signs in with a long-lived
-- bearer token that is a user session like a browser's, flagged app. An
-- app session expires 90 days after its last use (accounts.AppIdleTTL);
-- the other two kinds keep their rules.

ALTER TABLE user_sessions ADD COLUMN app INTEGER NOT NULL DEFAULT 0 CHECK (app IN (0, 1));
