const appOrigin = "https://cal.visioffice.app";
const apiOrigin = "https://api.visical.app";

// Must stay aligned with internal/server/slugs.go so marketing routes never collide with user slugs.
const RESERVED_FIRST_SEGMENTS = new Set([
  "_astro",
  "about",
  "admin",
  "agents",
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
  "calendars",
  "changelog",
  "cli",
  "compare",
  "contact",
  "dashboard",
  "developers",
  "docs",
  "download",
  "embed",
  "event-types",
  "favicon.ico",
  "favicon.svg",
  "features",
  "health",
  "help",
  "legal",
  "login",
  "logout",
  "mcp",
  "oauth",
  "og-image.png",
  "open-source",
  "openapi.yaml",
  "openings",
  "pricing",
  "privacy",
  "public",
  "resources",
  "roadmap",
  "robots.txt",
  "route",
  "schedules",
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
  "t",
  "teams",
  "terms",
  "visical",
  "visioffice",
  "vs",
  "webhooks",
  "well-known",
  "workflows",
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
    "Sec-Fetch-Site",
    "Content-Type",
    "Accept",
    "X-Goog-Channel-ID",
    "X-Goog-Channel-Token",
    "X-Goog-Resource-State",
    "Idempotency-Key",
    "X-Request-Id",
    "Mcp-Session-Id",
    "MCP-Protocol-Version",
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
  if (parts.length === 3 && (parts[0] === "embed" || parts[0] === "route" || parts[0] === "t")) return true;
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

async function fetchBookingMeta(pathname) {
  const parts = pathname.split("/").filter(Boolean);
  let apiPath = null;
  let kind = null;
  if (parts.length === 3 && parts[0] === "route") {
    apiPath = `/api/v1/public/routing/${encodeURIComponent(parts[1])}/${encodeURIComponent(parts[2])}`;
    kind = "routing";
  } else if (parts.length === 1 && !parts[0].includes(".") && !RESERVED_FIRST_SEGMENTS.has(parts[0].toLowerCase())) {
    apiPath = `/api/v1/public/hosts/${encodeURIComponent(parts[0])}`;
    kind = "host";
  } else if (
    parts.length === 2 &&
    !parts[0].includes(".") &&
    !RESERVED_FIRST_SEGMENTS.has(parts[0].toLowerCase())
  ) {
    apiPath = `/api/v1/public/events/${encodeURIComponent(parts[0])}/${encodeURIComponent(parts[1])}`;
    kind = "event";
  } else {
    return null;
  }

  try {
    const res = await fetch(`${apiOrigin}${apiPath}`, {
      headers: { Accept: "application/json" },
      signal: AbortSignal.timeout(1500),
    });
    if (!res.ok) return null;
    const data = await res.json();
    const ownerName = (data.owner_name || parts[0]).trim();
    const branding = data.branding || {};
    const hide = Boolean(branding.hide_branding);
    const suffix = hide ? "" : " | VisiCal";

    if (kind === "routing") {
      const form = data.form || {};
      const formName = (form.name || parts[2]).trim();
      const desc = (form.description || "").trim() || `Submit ${formName} with ${ownerName}.`;
      return {
        title: `${formName} — ${ownerName}${suffix}`,
        description: desc,
        siteName: hide ? ownerName : "VisiCal",
        canonicalUrl: `https://visical.app/route/${encodeURIComponent(parts[1])}/${encodeURIComponent(form.slug || parts[2])}`,
      };
    }

    if (kind === "host") {
      const welcome = (branding.welcome_message || "").trim();
      const count = Array.isArray(data.event_types) ? data.event_types.length : 0;
      const fallbackDesc =
        count > 0
          ? `Choose a meeting type and pick an open time with ${ownerName}.`
          : `Book a time with ${ownerName}.`;
      return {
        title: `${ownerName} — Book a time${suffix}`,
        description: welcome || fallbackDesc,
        siteName: hide ? ownerName : "VisiCal",
        canonicalUrl: `https://visical.app/${encodeURIComponent(data.owner_slug || parts[0])}`,
      };
    }

    const et = data.event_type || {};
    const eventName = (et.name || parts[1]).trim();
    const dur = et.duration_min ? ` (${et.duration_min} min)` : "";
    const desc =
      (et.description || "").trim() ||
      (branding.welcome_message || "").trim() ||
      `Book a ${et.duration_min ? `${et.duration_min}-minute ` : ""}${eventName} with ${ownerName}.`;
    return {
      title: `${eventName}${dur} — ${ownerName}${suffix}`,
      description: desc,
      siteName: hide ? ownerName : "VisiCal",
      canonicalUrl: `https://visical.app/${encodeURIComponent(parts[0])}/${encodeURIComponent(et.slug || parts[1])}`,
    };
  } catch {
    return null;
  }
}

function applyMetaToResponse(response, meta) {
  if (!meta || typeof HTMLRewriter === "undefined") return response;
  return new HTMLRewriter()
    .on("title", {
      element(el) {
        el.setInnerContent(meta.title);
      },
    })
    .on('meta[name="description"]', {
      element(el) {
        el.setAttribute("content", meta.description);
      },
    })
    .on('meta[property="og:site_name"]', {
      element(el) {
        el.setAttribute("content", meta.siteName);
      },
    })
    .on('meta[property="og:url"]', {
      element(el) {
        el.setAttribute("content", meta.canonicalUrl);
      },
    })
    .on('meta[property="og:title"]', {
      element(el) {
        el.setAttribute("content", meta.title);
      },
    })
    .on('meta[property="og:description"]', {
      element(el) {
        el.setAttribute("content", meta.description);
      },
    })
    .on('meta[name="twitter:title"]', {
      element(el) {
        el.setAttribute("content", meta.title);
      },
    })
    .on('meta[name="twitter:description"]', {
      element(el) {
        el.setAttribute("content", meta.description);
      },
    })
    .transform(response);
}

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    const pathname = url.pathname;

    // 1. Forward API, Auth, OAuth, MCP, and OpenAPI directly to api.visical.app (same-origin for root booking links).
    if (
      pathname.startsWith("/api/") ||
      pathname.startsWith("/auth/") ||
      pathname.startsWith("/oauth/") ||
      pathname === "/mcp" ||
      pathname === "/.well-known/oauth-authorization-server" ||
      pathname === "/.well-known/oauth-protected-resource" ||
      pathname === "/.well-known/oauth-protected-resource/mcp" ||
      pathname === "/openapi.yaml"
    ) {
      return proxyTo(apiOrigin, request, pathname, url.search);
    }

    // 2. Forward Vite SPA assets (/assets/*) needed by root booking pages to cal.visioffice.app.
    // Astro marketing assets live under /_astro/* so there is zero collision.
    if (pathname.startsWith("/assets/")) {
      return proxyTo(appOrigin, request, pathname, url.search);
    }

    // 3. Serve root host profile pages, event booking pages, embeds, and cancel/reschedule pages
    // from the app SPA while keeping clean visical.app/<host> and visical.app/<host>/<event> URLs.
    if (isRootBookingPath(pathname)) {
      const shouldRewriteMeta = request.method === "GET";
      const [resp, meta] = await Promise.all([
        proxyTo(appOrigin, request, pathname, url.search),
        shouldRewriteMeta ? fetchBookingMeta(pathname) : Promise.resolve(null),
      ]);
      const baseResp = new Response(resp.body, resp);
      baseResp.headers.set("Referrer-Policy", "no-referrer");
      baseResp.headers.set("X-Content-Type-Options", "nosniff");
      baseResp.headers.set("Cache-Control", "no-store");
      const frameAncestors = pathname.startsWith("/embed/") ? "*" : "'none'";
      baseResp.headers.set(
        "Content-Security-Policy",
        `default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src 'self' https://fonts.gstatic.com; img-src 'self' data: blob: https:; object-src 'none'; base-uri 'none'; frame-ancestors ${frameAncestors}; form-action 'self'`,
      );
      const ct = (baseResp.headers.get("Content-Type") || "").toLowerCase();
      if (meta && ct.includes("text/html")) {
        return applyMetaToResponse(baseResp, meta);
      }
      return baseResp;
    }

    // 4. Everything else is served from Astro static marketing assets.
    const asset = await env.ASSETS.fetch(request);
    const res = new Response(asset.body, asset);
    res.headers.set("Referrer-Policy", "no-referrer");
    res.headers.set("X-Content-Type-Options", "nosniff");
    return res;
  },
};
