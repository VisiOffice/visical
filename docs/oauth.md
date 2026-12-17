# VisiCal OAuth 2.0 & Calendar Integration API

This document specifies VisiCal's OAuth 2.0 Authorization Server and the scoped Calendar API endpoints called by **Visi Mail** and other first- or third-party integrations.

VisiCal acts as an OAuth 2.0 Authorization Server for one user's VisiCal account. Clients obtain scoped, refreshable, immediately revocable opaque tokens and make all calendar calls server-to-server.

---

## 1. Security & Trust Model

- **No shared master key.** Confidential OAuth clients have their own `client_id` (`vco_...`) and secret (`vcs_...`, stored SHA-256 hashed and compared in constant time). Public MCP / native clients register via RFC 7591 (`POST /oauth/register`) with `token_endpoint_auth_method: "none"` and mandatory PKCE `S256`.
- **No VisiGrid ID tokens as bearer credentials.** VisiCal rejects JWTs on `Authorization: Bearer`. Only VisiCal-issued OAuth access tokens (`vc_at_...`) and personal API tokens (`vcal_...`, fallback for self-hosters) are accepted.
- **No third-party cookies.** Consent runs same-origin on VisiCal's app origin (`https://cal.visioffice.app` hosted, or the self-hosted origin).
- **PKCE S256 required.** `code_challenge_method=S256` is mandatory; `plain` and missing challenges are rejected.
- **RFC 9207 `iss` parameter.** Included on both success and error authorization redirects.
- **Strict client authentication** on `/oauth/token` and `/oauth/revoke`: confidential clients must use HTTP Basic (`client_secret_basic`), public PKCE clients send `client_id` in the form body (`none`), and sending `client_secret` in the form body, JSON body, or query string is always rejected (`400 invalid_request`).

---

## 2. Discovery (RFC 8414)

Clients discover endpoints from a user-supplied VisiCal base URL (e.g. `https://cal.visioffice.app`, `https://visical.app`, or a self-hosted origin like `https://cal.example.com`):

```http
GET /.well-known/oauth-authorization-server
```

Response (`200 OK`):

```json
{
  "issuer": "https://cal.visioffice.app",
  "authorization_endpoint": "https://cal.visioffice.app/oauth/authorize",
  "token_endpoint": "https://cal.visioffice.app/oauth/token",
  "revocation_endpoint": "https://cal.visioffice.app/oauth/revoke",
  "registration_endpoint": "https://cal.visioffice.app/oauth/register",
  "response_types_supported": ["code"],
  "grant_types_supported": ["authorization_code", "refresh_token"],
  "token_endpoint_auth_methods_supported": ["client_secret_basic", "none"],
  "revocation_endpoint_auth_methods_supported": ["client_secret_basic", "none"],
  "code_challenge_methods_supported": ["S256"],
  "scopes_supported": ["automations:read", "automations:write", "bookings:propose", "bookings:read", "bookings:write", "calendar:read", "calendar:write", "profile:read", "scheduling:read", "scheduling:write"],
  "authorization_response_iss_parameter_supported": true
}
```

For remote **MCP (Model Context Protocol)** clients connecting to `POST /mcp`, VisiCal also exposes RFC 9728 Protected Resource Metadata at `GET /.well-known/oauth-protected-resource` (and `/.well-known/oauth-protected-resource/mcp`) and RFC 7591 Dynamic Client Registration for public PKCE clients at `POST /oauth/register`.

> **Hosted note:** Both `https://cal.visioffice.app/.well-known/oauth-authorization-server` and `https://visical.app/.well-known/oauth-authorization-server` return the discovery document with `issuer: "https://cal.visioffice.app"`, which is where the user's VisiCal browser session cookie lives.

---

## 3. Scopes

VisiCal exposes fine-grained, least-privilege scopes per resource domain:

