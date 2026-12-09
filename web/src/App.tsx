import React, { useEffect, useState } from "react";
import { Button } from "@ui-sdk/react/button";
import { Tabs, TabsList, TabsPanel, TabsTab } from "@ui-sdk/react/tabs";
import { Booking } from "@visical/booking";
import {
  apiFetch,
  type Account,
  type AgentToken,
  type AuditItem,
  type BookingItem,
  type ConnectionItem,
  type CustomDomainItem,
  type EventType,
  type ResourceItem,
  type ScheduleItem,
  type WebhookItem,
} from "./api";
import { CalendarsTab } from "./components/CalendarsTab";
import { PublicManageBooking } from "./components/PublicManageBooking";
import { SchedulesTab } from "./components/SchedulesTab";
import { SlotsTab } from "./components/SlotsTab";

type TabKey = "event-types" | "slots" | "bookings" | "calendars" | "schedules" | "resources" | "agents";

function parsePublicRoute(pathname: string) {
  const parts = pathname.split("/").filter(Boolean);
  if (parts.length === 3 && parts[0] === "bookings" && (parts[1] === "cancel" || parts[1] === "reschedule")) {
    return { kind: "manage" as const, mode: parts[1] as "cancel" | "reschedule", token: parts[2] };
  }
  if (parts.length === 3 && parts[0] === "embed") {
    return { kind: "booking" as const, ownerSlug: parts[1], eventSlug: parts[2], embed: true };
  }
  if (parts.length === 2 && !["api", "auth", "app", "settings", "bookings"].includes(parts[0])) {
    return { kind: "booking" as const, ownerSlug: parts[0], eventSlug: parts[1], embed: false };
  }
  return null;
}

export function App() {
  const route = parsePublicRoute(window.location.pathname);
  const urlSlot = new URLSearchParams(window.location.search).get("slot");
  const initialSlotUTC = urlSlot ? Number(urlSlot) : undefined;

  if (route?.kind === "manage") {
    return <PublicManageBooking mode={route.mode} token={route.token} />;
  }

  if (route?.kind === "booking") {
    return (
      <div style={{ padding: route.embed ? 8 : "40px 16px" }}>
        <Booking
          ownerSlug={route.ownerSlug}
          eventSlug={route.eventSlug}
          initialSlotUTC={initialSlotUTC}
          hideBranding={route.embed}
        />
      </div>
    );
  }

  return <HostApp />;
}

