-- OAuth 2.0 Authorization Server tables (Visi Mail & third-party apps).
-- All authorization codes, access tokens, refresh tokens, and client secrets
-- are stored exclusively as hashes (never plaintext).

CREATE TABLE IF NOT EXISTS oauth_clients (
    id                 TEXT    PRIMARY KEY,
    client_id          TEXT    NOT NULL UNIQUE,
    client_secret_hash TEXT    NOT NULL,
    name               TEXT    NOT NULL,
    redirect_uris_json TEXT    NOT NULL DEFAULT '[]',
    allowed_scopes     TEXT    NOT NULL DEFAULT 'calendar:read calendar:write',
    created_at         INTEGER NOT NULL,
    revoked_at         INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS oauth_grants (
    id           TEXT    PRIMARY KEY,
    account_id   TEXT    NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    client_id    TEXT    NOT NULL REFERENCES oauth_clients(client_id) ON DELETE CASCADE,
    scopes       TEXT    NOT NULL,
    last_used_at INTEGER NOT NULL DEFAULT 0,
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    revoked_at   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_oauth_grants_account ON oauth_grants (account_id, revoked_at);
CREATE INDEX IF NOT EXISTS idx_oauth_grants_acct_client ON oauth_grants (account_id, client_id, revoked_at);

CREATE TABLE IF NOT EXISTS oauth_auth_codes (
    id                    TEXT    PRIMARY KEY,
    code_hash             TEXT    NOT NULL UNIQUE,
    client_id             TEXT    NOT NULL REFERENCES oauth_clients(client_id) ON DELETE CASCADE,
    account_id            TEXT    NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    grant_id              TEXT    NOT NULL REFERENCES oauth_grants(id) ON DELETE CASCADE,
    redirect_uri          TEXT    NOT NULL,
    scopes                TEXT    NOT NULL,
    code_challenge        TEXT    NOT NULL,
    code_challenge_method TEXT    NOT NULL,
    expires_at            INTEGER NOT NULL,
    used_at               INTEGER NOT NULL DEFAULT 0,
    created_at            INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_oauth_codes_expires ON oauth_auth_codes (expires_at);

CREATE TABLE IF NOT EXISTS oauth_access_tokens (
    id         TEXT    PRIMARY KEY,
    token_hash TEXT    NOT NULL UNIQUE,
    grant_id   TEXT    NOT NULL REFERENCES oauth_grants(id) ON DELETE CASCADE,
    account_id TEXT    NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    client_id  TEXT    NOT NULL REFERENCES oauth_clients(client_id) ON DELETE CASCADE,
    scopes     TEXT    NOT NULL,
    expires_at INTEGER NOT NULL,
    revoked_at INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_oauth_at_grant ON oauth_access_tokens (grant_id);
CREATE INDEX IF NOT EXISTS idx_oauth_at_expires ON oauth_access_tokens (expires_at);

CREATE TABLE IF NOT EXISTS oauth_refresh_tokens (
    id                TEXT    PRIMARY KEY,
    token_hash        TEXT    NOT NULL UNIQUE,
    grant_id          TEXT    NOT NULL REFERENCES oauth_grants(id) ON DELETE CASCADE,
    account_id        TEXT    NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    client_id         TEXT    NOT NULL REFERENCES oauth_clients(client_id) ON DELETE CASCADE,
    scopes            TEXT    NOT NULL,
    expires_at        INTEGER NOT NULL,
    rotated_at        INTEGER NOT NULL DEFAULT 0,
    grace_until       INTEGER NOT NULL DEFAULT 0,
    grace_used_at     INTEGER NOT NULL DEFAULT 0,
    grace_payload_enc TEXT    NOT NULL DEFAULT '',
    revoked_at        INTEGER NOT NULL DEFAULT 0,
    created_at        INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_oauth_rt_grant ON oauth_refresh_tokens (grant_id);
CREATE INDEX IF NOT EXISTS idx_oauth_rt_expires ON oauth_refresh_tokens (expires_at);