| Scope | Grants access to |
|---|---|
| `profile:read` | Read the authenticated host's profile (`GET /api/v1/me`). |
| `calendar:read` | Read calendars, events (recurrences expanded), invitation status lookups & conflict checks, free slot calculation, and slot text formatting (`slots:format` is folded into `calendar:read`). |
| `calendar:write` | Create, update, and delete native calendars and calendar events, and RSVP to invitations or events. |
| `bookings:read` | Read bookings and attendee details. |
| `bookings:propose` | Create `pending_approval` bookings for host review and reschedule bookings. |
| `bookings:write` | Create confirmed bookings (implies `bookings:propose`), approve, decline, cancel, reschedule, and mark no-shows. |
| `scheduling:read` | Read availability schedules, event types, single-use links, and bookable resources. |
| `scheduling:write` | Create, update, and delete availability schedules, event types, single-use links, and bookable resources. |
| `automations:read` | Read routing forms, routing submissions, workflows, workflow runs, webhooks, and webhook deliveries. |
| `automations:write` | Create, update, and delete routing forms, workflows, and webhooks, and replay webhook deliveries. |

In addition, **`GET /api/v1/me`** is allowed by any valid OAuth access token (regardless of granted scopes) so clients can display `"Connected as <name> (<email>)"`.

Account-administration endpoints (Connected Apps `/api/v1/oauth/grants`, personal API tokens `/api/v1/tokens`, embed clients `/api/v1/clients`, custom domains, SMS credentials, calendar provider OAuth connections, audit/export, and account profile mutations) are **never** accessible to OAuth tokens (`403 insufficient_scope`).

Visi Mail requests: `calendar:read calendar:write`.

---

## 4. Token Formats & Lifetimes

| Artifact | Prefix | Storage | Lifetime | Notes |
|---|---|---|---|---|
| Authorization code | `vc_ac_` | SHA-256 hash | **60 seconds** | Single-use. Reusing a redeemed code revokes the entire grant and all issued tokens. |
| Access token | `vc_at_` | SHA-256 hash | **1 hour** (`3600` s) | Opaque Bearer token. Immediately invalidated when its grant is revoked. |
| Refresh token | `vc_rt_` | SHA-256 hash | **90 days** sliding | Single-use & rotating with a **10-second concurrent grace window**. |
| Personal API token (fallback) | `vcal_` | SHA-256 hash | Non-expiring until revoked | Simple fallback for self-hosters; sits alongside OAuth tokens. |

### Refresh Token Rotation & 10-Second Grace Window

Every `grant_type=refresh_token` call rotates the refresh token and returns a new `(access_token, refresh_token)` pair:

- **Within 10 seconds of rotation:** if the just-replaced refresh token is presented **once more** (for example, two concurrent requests in Visi Mail refreshing at the same instant), VisiCal returns the **exact same new `(access_token, refresh_token)` pair** with `200 OK`.
- **After 10 seconds** (or on a **3rd** use even inside the window): treated as token theft/replay. VisiCal immediately revokes the entire grant (all access tokens and refresh tokens) and returns `400 {"error": "invalid_grant"}`.

---

## 5. OAuth Flow

### 5.1 Registering a Confidential Client (Admin CLI)

Confidential OAuth clients (such as first-party suite apps) are registered with the VisiCal binary:

```bash
visical oauth-client create \
  --name "Visi Mail" \
  --redirect-uri "https://mail.visioffice.app/api/apps/oauth/callback" \
  --redirect-uri "http://localhost:8080/api/apps/oauth/callback" \
  --scopes "calendar:read calendar:write"
```

