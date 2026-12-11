export type OAuthScope =
  | "profile:read"
  | "calendar:read"
  | "calendar:write"
  | "bookings:read"
  | "bookings:propose"
  | "bookings:write"
  | "scheduling:read"
  | "scheduling:write"
  | "automations:read"
  | "automations:write";

export interface VisiCalClientOptions {
  baseUrl: string;
  token?: string;
  fetch?: typeof globalThis.fetch;
}

export interface RequestOptions {
  idempotencyKey?: string;
  requestId?: string;
  signal?: AbortSignal;
}

export interface PaginationParams {
  limit?: number;
  cursor?: string;
}

export interface PaginatedMeta {
  has_more?: boolean;
  next_cursor?: string;
}

export interface Account {
  id: string;
  slug: string;
  email: string;
  name: string;
  timezone: string;
  welcome_message?: string;
  brand_color?: string;
  booking_theme?: "auto" | "light" | "dark";
  hide_branding?: boolean;
  logo_url?: string;
  time_format?: "12h" | "24h";
}

export interface UnifiedCalendar {
  id: string;
  source: "native" | "google" | "microsoft" | "caldav";
  provider: "native" | "google" | "microsoft" | "caldav";
  connection_id?: string;
  external_id?: string;
  account_email?: string;
  name: string;
  color?: string;
  timezone?: string;
  is_default?: boolean;
  visible: boolean;
  check_conflicts: boolean;
  write_bookings: boolean;
  feed_url?: string;
  created_at: number;
  updated_at: number;
}

export interface EventAttendee {
  email: string;
  name?: string;
  status?: "needs_action" | "accepted" | "tentative" | "declined";
}

export interface CalendarEvent {
  id: string;
  calendar_id: string;
  calendar_source: string;
  title: string;
  description?: string;
  location?: string;
  meeting_url?: string;
  start_utc: number;
  end_utc: number;
  all_day?: boolean;
  timezone?: string;
  rrule?: string;
  busy?: "busy" | "free";
  status?: string;
  rsvp_status?: string;
  attendees?: EventAttendee[];
}

export interface CreateEventInput {
  calendar_id?: string;
  title: string;
  description?: string;
  location?: string;
  meeting_url?: string;
  start_utc: number;
  end_utc: number;
  all_day?: boolean;
  timezone?: string;
  rrule?: string;
  busy?: "busy" | "free";
  attendees?: EventAttendee[];
}

export interface Booking {
  id: string;
  event_type_id: string;
  status: "confirmed" | "pending_approval" | "cancelled" | "declined" | "no_show";
  start_utc: number;
  end_utc: number;
  invitee_name: string;
  invitee_email: string;
  invitee_timezone: string;
  notes?: string;
  meeting_url?: string;
  external_ref?: string;
  created_at: number;
}

export interface CreateBookingInput {
  event_type_id: string;
  start_utc: number;
  invitee_name: string;
  invitee_email: string;
  invitee_timezone?: string;
  notes?: string;
  external_ref?: string;
  guests?: string[];
  answers?: Record<string, string>;
  single_use_token?: string;
}

export interface Webhook {
  id: string;
  owner_type: string;
  owner_id: string;
  url: string;
  secret?: string;
  events: string[];
  active: boolean;
  created_at: number;
  updated_at: number;
}

export interface WebhookDelivery {
  id: string;
  webhook_id: string;
  event_type: string;
  payload_json: string;
  status: "pending" | "delivered" | "failed" | "exhausted";
  attempts: number;
  last_status_code: number;
  last_error?: string;
  next_retry_at?: number;
  created_at: number;
  delivered_at?: number;
}

export class VisiCalAPIError extends Error {
  readonly status: number;
  readonly errorCode: string;
  readonly requestId?: string;
  readonly retryAfter?: number;

  constructor(
    message: string,
    opts: { status: number; errorCode: string; requestId?: string; retryAfter?: number },
  ) {
    super(message);
    this.name = "VisiCalAPIError";
    this.status = opts.status;
    this.errorCode = opts.errorCode;
    this.requestId = opts.requestId;
    this.retryAfter = opts.retryAfter;
  }
}

export class VisiCalClient {
  private readonly baseUrl: string;
  private readonly token?: string;
  private readonly fetchImpl: typeof globalThis.fetch;

  constructor(opts: VisiCalClientOptions) {
    this.baseUrl = opts.baseUrl.replace(/\/+$/, "");
    this.token = opts.token;
    this.fetchImpl = opts.fetch ?? globalThis.fetch.bind(globalThis);
  }

