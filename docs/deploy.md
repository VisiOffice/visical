# Deploying the VisiCal API

[`deploy/production`](../deploy/production) builds a static Linux binary locally, packages it into a minimal `scratch` container image on the target Docker host, runs it on the `kamal` network, and switches traffic through `kamal-proxy` with a zero-downtime health check on `/up`.

## Target host & reverse proxy

- **`VISICAL_REMOTE`**: SSH alias for the target Docker host (configured in `~/.ssh/config` on the deploying machine). Keep host addresses, jump hosts, and private network topology in your local SSH config rather than in git.
- **`VISICAL_PROXY_TLS`**:
  - `1` (default): `kamal-proxy` registers the route with `--tls` and terminates HTTPS directly.
  - `0`: `kamal-proxy` serves plain HTTP for `VISICAL_API_HOST`. Use this when a separate TLS-terminating reverse proxy (such as Caddy, nginx, or a load balancer) sits in front of `kamal-proxy`.
- **Plain HTTP behind an upstream TLS proxy**: VisiCal never derives public links, OIDC callbacks, or `Secure` cookie flags from the incoming request's scheme or `Host` header. All links come from `VISICAL_PUBLIC_URL`, `VISICAL_APP_URL`, and `VISICAL_ALT_APP_URLS`, and cookie `Secure`/`__Host-` attributes are controlled by `--production`. Only `X-Forwarded-For` is read, for per-IP rate limiting on `/api/v1/*`.

## Database (managed separately)

`deploy/production` intentionally does **not** create, upgrade, or restart Postgres. Keeping the database as a one-time host setup keeps routine API deploys stateless and non-destructive, and separates database credentials and backups from application releases.

One-time Postgres setup on the target host:

```bash
docker volume create visical-postgres

docker run -d \
  --name visical-db \
  --network kamal \
  --restart unless-stopped \
  -e POSTGRES_USER=visical \
  -e POSTGRES_DB=visical \
  -e POSTGRES_PASSWORD="$DB_PASS" \
  -v visical-postgres:/var/lib/postgresql/data \
  postgres:17

# Create the dedicated visical schema owned by the visical role
docker exec visical-db psql -U visical -d visical -c "CREATE SCHEMA IF NOT EXISTS visical AUTHORIZATION visical;"
```

Point `DATABASE_URL` at it with `search_path=visical`:

```text
postgres://visical:<password>@visical-db:5432/visical?sslmode=disable&search_path=visical
```

Configure a nightly `pg_dump -Fc -n visical` backup via `systemd` timer to `/var/backups/visical/` (for example retaining 14 days of dumps) and verify restores periodically with `pg_restore --list` or a scratch restore.

## Running a deploy

Supply secrets from your secret manager (never commit them):

```bash
VISICAL_REMOTE=my-cal-host \
VISICAL_PROXY_TLS=0 \
DATABASE_URL="postgres://visical:${DB_PASS}@visical-db:5432/visical?sslmode=disable&search_path=visical" \
VISICAL_ENCRYPTION_KEY="${ENCRYPTION_KEY}" \
./deploy/production
```

## Safe staging / pre-cut-over rehearsals

When deploying against a copied production database before DNS cut-over:

- Set **`VISICAL_DISABLE_BACKGROUND_JOBS=1`** so periodic reminders, workflows, webhook delivery retries, and calendar reconciliation do not run against copied bookings.
- Omit outbound delivery credentials (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `VISICAL_RESEND_API_KEY`, `VISICAL_TWILIO_*`, `VISICAL_MAIL_SECRET`) so email falls back to the no-op log sender.
- Set **`VISICAL_SKIP_PUBLIC_HEALTHCHECK=1`** so the script verifies `/api/v1/health` locally through `kamal-proxy` on the target host rather than hitting the old public DNS record.