- Pass `--production` (or `VISICAL_PRODUCTION=1`) to disallow `http://localhost:*` redirect URIs.
- Redirect URIs are matched by **exact string equality** (no wildcards, no prefix matching).
- The command prints `client_id` and `client_secret` **once**; store `client_secret` in VisiPass (or your secret manager).
- Other commands: `visical oauth-client list` and `visical oauth-client revoke --client-id <vco_...>`.
- **First-party trusted suite clients:** pass the client's `client_id` in `VISICAL_OAUTH_TRUSTED_CLIENTS` (comma-separated, `--oauth-trusted-clients`). Only **confidential** clients (`client_secret_basic` + PKCE `S256`) listed there skip the interactive consent card, and only for `profile:read`, `calendar:read`, and `calendar:write` (elevated scopes still require consent). The grant is still created per user and remains visible and revocable in Settings → Connected Apps.

### 5.2 Authorization Request

Redirect the user's browser to `authorization_endpoint`:

```text
GET /oauth/authorize
  ?response_type=code
  &client_id=vco_...
  &redirect_uri=https%3A%2F%2Fmail.visioffice.app%2Fapi%2Fapps%2Foauth%2Fcallback
  &scope=calendar%3Aread+calendar%3Awrite
  &state=<opaque-csrf-token>
  &code_challenge=<BASE64URL(SHA256(code_verifier))>
  &code_challenge_method=S256
  [&prompt=none|consent]
```

Behavior:
1. If `client_id` is unknown/revoked or `redirect_uri` does not exactly match a registered URI (or uses `http://` in production), VisiCal renders a `400 Bad Request` error page directly and **never redirects** to `redirect_uri`.
2. If `response_type`, `code_challenge`, `code_challenge_method` (`S256` only), `prompt` (must be omitted, `none`, or `consent`), or `scope` is invalid, VisiCal redirects to `redirect_uri` with `error`, `error_description`, `state`, and `iss`.
3. If the browser is not signed into VisiCal:
   - Normally: redirects to VisiCal sign-in (`/?next=/oauth/authorize?...` in headless/local mode, or `/auth/login?return=/oauth/authorize?...` in OIDC redirect mode) and returns to `/oauth/authorize` after sign-in.
   - With **`prompt=none`**: in suite `trusted` mode, if no suite SSO quick check has run yet in the cooldown window, VisiCal runs one silent `/auth/sso` round-trip so a browser already signed in on another suite app links silently without ever having visited VisiCal. If still signed out (or already checked), VisiCal redirects immediately to `redirect_uri` with `error=login_required`, `state`, and `iss` (never renders a sign-in page, never loops).
4. **Consent:**
   - First connection (or after revocation): shows the consent card — unless the client is a configured confidential trusted suite client (`VISICAL_OAUTH_TRUSTED_CLIENTS`) requesting only `profile:read`, `calendar:read`, and/or `calendar:write`, in which case VisiCal creates the active grant and immediately redirects with a code.
   - Re-authorizing the same client with the **same or fewer scopes**: skips the consent card and immediately redirects with a fresh code (unless `prompt=consent` is passed).
   - Requesting **additional scopes** not yet granted (or elevated scopes on a trusted client): shows the consent card again.
   - With **`prompt=none`**: if consent would be required, VisiCal never renders a consent page and immediately redirects to `redirect_uri` with `error=consent_required`, `state`, and `iss`.
   - **Top-level navigation required:** `/oauth/authorize` sets `X-Frame-Options: DENY` and session cookies use `SameSite=Lax`, so silent `prompt=none` linking must use a top-level redirect rather than a hidden iframe.
5. **Callback redirect (success):**
   ```text
   302 Found
   Location: <redirect_uri>?code=vc_ac_...&state=<state>&iss=https%3A%2F%2Fcal.visioffice.app
   ```
6. **Callback redirect (denied / error):**
   ```text
   302 Found
   Location: <redirect_uri>?error=access_denied&error_description=...&state=<state>&iss=https%3A%2F%2Fcal.visioffice.app
   ```
   Clients **must** verify that `iss` equals the discovered `issuer` and `state` matches the original transaction.

### 5.3 Token Exchange & Refresh

