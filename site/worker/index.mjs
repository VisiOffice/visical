const appOrigin = "https://app.visical.app";
const apiOrigin = "https://api.visical.app";

// Must stay aligned with internal/server/slugs.go so marketing routes never collide with user slugs.
const RESERVED_FIRST_SEGMENTS = new Set([
  "_astro",
  "about",
  "admin",
  "api",
  "app",
  "assets",
  "auth",
  "billing",
  "blog",
  "book",
  "booking",
  "bookings",
  "calendar",
  "changelog",
  "cli",
  "compare",
  "contact",
  "dashboard",
  "docs",
  "download",
  "embed",
  "favicon.ico",
  "favicon.svg",
  "features",
  "health",
  "help",
  "legal",
  "login",
  "logout",
  "mcp",
  "og-image.png",
  "open-source",
  "openapi.yaml",
  "pricing",
  "privacy",
  "public",
  "roadmap",
  "robots.txt",
  "security",
  "self-host",
  "settings",
  "setup",
  "signin",
  "signup",
  "sitemap.xml",
  "slots",
  "static",
  "status",
  "support",
  "teams",
  "terms",
  "visical",
  "visioffice",
  "vs",
  "webhooks",
  "well-known",
]);

function proxyTo(origin, request, path, search = "") {
  const target = new URL(origin);
  target.pathname = path;
  target.search = search;

  const headers = new Headers();
  for (const key of [
    "Cookie",
    "Authorization",
    "Origin",
    "Content-Type",
    "Accept",
    "X-Goog-Channel-ID",
    "X-Goog-Channel-Token",
    "X-Goog-Resource-State",
  ]) {
    const val = request.headers.get(key);
    if (val !== null) headers.set(key, val);
  }

  return fetch(target, {
    method: request.method,
    headers,
    body: request.method === "GET" || request.method === "HEAD" ? undefined : request.body,
    redirect: "manual",
    cache: "no-store",
    duplex: "half",
  });
}

function isRootBookingPath(pathname) {
  const parts = pathname.split("/").filter(Boolean);
  if (parts.length === 3 && parts[0] === "embed") return true;
  if (parts.length === 3 && parts[0] === "bookings" && (parts[1] === "cancel" || parts[1] === "reschedule")) {
    return true;
  }
  if (
    parts.length === 2 &&
    !parts[0].includes(".") &&
    !RESERVED_FIRST_SEGMENTS.has(parts[0].toLowerCase())
  ) {
    return true;
  }
  if (
    parts.length === 1 &&
    !parts[0].includes(".") &&
    !RESERVED_FIRST_SEGMENTS.has(parts[0].toLowerCase())
  ) {
    return true;
  }
  return false;
}

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    const pathname = url.pathname;

    // 1. Forward API, Auth, and OpenAPI directly to api.visical.app (same-origin for root booking links).
    if (pathname.startsWith("/api/") || pathname.startsWith("/auth/") || pathname === "/openapi.yaml") {
      return proxyTo(apiOrigin, request, pathname, url.search);
    }

    // 2. Forward Vite SPA assets (/assets/*) needed by root booking pages to app.visical.app.
    // Astro marketing assets live under /_astro/* so there is zero collision.
    if (pathname.startsWith("/assets/")) {
      return proxyTo(appOrigin, request, pathname, url.search);
    }

    // 3. Serve root host profile pages, event booking pages, embeds, and cancel/reschedule pages
    // from the app SPA while keeping clean visical.app/<host> and visical.app/<host>/<event> URLs.
    if (isRootBookingPath(pathname)) {
      const resp = await proxyTo(appOrigin, request, pathname, url.search);
      const out = new Response(resp.body, resp);
      out.headers.set("Referrer-Policy", "no-referrer");
      out.headers.set("X-Content-Type-Options", "nosniff");
      out.headers.set("Cache-Control", "no-store");
      const frameAncestors = pathname.startsWith("/embed/") ? "*" : "'none'";
      out.headers.set(
        "Content-Security-Policy",
        `default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src 'self' https://fonts.gstatic.com; img-src 'self' data: blob: https:; object-src 'none'; base-uri 'none'; frame-ancestors ${frameAncestors}; form-action 'self'`,
      );
      return out;
    }

    // 4. Everything else is served from Astro static marketing assets.
    const asset = await env.ASSETS.fetch(request);
    const res = new Response(asset.body, asset);
    res.headers.set("Referrer-Policy", "no-referrer");
    res.headers.set("X-Content-Type-Options", "nosniff");
    return res;
  },
};
