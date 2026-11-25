-- Version 10: a pairing code can be bound to the TV that asked for it. The
-- TV sends the hash of a secret only it knows (directly, or through Yomi
-- Connect); exchanging the code then requires that secret, so someone who
-- only saw the code on screen cannot take the TV's place. NULL: not bound
-- (codes from older TVs), exchanged as before.
ALTER TABLE pairing_codes ADD COLUMN secret_hash TEXT;