```http
POST /oauth/token
Authorization: Basic base64(client_id + ":" + client_secret)
Content-Type: application/x-www-form-urlencoded
```

**Authorization code grant:**
```text
grant_type=authorization_code&code=vc_ac_...&redirect_uri=...&code_verifier=...
```

**Refresh token grant:**
```text
grant_type=refresh_token&refresh_token=vc_rt_...[&scope=calendar:read]
```

Response (`200 OK`, `Cache-Control: no-store`):
```json
{
  "access_token": "vc_at_...",
  "token_type": "Bearer",
  "expires_in": 3600,
  "refresh_token": "vc_rt_...",
  "scope": "calendar:read calendar:write"
}
```

Errors:
- `400 {"error": "invalid_request", ...}` — missing params, non-form Content-Type, or `client_secret` sent in body/query.
- `401 {"error": "invalid_client", ...}` — missing or wrong HTTP Basic credentials.
- `400 {"error": "invalid_grant", ...}` — bad/expired/reused code, PKCE mismatch, redirect_uri mismatch, or revoked/expired/replayed refresh token.
- `400 {"error": "invalid_scope", ...}` — refresh requested a scope outside the original grant.
- `429 {"error": "rate_limit_exceeded", ...}` — per-client rate limit exceeded (`Retry-After` header set).

### 5.4 Revocation (RFC 7009)

Called by Visi Mail when a user disconnects VisiCal:

```http
POST /oauth/revoke
Authorization: Basic base64(client_id + ":" + client_secret)
Content-Type: application/x-www-form-urlencoded

token=vc_rt_...
```

Accepts either an access token (`vc_at_...`) or a refresh token (`vc_rt_...`). Immediately revokes the entire grant (all access and refresh tokens). Always returns `200 OK` `{"revoked": true}` for unknown or already-revoked tokens per RFC 7009.

Users can also revoke any connected app immediately in VisiCal under **Settings → Connected apps** (`GET /api/v1/oauth/grants`, `DELETE /api/v1/oauth/grants/{id}`).

---

## 6. API Authentication & Error Contract

Pass the OAuth access token on every API call:

```http
Authorization: Bearer vc_at_...
```

All API errors return JSON with a stable `error` code:

```json
{
  "error": "invalid_token",
  "error_description": "access token is invalid, expired, or revoked"
}
```

| HTTP Status | `error` | Meaning for Visi Mail |
|---|---|---|
| `401` | `invalid_token` | Access token is expired, revoked, or malformed. Refresh **once** via `POST /oauth/token`; if refresh returns `invalid_grant`, mark disconnected and ask the user to reconnect. |
| `403` | `insufficient_scope` | Token lacks the required scope (`calendar:read` or `calendar:write`), or attempted a non-calendar endpoint. `WWW-Authenticate` includes the required scope. |
| `400` | *(descriptive message)* | Validation error in query parameters or JSON body. |
| `404` | *(descriptive message)* | Resource/event/calendar not found for this account. |

---

## 7. API Endpoints for Visi Mail

All endpoints below are rooted at the VisiCal API/app origin (e.g. `https://cal.visioffice.app`).

### 7.1 Who am I

- **Endpoint:** `GET /api/v1/me`
- **Scope:** any valid OAuth token (`calendar:read` or `calendar:write`)

Response (`200 OK`):
```json
{
  "id": "acc_...",
  "issuer": "https://app.visigrid.app",
  "subject": "...",
  "slug": "robert",
  "email": "robert@example.com",
  "name": "Robert",
  "timezone": "America/Chicago",
  "time_format": "12h",
  "created_at": 1765300000,
  "updated_at": 1765300000
}
```

Use `email` and `name` to display `"Connected as Robert (robert@example.com)"`.

---

### 7.2 Events in a time range (Agenda drawer)

- **Endpoint:** `GET /api/v1/events`
- **Scope:** `calendar:read`

Query parameters:

