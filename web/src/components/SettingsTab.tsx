import React, { useEffect, useState } from "react";
import { Button } from "@ui-sdk/react/button";
import { Booking } from "@visioffice/booking";
import { apiFetch, type Account, type CalendarPrefs, type CustomDomainItem, type EventType, type OAuthGrantItem } from "../api";

const DEFAULT_CAL_PREFS: CalendarPrefs = {
  event_layout: "side_by_side",
  zoom: 50,
  show_week_numbers: false,
  dim_past_events: true,
  merge_duplicates: true,
  hide_weekends: false,
  show_declined_events: false,
  default_meeting_min: 30,
  speedy_meetings: false,
  internal_domains: [],
};

function mergeCalPrefs(raw?: Partial<CalendarPrefs>): CalendarPrefs {
  return {
    ...DEFAULT_CAL_PREFS,
    ...(raw || {}),
    internal_domains: Array.isArray(raw?.internal_domains) ? raw.internal_domains : [],
  };
}

interface SettingsTabProps {
  account: Account;
  eventTypes: EventType[];
  domains: CustomDomainItem[];
  bookingOrigin: string;
  appTheme: "dark" | "light";
  onChangeAppTheme: (theme: "dark" | "light") => void;
  onRefresh: () => Promise<void>;
  onNotice: (msg: string | null) => void;
  onError: (msg: string | null) => void;
}

const COLOR_SWATCHES = [
  { name: "Teal", hex: "#14b8a6" },
  { name: "Indigo", hex: "#6366f1" },
  { name: "Sky", hex: "#0ea5e9" },
  { name: "Violet", hex: "#8b5cf6" },
  { name: "Emerald", hex: "#10b981" },
  { name: "Amber", hex: "#f59e0b" },
  { name: "Rose", hex: "#f43f5e" },
  { name: "Slate", hex: "#475569" },
];

