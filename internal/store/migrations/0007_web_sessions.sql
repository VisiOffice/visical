-- Browser sessions for VisiGrid sign-in (webauth), so a deploy or restart
-- doesn't sign everyone out. id is webauth's session ID: a hash of the cookie
-- value, never the value itself. Timestamps are UTC Unix nanoseconds.
CREATE TABLE IF NOT EXISTS web_sessions (
    id            TEXT    PRIMARY KEY,
    owner_issuer  TEXT    NOT NULL,
    owner_subject TEXT    NOT NULL,
    email         TEXT    NOT NULL DEFAULT '',
    name          TEXT    NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    expires_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS web_sessions_owner ON web_sessions (owner_issuer, owner_subject);
CREATE INDEX IF NOT EXISTS web_sessions_expires ON web_sessions (expires_at);