| Parameter | Required | Format / Default |
|---|---|---|
| `start` | No | RFC 3339 timestamp (`2026-07-06T00:00:00Z`) or Unix seconds. Defaults to start of today (UTC). |
| `end` | No | RFC 3339 or Unix seconds. Defaults to `start + 31 days`. Max window: 366 days. |
| `calendar_id` | No | Filter to one calendar ID. Omit for all of the person's native and connected calendars. |

Behavior:
- Expands recurring `RRULE` events server-side across `[start, end]`, excluding `EXDATE`s and `RECURRENCE-ID` single-occurrence overrides so modified occurrences never duplicate the master slot.
- Returns events sorted by `start_utc`, then `end_utc`.

Response (`200 OK`):
```json
{
  "start_utc": 1783296000,
  "end_utc": 1785974400,
  "events": [
    {
      "id": "cev_abc_1783353600",
      "event_id": "cev_abc",
      "uid": "weekly-sync-99@example.com",
      "recurrence_id": "",
      "calendar_source": "native",
      "calendar_id": "ncal_123",
      "calendar_name": "Personal",
      "calendar_color": "#14b8a6",
      "title": "Weekly Sync",
      "description": "Agenda notes",
      "location": "Room B",
      "meeting_url": "https://meet.google.com/abc-defg-hij",
      "start_utc": 1783353600,
      "end_utc": 1783357200,
      "all_day": false,
      "timezone": "America/Chicago",
      "rrule": "FREQ=WEEKLY;COUNT=3",
      "recurring": true,
      "status": "confirmed",
      "busy": "busy",
      "organizer_name": "Sarah",
      "organizer_email": "sarah@partner.io",
      "attendees": [
        { "name": "Robert", "email": "robert@example.com", "rsvp": "accepted" }
      ],
      "rsvp_status": "accepted"
    }
  ]
}
```

- Single-occurrence overrides carry `recurrence_id` (e.g. `"20260713T160000Z"`) and share the parent's `uid`.
- Pure native events without an external iCalendar UID expose `"<event_id>@visical"` as `uid`.

---

### 7.3 Find an invite by UID (and optional RECURRENCE-ID)

- **Endpoint:** `GET /api/v1/invites/lookup`
- **Scope:** `calendar:read`

Query parameters:

| Parameter | Required | Description |
|---|---|---|
| `uid` | **Yes** | RFC 5545 `UID` from the invitation `.ics`. |
| `recurrence_id` | No | RFC 5545 `RECURRENCE-ID` string (e.g. `20260713T160000Z`) when checking a single occurrence of a recurring invite. |

Response when found (`200 OK`):
```json
{
  "found": true,
  "uid": "weekly-sync-99@example.com",
  "recurrence_id": "20260713T160000Z",
  "event_id": "cev_override",
  "rsvp_status": "accepted",
  "calendar_id": "ncal_123",
  "calendar_name": "Personal",
  "calendar_color": "#14b8a6",
  "event": { "...full CalendarEvent object..." }
}
```

Response when not yet on the calendar (`200 OK`):
```json
{
  "found": false,
  "uid": "weekly-sync-99@example.com",
  "recurrence_id": "20260713T160000Z",
  "rsvp_status": "needs_action",
  "series_found": true,
  "series_event_id": "cev_parent",
  "series_rsvp_status": "accepted"
}
```

(`series_found`, `series_event_id`, and `series_rsvp_status` are included only when `recurrence_id` was requested, no single-occurrence override exists yet, and the parent recurring series is already on the calendar.)

> **Optional conflict check:** VisiMail can also call `POST /api/v1/invites/ingest` (`calendar:read`) with `{"ics": "<raw .ics>"}` to parse an invitation, check existing RSVP status, and return any overlapping calendar events or VisiCal bookings in `conflicts[]` without saving anything.

---

### 7.3a Save a pending invite, update, or cancellation

