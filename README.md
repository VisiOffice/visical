# VisiCal

Open-source scheduling for the [Visi](https://visioffice.app) suite: booking links, Slots (drag across open times and paste into email), embeddable booking components, and full API / CLI / MCP agent parity.

## License & Open Source Commitment

- The **VisiCal server, Odin availability core, CLI/MCP, and web dashboard** (`cmd/`, `internal/`, `core/`, `web/`, `site/`) are licensed under the **GNU Affero General Public License v3.0 (AGPL-3.0)**. See [LICENSE](LICENSE).
- The **embeddable client SDK packages** (`packages/booking` → `@visioffice/booking`, `packages/calendar` → `@visioffice/calendar`) are licensed under the **Apache License 2.0** so third-party and suite apps can embed them without copyleft restrictions. See [packages/booking/LICENSE](packages/booking/LICENSE) and [packages/calendar/LICENSE](packages/calendar/LICENSE).

- **No Contributor License Agreement (CLA):** Contributors retain copyright to their contributions. There is no mechanism to relicense VisiCal as closed source later.
- **Meant for real production self-hosting:** One small binary, pure-Go SQLite out of the box (Postgres optional for hosted scale), site URL configured at runtime (never baked in at build time), and zero feature paywalls in the open codebase.

## Architecture

- **`core/` (Odin → WebAssembly):** Pure, deterministic availability engine (weekly schedules, date overrides, DST-aware local-time slot generation, buffers, notice, horizon, daily limits, busy-interval subtraction). Compiled once to `visical_core.wasm` and shared by both the Go server (`wazero`) and the browser.
- **`cmd/visical` & `internal/` (Go):** Single binary serving HTTP API (`api/openapi.yaml`), SQLite/Postgres storage, calendar integrations, built-in owner sign-in + OIDC (`VisiOffice/webauth`), scoped agent tokens, webhooks, CLI (`visical cli`), and MCP server (`visical mcp`).
- **`packages/booking/` (`@visioffice/booking`, Apache-2.0):** Small, themeable, accessible React `<Booking>` component built on `@ui-sdk/react` for embedding in other products and websites.
- **`packages/calendar/` (`@visioffice/calendar`, Apache-2.0):** Lightweight inbox embeds (`<InviteCard>`, `<AgendaDrawer>`, `<SlotsPicker>`) plus lazy-loadable full `<CalendarWorkspace>` (`@visioffice/calendar/workspace`).
- **`web/` (React + Vite + `@ui-sdk/react`):** Host dashboard (`app.visical.app`) with schedules, event types, resources, bookings, Slots week view, and agent tokens, plus standalone booking pages (`visical.app/<host>/<event>`).

## Quick Start (Self-Hosted)

```bash
# Build the Odin WASM core (requires Odin dev-2026-12; run ./scripts/setup-odin.sh once)
./scripts/build-core.sh

# Run the Go server with SQLite (creates ./visical.db automatically)
go run ./cmd/visical serve --addr :8080 --public-url http://localhost:8080

# Or run the CLI / MCP server
go run ./cmd/visical cli --help
go run ./cmd/visical mcp
```

## Development

```bash
# Test Odin availability core natively
./scripts/odin.sh test core

# Rebuild WASM core + run Go test suite (core, store, API, CLI/MCP parity)
./scripts/build-core.sh
go test ./...

# Frontend & embeddable booking component
pnpm install
pnpm --filter @visioffice/booking build
pnpm --filter @visioffice/calendar build
pnpm --filter @visical/web dev
```

## Production Deployment

See [docs/deploy.md](docs/deploy.md) for deploying the Go API container with [`deploy/production`](deploy/production) (`VISICAL_REMOTE`, `VISICAL_PROXY_TLS=0` behind a TLS-terminating proxy, dedicated Postgres setup, and safe pre-cut-over rehearsals).
