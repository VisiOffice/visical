# S3 Issuer Migration: `https://app.visigrid.app` → `https://accounts.visioffice.app`

> **Do not run this SQL ahead of time.** The entire Visi suite switches its OIDC issuer together in phase S3. Running this before `VISICAL_OIDC_ISSUER` is flipped to `https://accounts.visioffice.app` will cause existing users signing in via `https://app.visigrid.app` to miss their `(issuer, subject)` lookup.

## Config audit

VisiCal reads its OIDC / trusted-auth issuer strictly from runtime configuration — nothing in the Go binary, deploy script, or frontend hard-codes `https://app.visigrid.app`:

- `cmd/visical/main.go`: `-oidc-issuer` / `VISICAL_OIDC_ISSUER`
- `internal/auth/auth.go`, `internal/auth/trusted.go`, `internal/server/trusted_auth.go`: use `m.cfg.OIDCIssuer` / `s.auth.Issuer()`
- `deploy/production`: passes caller-provided `VISICAL_OIDC_ISSUER` straight into the container (no hard-coded fallback)

## Tables storing the OIDC issuer

Across all migrations (`0001_init.sql` through `0010_calendar_prefs.sql` / Postgres `0009_calendar_prefs.sql`), only two tables store the identity issuer URL:

1. **`accounts.issuer`** (`UNIQUE(issuer, subject)`) — looked up on sign-in by `GetAccountByIssuerSubject`.
2. **`web_sessions.owner_issuer`** (`INDEX web_sessions_owner (owner_issuer, owner_subject)`) — used by `webauth` OIDC redirect sessions and `ClearAllSessions` ("Sign out everywhere").

All other tables (`sessions`, `schedules`, `event_types`, `bookings`, `slot_offers`, `native_calendars`, `calendar_events`, `connections`, `oauth_grants`, `oauth_access_tokens`, `oauth_refresh_tokens`, `webhooks`, `routing_forms`, `workflows`, `audit_log`) reference `account_id` / `owner_id`, so updating the two issuer columns preserves all user data, sessions, calendar connections, bookings, and OAuth grants.

## Pre-flight check (read-only)

Run inside the `visical` schema on `visigrid-production-db` before the cutover to confirm counts and verify no `(issuer, subject)` collision exists:

```sql
SET search_path TO visical;

-- 1. Count rows that will be updated
SELECT 'accounts' AS table_name, COUNT(*) AS rows_to_update
FROM accounts
WHERE issuer = 'https://app.visigrid.app'
UNION ALL
SELECT 'web_sessions' AS table_name, COUNT(*) AS rows_to_update
FROM web_sessions
WHERE owner_issuer = 'https://app.visigrid.app';

-- 2. Verify zero subject collisions on UNIQUE(issuer, subject) (must return 0 rows)
SELECT subject
FROM accounts
WHERE issuer = 'https://app.visigrid.app'
INTERSECT
SELECT subject
FROM accounts
WHERE issuer = 'https://accounts.visioffice.app';
```

## Migration SQL (PostgreSQL — `visical` schema)

Take a `pg_dump` backup first, then run atomically at the S3 cutover right as `VISICAL_OIDC_ISSUER` is switched from `https://app.visigrid.app` to `https://accounts.visioffice.app`:

```sql
BEGIN;

SET LOCAL search_path TO visical;

UPDATE accounts
SET issuer = 'https://accounts.visioffice.app',
    updated_at = EXTRACT(EPOCH FROM NOW())::BIGINT
WHERE issuer = 'https://app.visigrid.app';

UPDATE web_sessions
SET owner_issuer = 'https://accounts.visioffice.app'
WHERE owner_issuer = 'https://app.visigrid.app';

COMMIT;
```

## Migration SQL (SQLite — self-hosted deployments)

```sql
BEGIN IMMEDIATE;

UPDATE accounts
SET issuer = 'https://accounts.visioffice.app',
    updated_at = strftime('%s', 'now')
WHERE issuer = 'https://app.visigrid.app';

UPDATE web_sessions
SET owner_issuer = 'https://accounts.visioffice.app'
WHERE owner_issuer = 'https://app.visigrid.app';

COMMIT;
```

## Post-migration verification (read-only)

```sql
SET search_path TO visical;

SELECT issuer, COUNT(*) FROM accounts GROUP BY issuer;
SELECT owner_issuer, COUNT(*) FROM web_sessions GROUP BY owner_issuer;
```

## Cutover order for S3

1. Back up the `visical` schema on `visigrid-production-db`.
2. Run the pre-flight check above (confirm 0 collisions).
3. Run the `BEGIN ... COMMIT` migration SQL above.
4. Redeploy `api.visical.app` via `./deploy/production` with `VISICAL_OIDC_ISSUER=https://accounts.visioffice.app` (no frontend or Cloudflare Worker changes required).
5. Verify sign-in on `https://cal.visioffice.app` resolves the existing account rather than provisioning a new one.

## Rollback SQL (if S3 is reverted)

```sql
BEGIN;

SET LOCAL search_path TO visical;

UPDATE accounts
SET issuer = 'https://app.visigrid.app',
    updated_at = EXTRACT(EPOCH FROM NOW())::BIGINT
WHERE issuer = 'https://accounts.visioffice.app';

UPDATE web_sessions
SET owner_issuer = 'https://app.visigrid.app'
WHERE owner_issuer = 'https://accounts.visioffice.app';

COMMIT;
```