- **Endpoint:** `POST /api/v1/invites`
- **Scope:** `calendar:write`
- **Auth:** Standard VisiCal OAuth 2.0 Bearer access token (`calendar:write`) or personal API token / browser session.

Saves an incoming `.ics` invitation directly onto the user's calendar as pending (`rsvp_status: "needs_action"`), applies organizer updates, or applies cancellations.

Request body:
```json
{
  "ics": "BEGIN:VCALENDAR\r\nMETHOD:REQUEST\r\nBEGIN:VEVENT\r\nUID:meeting-42@example.com\r\nSEQUENCE:0\r\nDTSTAMP:20260710T120000Z\r\nDTSTART:20260713T160000Z\r\nDTEND:20260713T170000Z\r\nSUMMARY:Design Sync\r\nORGANIZER;CN=Sarah:mailto:sarah@partner.io\r\nEND:VEVENT\r\nEND:VCALENDAR",
  "calendar_id": ""
}
```

Parameters:
- `ics` (**required**): Raw RFC 5545 `VCALENDAR` payload (`METHOD:REQUEST` or `METHOD:CANCEL`).
- `calendar_id` (optional): Target native calendar ID. Defaults to the person's default native calendar.

Behavior:
- **New `METHOD:REQUEST`:** Saves the event keyed by `UID` (or `UID#rec:<RECURRENCE-ID>` for a single occurrence of a recurring series) with `rsvp_status: "needs_action"`, `status: "confirmed"`, `busy: "busy"`, and returns `action: "created"`.
- **Duplicate invite:** Sending the same invite again (same `SEQUENCE` and same `DTSTAMP`) leaves one event untouched and returns `action: "unchanged"`.
- **Organizer update (`METHOD:REQUEST` for an existing key):**
  - Applied only when `SEQUENCE` is higher than the stored `sequence`, or when `SEQUENCE` is equal and `DTSTAMP` is later than the stored `dtstamp_utc`.
  - Updates time, title, location, description, meeting link, and attendees.
  - If the time (`start_utc`, `end_utc`, or `all_day`) changed, resets `rsvp_status` to `"needs_action"`. Otherwise preserves the existing answer.
  - Older `SEQUENCE` (or equal `SEQUENCE` with earlier `DTSTAMP`) is not applied and returns `action: "ignored"`.
- **Cancellation (`METHOD:CANCEL`):**
  - Series cancel (`RECURRENCE-ID` absent) marks the event `status: "cancelled"`, `busy: "free"`.
  - Single-occurrence cancel (`RECURRENCE-ID` present) excludes that occurrence from the parent series's `EXDATE` list and marks a single-occurrence override row `status: "cancelled"`, `busy: "free"`.
  - Cancelled events remain visible on the calendar (struck through) until the person deletes them, and do not count as busy conflicts.

Response (`200 OK`):
```json
{
  "event_id": "cev_01abc...",
  "action": "created",
  "current_rsvp": "needs_action",
  "conflicts": [
    {
      "title": "Existing Standup",
      "start_utc": 1783958400,
      "end_utc": 1783960200,
      "source": "native"
    }
  ]
}
```

`action` is one of `"created"`, `"updated"`, `"cancelled"`, `"unchanged"`, or `"ignored"`.

---

### 7.4 RSVP to an invitation (with RECURRENCE-ID safety)

- **Endpoint:** `POST /api/v1/invites/rsvp`
- **Scope:** `calendar:write`

Accepts **either** the raw `.ics` attachment **or** structured fields keyed by `uid` (and optional `recurrence_id`):

**Option A — Raw `.ics` (recommended when Mail has the invite attachment):**
```json
{
  "ics": "BEGIN:VCALENDAR\r\n...UID:weekly-sync-99@example.com\r\nRECURRENCE-ID:20260713T160000Z\r\n...",
  "status": "accepted",
  "calendar_id": ""
}
```