  private async request<T>(
    method: string,
    path: string,
    opts?: {
      query?: object;
      body?: unknown;
      req?: RequestOptions;
    },
  ): Promise<T> {
    const url = new URL(this.baseUrl + path);
    if (opts?.query) {
      for (const [k, v] of Object.entries(opts.query as Record<string, unknown>)) {
        if (v !== undefined && v !== null && v !== "") {
          url.searchParams.set(k, String(v));
        }
      }
    }
    const headers: Record<string, string> = { Accept: "application/json" };
    if (this.token) {
      headers.Authorization = `Bearer ${this.token}`;
    }
    if (opts?.body !== undefined) {
      headers["Content-Type"] = "application/json";
    }
    if (opts?.req?.idempotencyKey) {
      headers["Idempotency-Key"] = opts.req.idempotencyKey;
    }
    if (opts?.req?.requestId) {
      headers["X-Request-Id"] = opts.req.requestId;
    }

    const res = await this.fetchImpl(url.toString(), {
      method,
      headers,
      body: opts?.body !== undefined ? JSON.stringify(opts.body) : undefined,
      signal: opts?.req?.signal,
    });

    const text = await res.text();
    let parsed: Record<string, unknown> = {};
    if (text) {
      try {
        parsed = JSON.parse(text) as Record<string, unknown>;
      } catch {
        // non-JSON fallback
      }
    }
    if (!res.ok) {
      const retryRaw = res.headers.get("retry-after");
      throw new VisiCalAPIError(
        String(parsed.error || parsed.error_description || `HTTP ${res.status}`),
        {
          status: res.status,
          errorCode: String(parsed.error_code || parsed.error || "error"),
          requestId: (parsed.request_id as string | undefined) || res.headers.get("x-request-id") || undefined,
          retryAfter: retryRaw ? Number(retryRaw) : undefined,
        },
      );
    }
    return parsed as T;
  }

  getMe(req?: RequestOptions): Promise<Account> {
    return this.request<Account>("GET", "/api/v1/me", { req });
  }

  listCalendars(req?: RequestOptions): Promise<{ calendars: UnifiedCalendar[] }> {
    return this.request("GET", "/api/v1/calendars", { req });
  }

  listEvents(
    params?: PaginationParams & { start?: string | number; end?: string | number; calendar_id?: string },
    req?: RequestOptions,
  ): Promise<{ start_utc: number; end_utc: number; events: CalendarEvent[] } & PaginatedMeta> {
    return this.request("GET", "/api/v1/events", { query: params, req });
  }

  createEvent(input: CreateEventInput, req?: RequestOptions): Promise<CalendarEvent> {
    return this.request("POST", "/api/v1/events", { body: input, req });
  }

  updateEvent(id: string, input: Partial<CreateEventInput>, req?: RequestOptions): Promise<CalendarEvent> {
    return this.request("PATCH", `/api/v1/events/${encodeURIComponent(id)}`, { body: input, req });
  }

  deleteEvent(id: string, opts?: { occurrence_start?: number }, req?: RequestOptions): Promise<{ deleted: boolean }> {
    return this.request("DELETE", `/api/v1/events/${encodeURIComponent(id)}`, { query: opts, req });
  }

  rsvpEvent(
    id: string,
    status: "accepted" | "tentative" | "declined",
    req?: RequestOptions,
  ): Promise<CalendarEvent> {
    return this.request("POST", `/api/v1/events/${encodeURIComponent(id)}/rsvp`, { body: { status }, req });
  }

  getFreeSlots(
    params?: { start?: string | number; end?: string | number; duration_min?: number; timezone?: string },
    req?: RequestOptions,
  ): Promise<{ slots: Array<{ start_utc: number; end_utc: number }>; formatted_text?: string }> {
    return this.request("GET", "/api/v1/slots/free", { query: params, req });
  }

  listBookings(
    params?: PaginationParams & { status?: string; resource_id?: string },
    req?: RequestOptions,
  ): Promise<{ bookings: Booking[] } & PaginatedMeta> {
    return this.request("GET", "/api/v1/bookings", { query: params, req });
  }

  createBooking(input: CreateBookingInput, req?: RequestOptions): Promise<Booking> {
    return this.request("POST", "/api/v1/bookings", { body: input, req });
  }

