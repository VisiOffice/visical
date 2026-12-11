const apiOrigin = "https://api.visical.app";

function forwardToBackend(request, path, search = "") {
  const target = new URL(apiOrigin);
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

    if (
      url.pathname.startsWith("/api/") ||
      url.pathname.startsWith("/auth/") ||
      url.pathname.startsWith("/oauth/") ||
      url.pathname === "/.well-known/oauth-authorization-server" ||
      url.pathname === "/openapi.yaml"
    ) {
      return forwardToBackend(request, url.pathname, url.search);
    }

    const asset = await env.ASSETS.fetch(request);
    const res = new Response(asset.body, asset);
    // Cloudflare Turnstile requires origin referrer so challenges.cloudflare.com can verify the allowed hostname.
    res.headers.set("Referrer-Policy", "strict-origin-when-cross-origin");
    res.headers.set("X-Content-Type-Options", "nosniff");

    // Allow iframe embedding exclusively on /embed/* routes; lock down the host app.
    const frameAncestors = url.pathname.startsWith("/embed/") ? "*" : "'none'";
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