**Option B — Structured JSON by `uid` (+ optional `recurrence_id`):**
```json
{
  "uid": "weekly-sync-99@example.com",
  "recurrence_id": "20260713T160000Z",
  "status": "tentative",
  "title": "Weekly Sync (moved)",
  "start_utc": 1783965600,
  "end_utc": 1783969200,
  "timezone": "UTC",
  "organizer_name": "Sarah",
  "organizer_email": "sarah@partner.io",
  "calendar_id": ""
}
```

Parameters:
- `status` (**required**): `"accepted"`, `"tentative"`, or `"declined"`.
- `calendar_id` (optional): target native calendar ID; defaults to the account's default native calendar.
- When using Option B for an event that is **already** on the calendar (or an occurrence of a parent series already on the calendar), `title`, `start_utc`, `end_utc`, and organizer fields are optional and default from the stored event. When adding a brand-new event without `ics`, `start_utc` and `end_utc` are required.

Behavior:
- Upserts the event into the user's calendar if it isn't there yet (using key `<uid>` for normal/series events and `<uid>#rec:<recurrence_id>` for single-occurrence overrides).
- When `recurrence_id` is present, adds that occurrence's original timestamp to the parent series's `EXDATE` list and stores the override as its own non-recurring row so the parent series is **never overwritten or duplicated**.
- Sets `busy: "free"` on `"declined"` and `status: "tentative"` on `"tentative"`.
- **iTIP REPLY:** VisiCal builds the RFC 5545 `METHOD:REPLY` payload (`reply_ics`, preserving `UID`, `RECURRENCE-ID`, `SEQUENCE`, and `PARTSTAT`) and returns it together with `organizer_email` and `reply_subject` so **Visi Mail** sends the iTIP reply email from the user's own mailbox.

Response (`200 OK`):
```json
{
  "event": { "...saved CalendarEvent..." },
  "rsvp_status": "accepted",
  "organizer_email": "sarah@partner.io",
  "reply_subject": "Accepted: Weekly Sync (moved)",
  "reply_ics": "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n...METHOD:REPLY\r\n...RECURRENCE-ID:20260713T160000Z\r\n..."
}
```

> Existing events already known by VisiCal `event_id` can also be updated via `POST /api/v1/events/{id}/rsvp` (`calendar:write`) with `{"status": "accepted" | "tentative" | "declined"}`.

#### VisiCal → VisiMail reply hook (when answered in VisiCal)

VisiCal never sends iTIP reply email itself. When a user answers a native email-invite event inside VisiCal (`POST /api/v1/events/{id}/rsvp`), VisiCal saves the answer locally and — when both `VISICAL_MAIL_URL` and `VISICAL_MAIL_SECRET` are configured — calls VisiMail to send the iTIP `METHOD:REPLY` from the user's mailbox:

