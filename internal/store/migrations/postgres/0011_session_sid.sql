-- Store OIDC session ID (sid) on browser sessions for Back-Channel Logout 1.0 (S6)
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS sid TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_sessions_sid ON sessions(sid);
ALTER TABLE web_sessions ADD COLUMN IF NOT EXISTS sid TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_web_sessions_sid ON web_sessions(owner_issuer, sid);
