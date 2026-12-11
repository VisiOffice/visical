# @visioffice/visical-client

Zero-dependency typed TypeScript client and HMAC-SHA256 webhook signature verifier for the [VisiCal](https://visical.app) Public API (`Apache-2.0`).

Works in Node 18+, Cloudflare Workers, Deno, Bun, and modern browsers using standard `fetch` and Web Crypto (`crypto.subtle`).

## Usage

```ts
import { VisiCalClient, verifyWebhookSignature } from "@visioffice/visical-client";

const client = new VisiCalClient({
  baseUrl: "https://api.visical.app",
  token: process.env.VISICAL_TOKEN!, // vcal_... personal token or vc_at_... OAuth token
});

const { calendars } = await client.listCalendars();
const { bookings, next_cursor, has_more } = await client.listBookings({ limit: 25 });

const created = await client.createEvent(
  {
    title: "Design Sync",
    start_utc: Math.floor(Date.now() / 1000) + 3600,
    end_utc: Math.floor(Date.now() / 1000) + 5400,
  },
  { idempotencyKey: "evt-design-sync-1" },
);

const valid = await verifyWebhookSignature({
  secret: process.env.VISICAL_WEBHOOK_SECRET!,
  header: request.headers.get("x-visical-signature") || "",
  payload: rawBody,
});
```