export function SettingsTab({
  account,
  eventTypes,
  domains,
  bookingOrigin,
  appTheme,
  onChangeAppTheme,
  onRefresh,
  onNotice,
  onError,
}: SettingsTabProps) {
  const [name, setName] = useState(account.name || "");
  const [slug, setSlug] = useState(account.slug || "");
  const [timezone, setTimezone] = useState(account.timezone || "UTC");
  const [welcomeMessage, setWelcomeMessage] = useState(account.welcome_message || "");
  const [brandColor, setBrandColor] = useState(account.brand_color || "#14b8a6");
  const [bookingTheme, setBookingTheme] = useState<"auto" | "light" | "dark">(account.booking_theme || "auto");
  const [hideBranding, setHideBranding] = useState(Boolean(account.hide_branding));
  const [logoURL, setLogoURL] = useState(account.logo_url || "");
  const [timeFormat, setTimeFormat] = useState<"12h" | "24h">(account.time_format || "12h");
  const [calPrefs, setCalPrefs] = useState<CalendarPrefs>(() => mergeCalPrefs(account.calendar_prefs));
  const [internalDomainInput, setInternalDomainInput] = useState("");
  const [newDomain, setNewDomain] = useState("");
  const [saving, setSaving] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [grants, setGrants] = useState<OAuthGrantItem[]>([]);
  const [grantsLoading, setGrantsLoading] = useState(true);
  const [revokingGrantId, setRevokingGrantId] = useState<string | null>(null);
  const [loggingOutAll, setLoggingOutAll] = useState(false);

  async function loadGrants() {
    setGrantsLoading(true);
    try {
      const res = await apiFetch<{ grants: OAuthGrantItem[] }>("/api/v1/oauth/grants");
      setGrants(res.grants || []);
    } catch {
      // ignore initial load error
    } finally {
      setGrantsLoading(false);
    }
  }

  useEffect(() => {
    loadGrants();
  }, []);

  useEffect(() => {
    setName(account.name || "");
    setSlug(account.slug || "");
    setTimezone(account.timezone || "UTC");
    setWelcomeMessage(account.welcome_message || "");
    setBrandColor(account.brand_color || "#14b8a6");
    setBookingTheme(account.booking_theme || "auto");
    setHideBranding(Boolean(account.hide_branding));
    setLogoURL(account.logo_url || "");
    setTimeFormat(account.time_format || "12h");
    setCalPrefs(mergeCalPrefs(account.calendar_prefs));
  }, [account]);

  function patchCalPrefs(patch: Partial<CalendarPrefs>) {
    setCalPrefs((prev) => ({ ...prev, ...patch }));
  }

  function addInternalDomain() {
    const clean = internalDomainInput.trim().toLowerCase().replace(/^@/, "");
    if (!clean || calPrefs.internal_domains.includes(clean)) {
      setInternalDomainInput("");
      return;
    }
    patchCalPrefs({ internal_domains: [...calPrefs.internal_domains, clean] });
    setInternalDomainInput("");
  }

  function removeInternalDomain(entry: string) {
    patchCalPrefs({
      internal_domains: calPrefs.internal_domains.filter((d) => d !== entry),
    });
  }

  function detectBrowserTZ() {
    try {
      const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
      if (tz) setTimezone(tz);
    } catch {}
  }

  async function saveSettings(e: React.FormEvent) {
    e.preventDefault();
    onError(null);
    onNotice(null);
    setSaving(true);
    try {
      await apiFetch("/api/v1/me", {
        method: "PATCH",
        body: JSON.stringify({
          name,
          slug,
          timezone,
          welcome_message: welcomeMessage,
          brand_color: brandColor,
          booking_theme: bookingTheme,
          hide_branding: hideBranding,
          logo_url: logoURL,
          time_format: timeFormat,
          calendar_prefs: calPrefs,
        }),
      });
      await onRefresh();
      onNotice("Settings saved.");
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not save settings");
    } finally {
      setSaving(false);
    }
  }

  async function addDomain(e: React.FormEvent) {
    e.preventDefault();
    onError(null);
    try {
      await apiFetch("/api/v1/custom-domains", {
        method: "POST",
        body: JSON.stringify({ domain: newDomain, hide_branding: true }),
      });
      setNewDomain("");
      await onRefresh();
      onNotice("Custom domain added.");
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not add domain");
    }
  }

  async function exportAllData() {
    onError(null);
    setExporting(true);
    try {
      const data = await apiFetch<unknown>("/api/v1/export");
      const blob = new Blob([JSON.stringify(data, null, 2)], { type: "application/json" });
      const url = URL.createObjectURL(blob);
      const a = document.createElement("a");
      a.href = url;
      a.download = `visical-${account.slug || "export"}.json`;
      a.click();
      URL.revokeObjectURL(url);
      onNotice("Export downloaded.");
    } catch (err) {
      onError(err instanceof Error ? err.message : "Export failed");
    } finally {
      setExporting(false);
    }
  }

  async function revokeGrant(grant: OAuthGrantItem) {
    onError(null);
    onNotice(null);
    setRevokingGrantId(grant.id);
    try {
      await apiFetch(`/api/v1/oauth/grants/${grant.id}`, { method: "DELETE" });
      await loadGrants();
      onNotice(`Revoked access for ${grant.client_name || grant.client_id}.`);
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not revoke connected app");
    } finally {
      setRevokingGrantId(null);
    }
  }

  async function signOutEverywhere() {
    onError(null);
    onNotice(null);
    setLoggingOutAll(true);
    try {
      const res = await apiFetch<{ ok: boolean; signout_url?: string }>("/api/v1/auth/logout-all", {
        method: "POST",
      });
      let isTop = false;
      try {
        isTop = window.self === window.top;
      } catch {
        isTop = false;
      }
      if (res.signout_url && isTop) {
        window.location.assign(res.signout_url);
        return;
      }
      await onRefresh();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not sign out everywhere");
    } finally {
      setLoggingOutAll(false);
    }
  }

  function formatTimestamp(sec?: number) {
    if (!sec) return "Never";
    try {
      return new Intl.DateTimeFormat(undefined, {
        dateStyle: "medium",
        timeStyle: "short",
      }).format(new Date(sec * 1000));
    } catch {
      return new Date(sec * 1000).toISOString();
    }
  }

  const previewSlug = eventTypes[0]?.slug || "30min";

  return (
    <form onSubmit={saveSettings} className="stack">
      {/* 1. Profile & Regional */}
      <div className="panel">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">Profile &amp; Regional</h2>
            <div className="muted" style={{ fontSize: 12, marginTop: 1 }}>
              Shown on your booking pages and used for your default availability timezone.
            </div>
          </div>
          <Button className="btn btn-primary" type="submit" disabled={saving}>
            {saving ? "Saving…" : "Save changes"}
          </Button>
        </div>

        <div className="panel-pad stack" style={{ gap: 14 }}>
          <div className="grid-2" style={{ gap: 12 }}>
            <div>
              <label className="field-label">Display name</label>
              <input className="input" required value={name} onChange={(e) => setName(e.target.value)} />
            </div>
            <div>
              <label className="field-label">Booking URL slug</label>
              <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
                <span className="muted mono" style={{ fontSize: 12, whiteSpace: "nowrap" }}>
                  {bookingOrigin.replace(/^https?:\/\//, "")}/
                </span>
                <input className="input mono" required value={slug} onChange={(e) => setSlug(e.target.value)} />
              </div>
            </div>
          </div>

          <div>
            <label className="field-label">Welcome message (shown on your booking page)</label>
            <textarea
              className="input"
              rows={2}
              maxLength={400}
              placeholder="Thanks for scheduling time with me. Pick any slot that works best."
              value={welcomeMessage}
              onChange={(e) => setWelcomeMessage(e.target.value)}
            />
          </div>

          <div className="grid-2" style={{ gap: 12 }}>
            <div>
              <label className="field-label">Default timezone</label>
              <div style={{ display: "flex", gap: 8 }}>
                <input className="input mono" value={timezone} onChange={(e) => setTimezone(e.target.value)} />
                <Button className="btn" type="button" onClick={detectBrowserTZ}>
                  Detect
                </Button>
              </div>
            </div>

            <div>
              <label className="field-label">Default clock format</label>
              <div className="segmented">
                <button
                  type="button"
                  className={`seg-btn ${timeFormat === "12h" ? "active" : ""}`}
                  onClick={() => setTimeFormat("12h")}
                >
                  12-hour (2:30 PM)
                </button>
                <button
                  type="button"
                  className={`seg-btn ${timeFormat === "24h" ? "active" : ""}`}
                  onClick={() => setTimeFormat("24h")}
                >
                  24-hour (14:30)
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>

      {/* 1b. Calendar Preferences */}
      <div className="panel">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">Calendar Preferences</h2>
            <div className="muted" style={{ fontSize: 12, marginTop: 1 }}>
              Customize layout, zoom density, event filters, meeting length, and internal conflict domains.
            </div>
          </div>
          <Button className="btn btn-primary" type="submit" disabled={saving}>
            {saving ? "Saving…" : "Save changes"}
          </Button>
        </div>

        <div className="panel-pad stack" style={{ gap: 20 }}>
          {/* Event Layout */}
          <div>
            <label className="field-label">Event Layout</label>
            <div className="pref-card-grid pref-card-grid-2">
              <button
                type="button"
                className={`pref-visual-card${calPrefs.event_layout === "overlap" ? " active" : ""}`}
                onClick={() => patchCalPrefs({ event_layout: "overlap" })}
              >
                <div className="pref-preview-box">
                  <div className="pref-preview-gutter"><span /><span /><span /></div>
                  <div className="pref-preview-canvas">
                    <div className="pref-preview-now" />
                    <div className="pref-ev-a overlap">Sync</div>
                    <div className="pref-ev-b overlap">1:1</div>
                  </div>
                </div>
                <div className="pref-card-title">Google Style</div>
                <div className="pref-card-sub">Events at the same time overlap</div>
              </button>

              <button
                type="button"
                className={`pref-visual-card${calPrefs.event_layout === "side_by_side" ? " active" : ""}`}
                onClick={() => patchCalPrefs({ event_layout: "side_by_side" })}
              >
                <div className="pref-preview-box">
                  <div className="pref-preview-gutter"><span /><span /><span /></div>
                  <div className="pref-preview-canvas">
                    <div className="pref-preview-now" />
                    <div className="pref-ev-a side">Sync</div>
                    <div className="pref-ev-b side">1:1</div>
                  </div>
                </div>
                <div className="pref-card-title">Outlook Style</div>
                <div className="pref-card-sub">Events never overlap</div>
              </button>
            </div>
          </div>

          {/* Calendar Zoom */}
          <div>
            <label className="field-label">Calendar Zoom</label>
            <div className="pref-card-grid pref-card-grid-4">
              {([25, 50, 75, 100] as const).map((pct) => (
                <button
                  key={pct}
                  type="button"
                  className={`pref-visual-card${calPrefs.zoom === pct ? " active" : ""}`}
                  onClick={() => patchCalPrefs({ zoom: pct })}
                >
                  <div className={`pref-zoom-preview zoom-${pct}`}>
                    <div className="pref-preview-now" />
                  </div>
                  <div className="pref-card-title">{pct}%</div>
                  <div className="pref-card-sub">
                    {pct === 25 ? "Compact" : pct === 50 ? "Default" : pct === 75 ? "Cozy" : "Expanded"}
                  </div>
                </button>
              ))}
            </div>
          </div>

          {/* Events display toggles */}
          <div className="pref-toggle-list">
            <label className="pref-toggle-row">
              <div>
                <div className="pref-toggle-title">Week numbers</div>
                <div className="pref-toggle-sub">Show ISO week number (e.g. W50) in the calendar header</div>
              </div>
              <input
                type="checkbox"
                className="pref-switch"
                checked={calPrefs.show_week_numbers}
                onChange={(e) => patchCalPrefs({ show_week_numbers: e.target.checked })}
              />
            </label>

            <label className="pref-toggle-row">
              <div>
                <div className="pref-toggle-title">Dim past events</div>
                <div className="pref-toggle-sub">Subtly fade completed events so upcoming meetings stand out</div>
              </div>
              <input
                type="checkbox"
                className="pref-switch"
                checked={calPrefs.dim_past_events}
                onChange={(e) => patchCalPrefs({ dim_past_events: e.target.checked })}
              />
            </label>

            <label className="pref-toggle-row">
              <div>
                <div className="pref-toggle-title">Merge duplicate events</div>
                <div className="pref-toggle-sub">Combine identical events synced across multiple calendars into one block</div>
              </div>
              <input
                type="checkbox"
                className="pref-switch"
                checked={calPrefs.merge_duplicates}
                onChange={(e) => patchCalPrefs({ merge_duplicates: e.target.checked })}
              />
            </label>

            <label className="pref-toggle-row">
              <div>
                <div className="pref-toggle-title">Hide weekends</div>
                <div className="pref-toggle-sub">Show Monday through Friday in Week and Month views</div>
              </div>
              <input
                type="checkbox"
                className="pref-switch"
                checked={calPrefs.hide_weekends}
                onChange={(e) => patchCalPrefs({ hide_weekends: e.target.checked })}
              />
            </label>

            <label className="pref-toggle-row">
              <div>
                <div className="pref-toggle-title">Show declined events</div>
                <div className="pref-toggle-sub">Keep declined invitations visible (crossed out) on your grid</div>
              </div>
              <input
                type="checkbox"
                className="pref-switch"
                checked={calPrefs.show_declined_events}
                onChange={(e) => patchCalPrefs({ show_declined_events: e.target.checked })}
              />
            </label>
          </div>

          {/* Meeting length & Speedy meetings */}
          <div className="grid-2" style={{ gap: 14, alignItems: "center" }}>
            <div>
              <label className="field-label">Default meeting length</label>
              <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                <input
                  type="number"
                  min={5}
                  max={240}
                  step={5}
                  className="input"
                  style={{ width: 92 }}
                  value={calPrefs.default_meeting_min}
                  onChange={(e) =>
                    patchCalPrefs({
                      default_meeting_min: Math.max(5, Math.min(240, Number(e.target.value) || 30)),
                    })
                  }
                />
                <span className="muted" style={{ fontSize: 12.5 }}>
                  minutes
                  {calPrefs.speedy_meetings
                    ? ` (speedy: ${
                        calPrefs.default_meeting_min >= 60
                          ? calPrefs.default_meeting_min - 10
                          : Math.max(5, calPrefs.default_meeting_min - 5)
                      } min)`
                    : ""}
                </span>
              </div>
            </div>

            <label className="pref-toggle-row" style={{ padding: "8px 12px", borderRadius: 8, border: "1px solid var(--border)" }}>
              <div>
                <div className="pref-toggle-title">Speedy meetings</div>
                <div className="pref-toggle-sub">End 30m meetings at 25m and 60m meetings at 50m</div>
              </div>
              <input
                type="checkbox"
                className="pref-switch"
                checked={calPrefs.speedy_meetings}
                onChange={(e) => patchCalPrefs({ speedy_meetings: e.target.checked })}
              />
            </label>
          </div>

          {/* Internal Domains and Emails */}
          <div>
            <label className="field-label">Internal Domains &amp; Emails</label>
            <div className="muted" style={{ fontSize: 12, marginBottom: 8 }}>
              Used by <strong>Ignore my internal conflicts</strong> in Openings. Add domains (e.g. <code>regatlas.app</code>) or specific teammate emails.
            </div>
            <div style={{ display: "flex", gap: 8 }}>
              <input
                className="input"
                value={internalDomainInput}
                onChange={(e) => setInternalDomainInput(e.target.value)}
                placeholder="e.g. regatlas.app or johnny@regatlas.app"
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    e.preventDefault();
                    addInternalDomain();
                  }
                }}
              />
              <Button className="btn" type="button" onClick={addInternalDomain}>
                Add
              </Button>
            </div>
            {calPrefs.internal_domains.length > 0 && (
              <div className="pref-chip-list">
                {calPrefs.internal_domains.map((dom) => (
                  <span key={dom} className="pref-chip">
                    {dom}
                    <button
                      type="button"
                      aria-label={`Remove ${dom}`}
                      onClick={() => removeInternalDomain(dom)}
                    >
                      &times;
                    </button>
                  </span>
                ))}
              </div>
            )}
          </div>
        </div>
      </div>

      {/* 2. Booking Page Branding & Appearance */}
      <div className="panel">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">Booking Page Branding</h2>
            <div className="muted" style={{ fontSize: 12, marginTop: 1 }}>
              Customize how <span className="mono">{bookingOrigin.replace(/^https?:\/\//, "")}/{slug || account.slug}/{previewSlug}</span> looks to invitees.
            </div>
          </div>
          <span className="badge badge-accent">No branding included</span>
        </div>

        <div className="panel-pad stack" style={{ gap: 16 }}>
          <div className="grid-2" style={{ gap: 16 }}>
            <div>
              <label className="field-label">Accent color</label>
              <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                {COLOR_SWATCHES.map((sw) => (
                  <button
                    key={sw.hex}
                    type="button"
                    title={sw.name}
                    onClick={() => setBrandColor(sw.hex)}
                    style={{
                      width: 24,
                      height: 24,
                      borderRadius: 6,
                      background: sw.hex,
                      border: brandColor.toLowerCase() === sw.hex ? "2px solid var(--text-primary)" : "1px solid var(--border-strong)",
                      cursor: "pointer",
                      padding: 0,
                    }}
                  />
                ))}
                <input
                  type="color"
                  aria-label="Custom brand color"
                  value={/^#[0-9a-f]{6}$/i.test(brandColor) ? brandColor : "#14b8a6"}
                  onChange={(e) => setBrandColor(e.target.value)}
                  style={{ width: 28, height: 24, border: "none", background: "transparent", cursor: "pointer", padding: 0 }}
                />
                <input
                  className="input mono"
                  style={{ width: 92, padding: "4px 8px", fontSize: 12 }}
                  value={brandColor}
                  onChange={(e) => setBrandColor(e.target.value)}
                />
              </div>
            </div>

            <div>
              <label className="field-label">Booking page theme</label>
              <div className="segmented">
                {(["auto", "light", "dark"] as const).map((th) => (
                  <button
                    key={th}
                    type="button"
                    className={`seg-btn ${bookingTheme === th ? "active" : ""}`}
                    onClick={() => setBookingTheme(th)}
                  >
                    {th === "auto" ? "Auto (invitee OS)" : th.charAt(0).toUpperCase() + th.slice(1)}
                  </button>
                ))}
              </div>
            </div>
          </div>

          <div className="grid-2" style={{ gap: 16, alignItems: "end" }}>
            <div>
              <label className="field-label">Logo or avatar URL (https://)</label>
              <input
                className="input mono"
                type="url"
                placeholder="https://yourdomain.com/logo.png"
                value={logoURL}
                onChange={(e) => setLogoURL(e.target.value)}
              />
            </div>

            <label style={{ display: "flex", alignItems: "center", gap: 8, fontSize: 13, color: "var(--text-primary)", cursor: "pointer", paddingBottom: 7 }}>
              <input
                type="checkbox"
                checked={hideBranding}
                onChange={(e) => setHideBranding(e.target.checked)}
              />
              Hide “Powered by VisiCal” footer on booking pages
            </label>
          </div>

          {eventTypes.length > 0 && (
            <div style={{ paddingTop: 10, borderTop: "1px solid var(--border)" }}>
              <div className="field-label" style={{ marginBottom: 10 }}>
                Live booking page preview
              </div>
              <Booking
                ownerSlug={account.slug}
                eventSlug={previewSlug}
                brandingOverride={{
                  welcome_message: welcomeMessage,
                  brand_color: /^#[0-9a-f]{6}$/i.test(brandColor) ? brandColor : "#14b8a6",
                  booking_theme: bookingTheme,
                  hide_branding: hideBranding,
                  logo_url: logoURL.startsWith("https://") ? logoURL : "",
                  time_format: timeFormat,
                }}
              />
            </div>
          )}
        </div>
      </div>

      {/* 3. Connected Apps (OAuth) */}
      <div className="panel">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">Connected apps</h2>
            <div className="muted" style={{ fontSize: 12, marginTop: 1 }}>
              Apps granted scoped OAuth access to your VisiCal calendar. Revoking stops access immediately.
            </div>
          </div>
          <span className="badge">{grants.length} connected</span>
        </div>
        <div>
          {grantsLoading ? (
            <div className="panel-pad muted" style={{ fontSize: 12.5 }}>
              Loading connected apps…
            </div>
          ) : grants.length === 0 ? (
            <div className="empty-state">
              No apps are connected to your VisiCal account yet.
            </div>
          ) : (
            grants.map((g) => (
              <div className="list-row" key={g.id}>
                <div style={{ minWidth: 0 }}>
                  <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                    <span className="row-title">{g.client_name || g.client_id}</span>
                    {g.scopes
                      .split(/\s+/)
                      .filter(Boolean)
                      .map((sc) => (
                        <span className="badge badge-accent mono" key={sc} style={{ fontSize: 11 }}>
                          {sc}
                        </span>
                      ))}
                  </div>
                  <div className="row-sub" style={{ marginTop: 2 }}>
                    Connected {formatTimestamp(g.created_at)} · Last used {formatTimestamp(g.last_used_at)}
                  </div>
                </div>
                <Button
                  className="btn btn-sm btn-danger"
                  type="button"
                  disabled={revokingGrantId === g.id}
                  onClick={() => revokeGrant(g)}
                >
                  {revokingGrantId === g.id ? "Revoking…" : "Revoke"}
                </Button>
              </div>
            ))
          )}
        </div>
      </div>

      {/* 4. Custom Domains */}
      <div className="panel">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">Custom Domain</h2>
            <div className="muted" style={{ fontSize: 12, marginTop: 1 }}>
              Serve booking pages from your own hostname with zero VisiCal branding.
            </div>
          </div>
        </div>
        <div className="panel-pad stack" style={{ gap: 10 }}>
          <div style={{ display: "flex", gap: 8 }}>
            <input
              className="input mono"
              placeholder="book.yourdomain.com"
              value={newDomain}
              onChange={(e) => setNewDomain(e.target.value)}
            />
            <Button className="btn" type="button" onClick={addDomain} disabled={!newDomain.trim()}>
              Add domain
            </Button>
          </div>
          {domains.length > 0 && (
            <div style={{ border: "1px solid var(--border)", borderRadius: 6 }}>
              {domains.map((d) => (
                <div className="list-row" key={d.id}>
                  <span className="mono" style={{ fontSize: 12.5 }}>{d.domain}</span>
                  <Button
                    className="btn btn-sm btn-danger"
                    type="button"
                    onClick={async () => {
                      await apiFetch(`/api/v1/custom-domains/${d.id}`, { method: "DELETE" });
                      await onRefresh();
                    }}
                  >
                    Remove
                  </Button>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>

      {/* 4. Dashboard Preferences & Data */}
      <div className="panel">
        <div className="panel-head">
          <h2 className="panel-title">App Preferences &amp; Data</h2>
        </div>
        <div>
          <div className="list-row">
            <div>
              <div className="row-title">Dashboard appearance</div>
              <div className="row-sub">Theme for cal.visioffice.app (independent of your public booking page theme).</div>
            </div>
            <div className="segmented">
              <button
                type="button"
                className={`seg-btn ${appTheme === "dark" ? "active" : ""}`}
                onClick={() => onChangeAppTheme("dark")}
              >
                Dark
              </button>
              <button
                type="button"
                className={`seg-btn ${appTheme === "light" ? "active" : ""}`}
                onClick={() => onChangeAppTheme("light")}
              >
                Light
              </button>
            </div>
          </div>

          <div className="list-row">
            <div>
              <div className="row-title">Sign out everywhere</div>
              <div className="row-sub">End every active browser session across all devices immediately.</div>
            </div>
            <Button className="btn btn-danger" type="button" onClick={signOutEverywhere} disabled={loggingOutAll}>
              {loggingOutAll ? "Signing out…" : "Sign out everywhere"}
            </Button>
          </div>

          <div className="list-row">
            <div>
              <div className="row-title">Export all data</div>
              <div className="row-sub">Download your schedules, event types, resources, bookings, and audit log as JSON.</div>
            </div>
            <Button className="btn" type="button" onClick={exportAllData} disabled={exporting}>
              {exporting ? "Exporting…" : "Export JSON"}
            </Button>
          </div>
        </div>
      </div>
    </form>
  );
}
