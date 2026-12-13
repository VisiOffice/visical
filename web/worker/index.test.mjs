import test from "node:test";
import assert from "node:assert/strict";
import worker from "./index.mjs";

const fakeEnv = {
  ASSETS: {
    async fetch(req) {
      return new Response(`asset:${new URL(req.url).pathname}`, {
        status: 200,
        headers: { "Content-Type": "text/html; charset=utf-8" },
      });
    },
  },
};

test("legacy app.visical.app GET redirects 301 to cal.visioffice.app preserving path and query", async () => {
  const res = await worker.fetch(
    new Request("https://app.visical.app/calendar?view=week&connected=google", { method: "GET" }),
    fakeEnv,
  );
  assert.equal(res.status, 301);
  assert.equal(
    res.headers.get("Location"),
    "https://cal.visioffice.app/calendar?view=week&connected=google",
  );
});

test("legacy app.visical.app HEAD redirects 301 and POST redirects 308", async () => {
  const headRes = await worker.fetch(
    new Request("https://app.visical.app/openings", { method: "HEAD" }),
    fakeEnv,
  );
  assert.equal(headRes.status, 301);
  assert.equal(headRes.headers.get("Location"), "https://cal.visioffice.app/openings");

  const postRes = await worker.fetch(
    new Request("https://app.visical.app/api/v1/events", { method: "POST", body: "{}" }),
    fakeEnv,
  );
  assert.equal(postRes.status, 308);
  assert.equal(postRes.headers.get("Location"), "https://cal.visioffice.app/api/v1/events");
});

test("cal.visioffice.app serves SPA assets with CSP allowing Mail embedding and /embed/* wildcard", async () => {
  const appRes = await worker.fetch(new Request("https://cal.visioffice.app/calendar"), fakeEnv);
  assert.equal(appRes.status, 200);
  assert.equal(await appRes.text(), "asset:/calendar");
  assert.equal(appRes.headers.get("Referrer-Policy"), "strict-origin-when-cross-origin");
  assert.equal(appRes.headers.get("X-Content-Type-Options"), "nosniff");
  assert.match(
    appRes.headers.get("Content-Security-Policy") || "",
    /frame-ancestors 'self' https:\/\/mail\.visioffice\.app/,
  );

  const embedRes = await worker.fetch(
    new Request("https://cal.visioffice.app/embed/robert/30min"),
    fakeEnv,
  );
  assert.equal(embedRes.status, 200);
  assert.match(embedRes.headers.get("Content-Security-Policy") || "", /frame-ancestors \*/);
});

test("cal.visioffice.app forwards /api/*, /oauth/*, and /.well-known/* to api.visical.app including Origin and Sec-Fetch-Site", async () => {
  const origFetch = globalThis.fetch;
  const seen = [];
  globalThis.fetch = async (url, init) => {
    seen.push({
      url: String(url),
      method: init?.method,
      origin: init?.headers?.get("Origin"),
      secFetchSite: init?.headers?.get("Sec-Fetch-Site"),
    });
    return new Response("ok", { status: 200 });
  };
  try {
    for (const p of [
      "/api/v1/health",
      "/auth/sso?return=%2Fcalendar",
      "/auth/callback?code=abc&state=xyz",
      "/auth/handoff?handoff_challenge=ch1&next=%2F",
      "/auth/backchannel-logout",
      "/oauth/authorize?client_id=abc",
      "/.well-known/oauth-authorization-server",
      "/openapi.yaml",
    ]) {
      const res = await worker.fetch(
        new Request(`https://cal.visioffice.app${p}`, {
          headers: {
            Origin: "https://cal.visioffice.app",
            "Sec-Fetch-Site": "same-origin",
          },
        }),
        fakeEnv,
      );
      assert.equal(res.status, 200);
    }
    assert.deepEqual(
      seen.map((s) => s.url),
      [
        "https://api.visical.app/api/v1/health",
        "https://api.visical.app/auth/sso?return=%2Fcalendar",
        "https://api.visical.app/auth/callback?code=abc&state=xyz",
        "https://api.visical.app/auth/handoff?handoff_challenge=ch1&next=%2F",
        "https://api.visical.app/auth/backchannel-logout",
        "https://api.visical.app/oauth/authorize?client_id=abc",
        "https://api.visical.app/.well-known/oauth-authorization-server",
        "https://api.visical.app/openapi.yaml",
      ],
    );
    for (const entry of seen) {
      assert.equal(entry.origin, "https://cal.visioffice.app");
      assert.equal(entry.secFetchSite, "same-origin");
    }
  } finally {
    globalThis.fetch = origFetch;
  }
});
