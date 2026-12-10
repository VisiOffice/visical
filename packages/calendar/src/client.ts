export interface VisiCalClientOptions {
  /** Base URL of VisiCal API (e.g. "https://api.visical.app" or "" for same-origin proxy) */
  apiBaseUrl?: string;
  /** Optional Bearer token (for cross-origin or product-to-VisiCal calls; omit when using session cookies) */
  authToken?: string;
}

export async function vcFetch<T>(
  opts: VisiCalClientOptions,
  path: string,
  init: RequestInit = {},
): Promise<T> {
  const base = (opts.apiBaseUrl || "").replace(/\/$/, "");
  const headers = new Headers(init.headers);
  if (init.body && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }
  if (opts.authToken) {
    headers.set("Authorization", `Bearer ${opts.authToken}`);
  }
  const res = await fetch(`${base}${path}`, {
    ...init,
    headers,
    credentials: opts.authToken ? "omit" : "include",
  });
  const text = await res.text();
  const data = text ? JSON.parse(text) : {};
  if (!res.ok) {
    throw new Error(data?.error || `HTTP ${res.status}`);
  }
  return data as T;
}

export function detectLocalTZ(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

export function formatShortTime(utcSec: number, tz: string, hour12 = true): string {
  try {
    return new Intl.DateTimeFormat(undefined, {
      timeZone: tz,
      hour: "numeric",
      minute: "2-digit",
      hour12,
    }).format(new Date(utcSec * 1000));
  } catch {
    return "";
  }
}

export function formatShortDate(utcSec: number, tz: string): string {
  try {
    return new Intl.DateTimeFormat(undefined, {
      timeZone: tz,
      weekday: "short",
      month: "short",
      day: "numeric",
    }).format(new Date(utcSec * 1000));
  } catch {
    return "";
  }
}