- **Endpoint called by VisiCal:** `POST {VISICAL_MAIL_URL}/api/calendar/invite-reply`
- **Headers:**
  - `Content-Type: application/json`
  - `Authorization: Bearer <VISICAL_MAIL_SECRET>` (required: the same value as VisiMail's `VMAIL_VISICAL_SECRET`, at least 32 characters. VisiMail trusts the issuer and subject below only with it, and only for its own issuer and existing members. Without the secret VisiCal never calls.)
  - `X-Visi-Issuer`: the signed-in account's OIDC issuer (e.g. `https://accounts.visioffice.app`)
  - `X-Visi-Subject`: the signed-in account's OIDC `sub`
  - `X-Visi-Email`: the signed-in account's email address
- **Request body:**
```json
{
  "uid": "meeting-42@example.com",
  "recurrence_id": "",
  "status": "accepted"
}
```
- **Expected VisiMail response:** any `2xx` HTTP status means VisiMail accepted and sent the organizer reply (`organizer_notified: true`).
- **Failure / unconfigured fallback:** If `VISICAL_MAIL_URL` or `VISICAL_MAIL_SECRET` is unset, or VisiMail returns a non-`2xx` / network error, VisiCal still saves the RSVP and returns `organizer_notified: false` with `notice: "Saved. The organizer wasn't told; answer from the email in VisiMail."` so the UI displays that message.

---

### 7.5 Free slots ("Offer times" in compose)

- **Endpoint:** `GET /api/v1/slots/free`
- **Scope:** `calendar:read`

Computes open time slots against the person's working-hours schedule and all busy calendars (native main calendars, connected Google/Microsoft calendars, and active VisiCal bookings) using VisiCal's availability engine, and returns both structured intervals and a ready-to-paste formatted text block.

Query parameters:

| Parameter | Required | Format / Default |
|---|---|---|
| `start` | No | RFC 3339 or Unix seconds. Defaults to start of today in `timezone`. |
| `end` | No | RFC 3339 or Unix seconds. Defaults to `start + 7 days`. Max window: 60 days. |
| `duration_min` | No | Slot length in minutes (`5`–`480`). Default `30`. |
| `step_min` | No | Grid step in minutes (`5`–`240`). Defaults to `min(duration_min, 30)`. |
| `timezone` | No | IANA timezone for formatting (e.g. `America/Chicago`). Defaults to the account's timezone. |
| `use_24h` | No | `1`/`true` or `0`/`false`. Defaults to the account's `time_format`. |
| `event_type_id` | No | Optional event type ID; uses its schedule/buffers and appends one-click booking links to `text` and `markdown`. |
| `limit` | No | Max slots included in the formatted `text`/`markdown` block (`1`–`200`). Default `20`. |

Response (`200 OK`):
```json
{
  "start_utc": 1783296000,
  "end_utc": 1783900800,
  "duration_min": 30,
  "timezone": "America/Chicago",
  "slots": [
    { "start_utc": 1783346400, "end_utc": 1783348200 },
    { "start_utc": 1783348200, "end_utc": 1783350000 }
  ],
  "text": "- Mon, Jul 6 9:00 AM–9:30 AM (CDT)\n- Mon, Jul 6 9:30 AM–10:00 AM (CDT)",
  "markdown": "- Mon, Jul 6 9:00 AM–9:30 AM (CDT)\n- Mon, Jul 6 9:30 AM–10:00 AM (CDT)",
  "count": 2
}
```

> **Formatting specific user-picked slots:** If the user selects a subset of slots in Mail's compose picker, Mail can also call `POST /api/v1/slots/format` (`calendar:read`) with `{"slots": [{"start_utc": ..., "end_utc": ...}], "timezone": "...", "use_24h": false, "event_type_id": ""}` to receive `{"text": "...", "markdown": "...", "count": N}`.

---

### 7.6 Create an event

- **Endpoint:** `POST /api/v1/events`
- **Scope:** `calendar:write`

Request body:
```json
{
  "calendar_id": "",
  "title": "Design Review",
  "description": "Walk through OAuth consent card",
  "location": "Video call",
  "meeting_url": "https://meet.google.com/abc-defg-hij",
  "start_utc": 1783353600,
  "end_utc": 1783357200,
  "all_day": false,
  "timezone": "America/Chicago",
  "rrule": "",
  "busy": "busy",
  "status": "confirmed",
  "attendees": [
    { "name": "Sarah", "email": "sarah@partner.io", "rsvp": "needs_action" }
  ]
}
```

- `title`, `start_utc`, and `end_utc` (`end_utc > start_utc`) are required.
- `calendar_id` defaults to the user's default native calendar; passing a connected Google or Microsoft calendar ID creates the event directly on that external calendar as well.
- Returns `201 Created` with the created `CalendarEvent` JSON.
- Update (`PATCH /api/v1/events/{id}`) and delete (`DELETE /api/v1/events/{id}[?occurrence_start=<unix>]`) also require `calendar:write`.