function HostApp() {
  const [authStatus, setAuthStatus] = useState<{
    mode: string;
    needs_setup: boolean;
    signed_in: boolean;
    account?: Account;
  } | null>(null);
  const [tab, setTab] = useState<TabKey>(() => {
    const q = new URLSearchParams(window.location.search).get("tab");
    const valid: TabKey[] = ["event-types", "slots", "bookings", "calendars", "schedules", "resources", "agents"];
    return q && valid.includes(q as TabKey) ? (q as TabKey) : "event-types";
  });
  const [notice, setNotice] = useState<string | null>(null);
  const [eventTypes, setEventTypes] = useState<EventType[]>([]);
  const [schedules, setSchedules] = useState<ScheduleItem[]>([]);
  const [connections, setConnections] = useState<ConnectionItem[]>([]);
  const [bookings, setBookings] = useState<BookingItem[]>([]);
  const [bookingFilter, setBookingFilter] = useState<string>("all");
  const [resources, setResources] = useState<ResourceItem[]>([]);
  const [tokens, setTokens] = useState<AgentToken[]>([]);
  const [domains, setDomains] = useState<CustomDomainItem[]>([]);
  const [webhooks, setWebhooks] = useState<WebhookItem[]>([]);
  const [audit, setAudit] = useState<AuditItem[]>([]);
  const [previewET, setPreviewET] = useState<EventType | null>(null);
  const [copiedSlug, setCopiedSlug] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  // Auth form state
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [name, setName] = useState("");
  const [slug, setSlug] = useState("");

  // Event type form state
  const [newETName, setNewETName] = useState("");
  const [newETSlug, setNewETSlug] = useState("");
  const [newETDuration, setNewETDuration] = useState(30);
  const [newETBufferBefore, setNewETBufferBefore] = useState(0);
  const [newETBufferAfter, setNewETBufferAfter] = useState(0);
  const [newETNotice, setNewETNotice] = useState(0);
  const [newETLocation, setNewETLocation] = useState("Video call");
  const [newETApproval, setNewETApproval] = useState(false);

  // Resource / token / domain / webhook forms
  const [newResName, setNewResName] = useState("");
  const [newResSlug, setNewResSlug] = useState("");
  const [newTokenName, setNewTokenName] = useState("");
  const [newTokenScope, setNewTokenScope] = useState<"read" | "propose" | "act">("propose");
  const [createdRawToken, setCreatedRawToken] = useState<string | null>(null);
  const [newDomain, setNewDomain] = useState("");
  const [newWebhookURL, setNewWebhookURL] = useState("");

  async function refreshAll() {
    try {
      const status = await apiFetch<typeof authStatus & {}>("/api/v1/auth/status");
      setAuthStatus(status);
      if (!status.signed_in) return;
      const [ets, schs, conns, bks, rss, toks, doms, whs, aud] = await Promise.all([
        apiFetch<{ event_types: EventType[] }>("/api/v1/event-types"),
        apiFetch<{ schedules: ScheduleItem[] }>("/api/v1/schedules"),
        apiFetch<{ connections: ConnectionItem[] }>("/api/v1/connections"),
        apiFetch<{ bookings: BookingItem[] }>("/api/v1/bookings"),
        apiFetch<{ resources: ResourceItem[] }>("/api/v1/resources"),
        apiFetch<{ tokens: AgentToken[] }>("/api/v1/tokens"),
        apiFetch<{ custom_domains: CustomDomainItem[] }>("/api/v1/custom-domains"),
        apiFetch<{ webhooks: WebhookItem[] }>("/api/v1/webhooks"),
        apiFetch<{ audit: AuditItem[] }>("/api/v1/audit?limit=25"),
      ]);
      setEventTypes(ets.event_types);
      setSchedules(schs.schedules);
      setConnections(conns.connections);
      setBookings(bks.bookings);
      setResources(rss.resources);
      setTokens(toks.tokens);
      setDomains(doms.custom_domains);
      setWebhooks(whs.webhooks);
      setAudit(aud.audit);
    } catch (e) {
      setError(e instanceof Error ? e.message : "Failed to load");
    }
  }

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const connected = params.get("connected");
    const connectError = params.get("connect_error");
    if (connected) {
      setNotice(`Connected ${connected === "microsoft" ? "Microsoft 365 / Outlook" : "Google Calendar"}.`);
      setTab("calendars");
    } else if (connectError) {
      setError(`Calendar connection failed: ${connectError}`);
      setTab("calendars");
    }
    if (connected || connectError || params.has("tab")) {
      window.history.replaceState({}, "", window.location.pathname);
    }
    refreshAll();
  }, []);

  async function handleSetup(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      await apiFetch("/api/v1/auth/setup", {
        method: "POST",
        body: JSON.stringify({
          email,
          name,
          slug,
          password,
          timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC",
        }),
      });
      await refreshAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Setup failed");
    }
  }

  async function handleLogin(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      await apiFetch("/api/v1/auth/login", {
        method: "POST",
        body: JSON.stringify({ email, password }),
      });
      await refreshAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Login failed");
    }
  }

  async function handleCreateEventType(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      await apiFetch("/api/v1/event-types", {
        method: "POST",
        body: JSON.stringify({
          name: newETName,
          slug: newETSlug,
          duration_min: newETDuration,
          buffer_before_min: newETBufferBefore,
          buffer_after_min: newETBufferAfter,
          min_notice_min: newETNotice,
          location_value: newETLocation,
          requires_approval: newETApproval,
        }),
      });
      setNewETName("");
      setNewETSlug("");
      await refreshAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not create event type");
    }
  }

  async function handleCreateResource(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      await apiFetch("/api/v1/resources", {
        method: "POST",
        body: JSON.stringify({
          name: newResName,
          slug: newResSlug,
          timezone: authStatus?.account?.timezone || "UTC",
        }),
      });
      setNewResName("");
      setNewResSlug("");
      await refreshAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not create resource");
    }
  }

  async function handleCreateToken(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      const res = await apiFetch<{ raw_token: string }>("/api/v1/tokens", {
        method: "POST",
        body: JSON.stringify({ name: newTokenName, scope: newTokenScope }),
      });
      setCreatedRawToken(res.raw_token);
      setNewTokenName("");
      await refreshAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not create token");
    }
  }

  async function handleCreateDomain(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      await apiFetch("/api/v1/custom-domains", {
        method: "POST",
        body: JSON.stringify({ domain: newDomain, hide_branding: true }),
      });
      setNewDomain("");
      await refreshAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not add custom domain");
    }
  }

  async function handleCreateWebhook(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      await apiFetch("/api/v1/webhooks", {
        method: "POST",
        body: JSON.stringify({ url: newWebhookURL }),
      });
      setNewWebhookURL("");
      await refreshAll();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not add webhook");
    }
  }

  if (!authStatus) {
    return <div className="app-shell">Loading VisiCal…</div>;
  }

  if (!authStatus.signed_in) {
    return (
      <div className="app-shell" style={{ maxWidth: 440, paddingTop: 64 }}>
        <div className="card">
          <div className="brand" style={{ marginBottom: 8 }}>VisiCal</div>
          {error && <div className="vc-error" style={{ marginBottom: 12 }}>{error}</div>}
          {authStatus.mode === "oidc" ? (
            <a href="/auth/login" className="btn btn-primary" style={{ display: "inline-block", textDecoration: "none" }}>
              Sign in with Visi account
            </a>
          ) : authStatus.needs_setup ? (
            <form onSubmit={handleSetup} style={{ display: "flex", flexDirection: "column", gap: 12 }}>
              <p className="muted" style={{ margin: 0 }}>
                Create your self-hosted owner account.
              </p>
              <input className="input" placeholder="Full name" required value={name} onChange={(e) => setName(e.target.value)} />
              <input className="input" placeholder="Booking slug (e.g. robert)" required value={slug} onChange={(e) => setSlug(e.target.value)} />
              <input className="input" type="email" placeholder="Email" required value={email} onChange={(e) => setEmail(e.target.value)} />
              <input className="input" type="password" placeholder="Password (min 8 chars)" minLength={8} required value={password} onChange={(e) => setPassword(e.target.value)} />
              <Button className="btn btn-primary" type="submit">Create owner account</Button>
            </form>
          ) : (
            <form onSubmit={handleLogin} style={{ display: "flex", flexDirection: "column", gap: 12 }}>
              <input className="input" type="email" placeholder="Email" required value={email} onChange={(e) => setEmail(e.target.value)} />
              <input className="input" type="password" placeholder="Password" required value={password} onChange={(e) => setPassword(e.target.value)} />
              <Button className="btn btn-primary" type="submit">Sign in</Button>
            </form>
          )}
        </div>
      </div>
    );
  }

  const acc = authStatus.account!;
  const bookingOrigin =
    window.location.hostname === "app.visical.app" ? "https://visical.app" : window.location.origin;
  const pendingCount = bookings.filter((b) => b.status === "pending_approval").length;
  const filteredBookings = bookings.filter((b) => (bookingFilter === "all" ? true : b.status === bookingFilter));

  return (
    <div className="app-shell">
      <header className="topbar">
        <div>
          <div className="brand">VisiCal</div>
          <div className="muted">
            {acc.name} · <code>/{acc.slug}</code> · {acc.timezone}
          </div>
        </div>
        <div style={{ display: "flex", gap: 8, alignItems: "center" }}>
          <a href="/openapi.yaml" target="_blank" rel="noreferrer" className="btn" style={{ textDecoration: "none" }}>
            OpenAPI
          </a>
          <Button
            className="btn"
            onClick={async () => {
              if (authStatus.mode === "oidc") {
                await fetch("/api/auth/logout", { method: "POST", credentials: "include" });
              } else {
                await apiFetch("/api/v1/auth/logout", { method: "POST" });
              }
              await refreshAll();
            }}
          >
            Sign out
          </Button>
        </div>
      </header>

      {notice && <div className="banner-ok" style={{ marginBottom: 16 }}>{notice}</div>}
      {error && <div className="vc-error" style={{ marginBottom: 16 }}>{error}</div>}

      <Tabs
        value={tab}
        onValueChange={(v) => {
          if (v) setTab(v as TabKey);
        }}
      >
        <TabsList className="nav-tabs" aria-label="VisiCal sections">
          {(
            [
              ["event-types", "Event Types"],
              ["slots", "Slots"],
              ["bookings", pendingCount > 0 ? `Bookings (${pendingCount} pending)` : `Bookings (${bookings.length})`],
              ["calendars", `Calendars (${connections.length})`],
              ["schedules", "Schedules"],
              ["resources", "Resources"],
              ["agents", "Agents & Embeds"],
            ] as Array<[TabKey, string]>
          ).map(([k, label]) => (
            <TabsTab key={k} value={k} className="tab-btn">
              {label}
            </TabsTab>
          ))}
        </TabsList>

        <TabsPanel value="event-types">
          <div className="grid-2">
            <div className="card">
              <h2 style={{ marginTop: 0 }}>Your Event Types</h2>
              {eventTypes.map((et) => {
                const link = `${bookingOrigin}/${acc.slug}/${et.slug}`;
                return (
                  <div className="row" key={et.id}>
                    <div>
                      <strong>{et.name}</strong>{" "}
                      <span className="badge">{et.duration_min}m</span>
                      {et.requires_approval && <span className="badge badge-warn" style={{ marginLeft: 6 }}>Approval</span>}
                      <div className="muted" style={{ fontSize: "0.82rem", marginTop: 2 }}>
                        <a href={link} target="_blank" rel="noreferrer">
                          {bookingOrigin.replace(/^https?:\/\//, "")}/{acc.slug}/{et.slug}
                        </a>
                        {et.location_value ? ` · ${et.location_value}` : ""}
                      </div>
                    </div>
                    <div style={{ display: "flex", gap: 6 }}>
                      <Button
                        className="btn"
                        onClick={async () => {
                          await navigator.clipboard.writeText(link);
                          setCopiedSlug(et.slug);
                          setTimeout(() => setCopiedSlug(null), 1500);
                        }}
                      >
                        {copiedSlug === et.slug ? "Copied" : "Copy link"}
                      </Button>
                      <Button className="btn" onClick={() => setPreviewET(et)}>Preview</Button>
                    </div>
                  </div>
                );
              })}
            </div>

            <div className="card">
              <h2 style={{ marginTop: 0 }}>New Event Type</h2>
              <form onSubmit={handleCreateEventType} style={{ display: "flex", flexDirection: "column", gap: 10 }}>
                <input className="input" placeholder="Name (e.g. Intro Call)" required value={newETName} onChange={(e) => setNewETName(e.target.value)} />
                <input className="input" placeholder="Slug (e.g. intro)" required value={newETSlug} onChange={(e) => setNewETSlug(e.target.value)} />
                <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 8 }}>
                  <div>
                    <label className="muted" style={{ fontSize: "0.78rem" }}>Duration (min)</label>
                    <input className="input" type="number" min={5} max={480} value={newETDuration} onChange={(e) => setNewETDuration(Number(e.target.value))} />
                  </div>
                  <div>
                    <label className="muted" style={{ fontSize: "0.78rem" }}>Min notice (min)</label>
                    <input className="input" type="number" min={0} value={newETNotice} onChange={(e) => setNewETNotice(Number(e.target.value))} />
                  </div>
                  <div>
                    <label className="muted" style={{ fontSize: "0.78rem" }}>Buffer before (min)</label>
                    <input className="input" type="number" min={0} value={newETBufferBefore} onChange={(e) => setNewETBufferBefore(Number(e.target.value))} />
                  </div>
                  <div>
                    <label className="muted" style={{ fontSize: "0.78rem" }}>Buffer after (min)</label>
                    <input className="input" type="number" min={0} value={newETBufferAfter} onChange={(e) => setNewETBufferAfter(Number(e.target.value))} />
                  </div>
                </div>
                <input className="input" placeholder="Location (Google Meet, Zoom, Phone, Address)" value={newETLocation} onChange={(e) => setNewETLocation(e.target.value)} />
                <label style={{ display: "flex", alignItems: "center", gap: 8, fontSize: "0.9rem" }}>
                  <input type="checkbox" checked={newETApproval} onChange={(e) => setNewETApproval(e.target.checked)} />
                  Require host approval before confirming
                </label>
                <Button className="btn btn-primary" type="submit">Create Event Type</Button>
              </form>
            </div>

            {previewET && (
              <div className="card" style={{ gridColumn: "1 / -1" }}>
                <div className="section-header" style={{ marginBottom: 12 }}>
                  <strong>Live Embed Preview: {previewET.name}</strong>
                  <Button className="btn" onClick={() => setPreviewET(null)}>Close</Button>
                </div>
                <Booking ownerSlug={acc.slug} eventSlug={previewET.slug} onBooked={() => refreshAll()} />
              </div>
            )}
          </div>
        </TabsPanel>

        <TabsPanel value="slots">
          <SlotsTab account={acc} eventTypes={eventTypes} onError={setError} />
        </TabsPanel>

        <TabsPanel value="bookings">
          <div className="card">
            <div className="section-header" style={{ marginBottom: 12 }}>
              <h2 style={{ margin: 0 }}>Bookings</h2>
              <div style={{ display: "flex", gap: 6, flexWrap: "wrap" }}>
                {["all", "pending_approval", "confirmed", "cancelled", "no_show"].map((st) => (
                  <button
                    key={st}
                    type="button"
                    className={`slot-chip ${bookingFilter === st ? "selected" : ""}`}
                    onClick={() => setBookingFilter(st)}
                  >
                    {st.replace("_", " ")}
                  </button>
                ))}
              </div>
            </div>
            {filteredBookings.length === 0 ? (
              <p className="muted">No bookings matching this filter.</p>
            ) : (
              filteredBookings.map((b) => (
                <div className="row" key={b.id}>
                  <div>
                    <strong>{b.attendees?.[0]?.name || "Invitee"}</strong> ({b.attendees?.[0]?.email}){" "}
                    <span className={`badge ${b.status === "confirmed" ? "badge-ok" : "badge-warn"}`}>{b.status}</span>
                    {b.external_event_id && <span className="badge" style={{ marginLeft: 6 }}>Synced</span>}
                    <div className="muted" style={{ marginTop: 2 }}>
                      {new Date(b.start_utc * 1000).toLocaleString(undefined, { timeZone: acc.timezone })} ({acc.timezone})
                    </div>
                  </div>
                  <div style={{ display: "flex", gap: 6, flexWrap: "wrap" }}>
                    {b.status === "pending_approval" && (
                      <>
                        <Button className="btn btn-primary" onClick={async () => { await apiFetch(`/api/v1/bookings/${b.id}/approve`, { method: "POST" }); await refreshAll(); }}>Approve</Button>
                        <Button className="btn btn-danger" onClick={async () => { await apiFetch(`/api/v1/bookings/${b.id}/decline`, { method: "POST" }); await refreshAll(); }}>Decline</Button>
                      </>
                    )}
                    {b.status === "confirmed" && (
                      <>
                        <Button className="btn" onClick={async () => { await apiFetch(`/api/v1/bookings/${b.id}/no-show`, { method: "POST" }); await refreshAll(); }}>No-show</Button>
                        <Button className="btn btn-danger" onClick={async () => { await apiFetch(`/api/v1/bookings/${b.id}/cancel`, { method: "POST" }); await refreshAll(); }}>Cancel</Button>
                      </>
                    )}
                  </div>
                </div>
              ))
            )}
          </div>
        </TabsPanel>

        <TabsPanel value="calendars">
          <CalendarsTab connections={connections} onRefresh={refreshAll} onError={setError} />
        </TabsPanel>

        <TabsPanel value="schedules">
          <SchedulesTab schedules={schedules} defaultTimezone={acc.timezone} onRefresh={refreshAll} onError={setError} />
        </TabsPanel>

        <TabsPanel value="resources">
          <div className="grid-2">
            <div className="card">
              <h2 style={{ marginTop: 0 }}>Bookable Resources</h2>
              <p className="muted">
                Units, rooms, or delivery windows with no Google/Outlook account required.
              </p>
              {resources.length === 0 ? (
                <p className="muted">No resources created yet.</p>
              ) : (
                resources.map((r) => (
                  <div className="row" key={r.id}>
                    <div>
                      <strong>{r.name}</strong> <span className="badge">/{r.slug}</span>
                      <div className="muted" style={{ fontSize: "0.8rem" }}>{r.timezone}</div>
                    </div>
                    <Button
                      className="btn btn-danger"
                      onClick={async () => {
                        await apiFetch(`/api/v1/resources/${r.id}`, { method: "DELETE" });
                        await refreshAll();
                      }}
                    >
                      Delete
                    </Button>
                  </div>
                ))
              )}
            </div>
            <div className="card">
              <h2 style={{ marginTop: 0 }}>New Resource</h2>
              <form onSubmit={handleCreateResource} style={{ display: "flex", flexDirection: "column", gap: 10 }}>
                <input className="input" placeholder="Name (e.g. Unit 4B)" required value={newResName} onChange={(e) => setNewResName(e.target.value)} />
                <input className="input" placeholder="Slug (e.g. unit-4b)" required value={newResSlug} onChange={(e) => setNewResSlug(e.target.value)} />
                <Button className="btn btn-primary" type="submit">Create Resource</Button>
              </form>
            </div>
          </div>
        </TabsPanel>

        <TabsPanel value="agents">
          <div className="grid-2">
            <div className="card">
              <h2 style={{ marginTop: 0 }}>Agent Tokens (CLI / MCP / API)</h2>
              <form onSubmit={handleCreateToken} style={{ display: "flex", flexDirection: "column", gap: 10, marginBottom: 16 }}>
                <input className="input" placeholder="Token name" required value={newTokenName} onChange={(e) => setNewTokenName(e.target.value)} />
                <select className="input" value={newTokenScope} onChange={(e) => setNewTokenScope(e.target.value as "read" | "propose" | "act")}>
                  <option value="read">read — inspect schedules and bookings</option>
                  <option value="propose">propose — propose bookings (requires host approval)</option>
                  <option value="act">act — full management</option>
                </select>
                <Button className="btn btn-primary" type="submit">Create Token</Button>
              </form>
              {createdRawToken && (
                <pre className="code-box">export VISICAL_TOKEN="{createdRawToken}"</pre>
              )}
              {tokens.map((t) => (
                <div className="row" key={t.id}>
                  <div>
                    <strong>{t.name}</strong> <span className="badge">{t.scope}</span>
                  </div>
                  {!t.revoked_at ? (
                    <Button className="btn btn-danger" onClick={async () => { await apiFetch(`/api/v1/tokens/${t.id}`, { method: "DELETE" }); await refreshAll(); }}>Revoke</Button>
                  ) : (
                    <span className="badge">revoked</span>
                  )}
                </div>
              ))}
            </div>

            <div className="card">
              <h2 style={{ marginTop: 0 }}>Embed Components</h2>
              <div className="muted">React component (Visirent, Quarry, custom apps)</div>
              <pre className="code-box">{`import { Booking } from "@visical/booking";

<Booking
  apiBaseUrl="${bookingOrigin}"
  ownerSlug="${acc.slug}"
  eventSlug="${eventTypes[0]?.slug || "30min"}"
  onBooked={(b) => console.log(b)}
/>`}</pre>
              <div className="muted" style={{ marginTop: 12 }}>Plain iframe embed (any website)</div>
              <pre className="code-box">{`<iframe
  src="${bookingOrigin}/embed/${acc.slug}/${eventTypes[0]?.slug || "30min"}"
  style="width:100%;height:620px;border:0;border-radius:10px"
></iframe>`}</pre>
            </div>

            <div className="card">
              <h2 style={{ marginTop: 0 }}>Own Domain & Webhooks</h2>
              <form onSubmit={handleCreateDomain} style={{ display: "flex", gap: 8, marginBottom: 10 }}>
                <input className="input" placeholder="book.yourdomain.com" required value={newDomain} onChange={(e) => setNewDomain(e.target.value)} />
                <Button className="btn" type="submit">Add</Button>
              </form>
              {domains.map((d) => (
                <div className="row" key={d.id}>
                  <span><strong>{d.domain}</strong> <span className="badge">no branding</span></span>
                  <Button className="btn btn-danger" onClick={async () => { await apiFetch(`/api/v1/custom-domains/${d.id}`, { method: "DELETE" }); await refreshAll(); }}>Remove</Button>
                </div>
              ))}

              <h3 style={{ marginBottom: 8 }}>Signed Webhooks</h3>
              <form onSubmit={handleCreateWebhook} style={{ display: "flex", gap: 8, marginBottom: 10 }}>
                <input className="input" placeholder="https://example.com/webhooks/visical" required value={newWebhookURL} onChange={(e) => setNewWebhookURL(e.target.value)} />
                <Button className="btn" type="submit">Add</Button>
              </form>
              {webhooks.map((w) => (
                <div className="row" key={w.id}>
                  <span style={{ fontSize: "0.84rem", wordBreak: "break-all" }}>{w.url}</span>
                  <Button className="btn btn-danger" onClick={async () => { await apiFetch(`/api/v1/webhooks/${w.id}`, { method: "DELETE" }); await refreshAll(); }}>Delete</Button>
                </div>
              ))}
            </div>

            <div className="card">
              <h2 style={{ marginTop: 0 }}>Recent Changes & Undo</h2>
              {audit.slice(0, 10).map((a) => (
                <div className="row" key={a.id}>
                  <div style={{ fontSize: "0.85rem" }}>
                    <strong>{a.actor_type}</strong> · {a.action} {a.entity_type}
                  </div>
                  {!a.undone_at && ["schedule", "event_type", "resource"].includes(a.entity_type) && (
                    <Button className="btn" onClick={async () => { await apiFetch(`/api/v1/audit/${a.id}/undo`, { method: "POST" }); await refreshAll(); }}>
                      Undo
                    </Button>
                  )}
                </div>
              ))}
            </div>
          </div>
        </TabsPanel>
      </Tabs>
    </div>
  );
}
