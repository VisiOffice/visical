const apiOrigin = "https://api.visical.app";
const canonicalAppHost = "cal.visioffice.app";
const legacyAppHost = "app.visical.app";

function forwardToBackend(request, path, search = "") {
  const target = new URL(apiOrigin);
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
    const value = request.headers.get(key);
    if (value !== null) headers.set(key, value);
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

export default {
  async fetch(request, env) {
    const url = new URL(request.url);

    // Permanently redirect the legacy app.visical.app host to cal.visioffice.app,
    // preserving path and query string (301 for GET/HEAD, 308 otherwise).
    if (url.hostname.toLowerCase() === legacyAppHost) {
      const dest = new URL(url.toString());
      dest.protocol = "https:";
      dest.hostname = canonicalAppHost;
      const status = request.method === "GET" || request.method === "HEAD" ? 301 : 308;
      return new Response(null, {
        status,
        headers: {
          Location: dest.toString(),
          "Cache-Control": "public, max-age=3600",
        },
      });
    }

    if (
      url.pathname.startsWith("/api/") ||
      url.pathname.startsWith("/auth/") ||
      url.pathname.startsWith("/oauth/") ||
      url.pathname === "/mcp" ||
      url.pathname === "/.well-known/oauth-authorization-server" ||
      url.pathname === "/.well-known/oauth-protected-resource" ||
      url.pathname === "/.well-known/oauth-protected-resource/mcp" ||
      url.pathname === "/openapi.yaml"
    ) {
      return forwardToBackend(request, url.pathname, url.search);
    }

    const asset = await env.ASSETS.fetch(request);
    const res = new Response(asset.body, asset);
    // Cloudflare Turnstile requires origin referrer so challenges.cloudflare.com can verify the allowed hostname.
    res.headers.set("Referrer-Policy", "strict-origin-when-cross-origin");
    res.headers.set("X-Content-Type-Options", "nosniff");

    // Allow iframe embedding on /embed/* everywhere, and allow Visi Mail (mail.visioffice.app) to embed the app.
    // OAuth consent routes (/oauth/*) bypass this block and send strict X-Frame-Options: DENY from Go.
    const frameAncestors = url.pathname.startsWith("/embed/")
      ? "*"
      : "'self' https://mail.visioffice.app";
    res.headers.set(
      "Content-Security-Policy",
      `default-src 'self'; script-src 'self' 'unsafe-inline' https://challenges.cloudflare.com; frame-src https://challenges.cloudflare.com; connect-src 'self' https://challenges.cloudflare.com; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src 'self' https://fonts.gstatic.com; img-src 'self' data: blob: https:; object-src 'none'; base-uri 'none'; frame-ancestors ${frameAncestors}; form-action 'self'`,
    );
    if (url.pathname === "/" || url.pathname === "/index.html") {
      res.headers.set("Cache-Control", "no-store");
    }
    return res;
  },
};