  approveBooking(id: string, req?: RequestOptions): Promise<Booking> {
    return this.request("POST", `/api/v1/bookings/${encodeURIComponent(id)}/approve`, { req });
  }

  declineBooking(id: string, req?: RequestOptions): Promise<Booking> {
    return this.request("POST", `/api/v1/bookings/${encodeURIComponent(id)}/decline`, { req });
  }

  cancelBooking(id: string, reason?: string, req?: RequestOptions): Promise<Booking> {
    return this.request("POST", `/api/v1/bookings/${encodeURIComponent(id)}/cancel`, {
      body: reason ? { reason } : {},
      req,
    });
  }

  rescheduleBooking(id: string, startUTC: number, reason?: string, req?: RequestOptions): Promise<Booking> {
    return this.request("POST", `/api/v1/bookings/${encodeURIComponent(id)}/reschedule`, {
      body: { start_utc: startUTC, ...(reason ? { reason } : {}) },
      req,
    });
  }

  listWebhooks(req?: RequestOptions): Promise<{ webhooks: Webhook[] }> {
    return this.request("GET", "/api/v1/webhooks", { req });
  }

  createWebhook(
    input: { url: string; events?: string[]; resource_id?: string },
    req?: RequestOptions,
  ): Promise<Webhook> {
    return this.request("POST", "/api/v1/webhooks", { body: input, req });
  }

  deleteWebhook(id: string, req?: RequestOptions): Promise<{ deleted: boolean }> {
    return this.request("DELETE", `/api/v1/webhooks/${encodeURIComponent(id)}`, { req });
  }

  testWebhook(id: string, req?: RequestOptions): Promise<WebhookDelivery> {
    return this.request("POST", `/api/v1/webhooks/${encodeURIComponent(id)}/test`, { req });
  }

  listWebhookDeliveries(
    webhookId: string,
    params?: PaginationParams,
    req?: RequestOptions,
  ): Promise<{ deliveries: WebhookDelivery[] } & PaginatedMeta> {
    return this.request("GET", `/api/v1/webhooks/${encodeURIComponent(webhookId)}/deliveries`, {
      query: params,
      req,
    });
  }

  replayWebhookDelivery(deliveryId: string, req?: RequestOptions): Promise<WebhookDelivery> {
    return this.request("POST", `/api/v1/webhooks/deliveries/${encodeURIComponent(deliveryId)}/replay`, { req });
  }
}

/**
 * Verifies a VisiCal `X-VisiCal-Signature` header (`t=<unix>,v1=<hex>`) using
 * constant-time HMAC-SHA256 comparison and a replay window (default 300 seconds).
 */
export async function verifyWebhookSignature(opts: {
  secret: string;
  header: string;
  payload: string | Uint8Array;
  toleranceSec?: number;
  nowSec?: number;
}): Promise<boolean> {
  const { secret, header, payload, toleranceSec = 300 } = opts;
  if (!secret || !header) return false;

  let ts = 0;
  let sig = "";
  for (const part of header.split(",")) {
    const idx = part.indexOf("=");
    if (idx === -1) continue;
    const k = part.slice(0, idx).trim();
    const v = part.slice(idx + 1).trim();
    if (k === "t") ts = Number(v);
    if (k === "v1") sig = v;
  }
  if (!Number.isFinite(ts) || ts <= 0 || !sig) return false;

  const now = opts.nowSec ?? Math.floor(Date.now() / 1000);
  if (Math.abs(now - ts) > toleranceSec) return false;

  const enc = new TextEncoder();
  const key = await crypto.subtle.importKey(
    "raw",
    enc.encode(secret),
    { name: "HMAC", hash: "SHA-256" },
    false,
    ["sign"],
  );
  const prefix = enc.encode(`${ts}.`);
  const bodyBytes = typeof payload === "string" ? enc.encode(payload) : payload;
  const msg = new Uint8Array(prefix.length + bodyBytes.length);
  msg.set(prefix, 0);
  msg.set(bodyBytes, prefix.length);

  const macBuf = new Uint8Array(await crypto.subtle.sign("HMAC", key, msg));
  const expectedHex = Array.from(macBuf)
    .map((b) => b.toString(16).padStart(2, "0"))
    .join("");

  if (sig.length !== expectedHex.length) return false;
  let diff = 0;
  for (let i = 0; i < sig.length; i++) {
    diff |= sig.charCodeAt(i) ^ expectedHex.charCodeAt(i);
  }
  return diff === 0;
}
