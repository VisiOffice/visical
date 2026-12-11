import React, { useEffect, useMemo, useState } from "react";
import type { BookingBranding } from "@visioffice/booking";

interface OfferQuestion {
  id: string;
  label: string;
  type: "text" | "textarea" | "select" | string;
  required?: boolean;
  options?: string[];
}

interface SlotInterval {
  start_utc: number;
  end_utc: number;
}

interface PublicSlotOfferResponse {
  owner_slug: string;
  owner_name: string;
  owner_timezone: string;
  branding: BookingBranding;
  offer: {
    id: string;
    token: string;
    title: string;
    title_template: string;
    description: string;
    duration_min: number;
    timezone: string;
    conferencing: string;
    location: string;
    invitee_name: string;
    invitee_email: string;
    questions: OfferQuestion[];
    status: "open" | "booked" | "released" | "expired";
    booked_start_utc?: number;
    booked_end_utc?: number;
    expires_at?: number;
  };
  slots: SlotInterval[];
}

interface BookedConfirmation {
  title: string;
  start_utc: number;
  end_utc: number;
  location?: string;
  meeting_url?: string;
  invitee_name: string;
  invitee_email: string;
}

function initialsOf(name: string): string {
  const parts = (name || "V").trim().split(/\s+/).filter(Boolean);
  if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase();
  return (parts[0][0] + parts[parts.length - 1][0]).toUpperCase();
}

function detectBrowserTZ(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

function conferencingLabel(conf: string, loc: string): string {
  if (conf === "google_meet") return "Google Meet";
  if (conf === "teams") return "Microsoft Teams";
  if (loc) return loc;
  return "";
}

function formatDayKey(utcSec: number, tz: string): string {
  return new Intl.DateTimeFormat("en-CA", {
    timeZone: tz,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).format(new Date(utcSec * 1000));
}

function formatDayHeading(utcSec: number, tz: string): string {
  const dt = new Date(utcSec * 1000);
  const datePart = new Intl.DateTimeFormat("en-US", {
    timeZone: tz,
    month: "long",
    day: "numeric",
  }).format(dt);
  const weekday = new Intl.DateTimeFormat("en-US", {
    timeZone: tz,
    weekday: "long",
  }).format(dt);
  return `${datePart} (${weekday})`;
}

function formatTimePill(utcSec: number, tz: string): string {
  return new Intl.DateTimeFormat("en-US", {
    timeZone: tz,
    hour: "numeric",
    minute: "2-digit",
  }).format(new Date(utcSec * 1000));
}

function formatFullRange(startUTC: number, endUTC: number, tz: string): string {
  const st = new Date(startUTC * 1000);
  const en = new Date(endUTC * 1000);
  const dateStr = new Intl.DateTimeFormat("en-US", {
    timeZone: tz,
    weekday: "long",
    month: "long",
    day: "numeric",
    year: "numeric",
  }).format(st);
  const startTime = new Intl.DateTimeFormat("en-US", {
    timeZone: tz,
    hour: "numeric",
    minute: "2-digit",
  }).format(st);
  const endTime = new Intl.DateTimeFormat("en-US", {
    timeZone: tz,
    hour: "numeric",
    minute: "2-digit",
    timeZoneName: "short",
  }).format(en);
  return `${dateStr} · ${startTime} – ${endTime}`;
}

const COMMON_TIMEZONES = [
  "America/Los_Angeles",
  "America/Denver",
  "America/Chicago",
  "America/New_York",
  "America/Toronto",
  "America/Sao_Paulo",
  "Europe/London",
  "Europe/Paris",
  "Europe/Berlin",
  "Asia/Dubai",
  "Asia/Kolkata",
  "Asia/Singapore",
  "Asia/Tokyo",
  "Australia/Sydney",
  "UTC",
];

interface PublicSlotOfferPageProps {
  ownerSlug: string;
  token: string;
}

export function PublicSlotOfferPage({ ownerSlug, token }: PublicSlotOfferPageProps) {
  const [data, setData] = useState<PublicSlotOfferResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [notFound, setNotFound] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [tz, setTZ] = useState(() => detectBrowserTZ());
  const [selectedSlot, setSelectedSlot] = useState<SlotInterval | null>(null);
  const [inviteeName, setInviteeName] = useState("");
  const [inviteeEmail, setInviteeEmail] = useState("");
  const [guestsText, setGuestsText] = useState("");
  const [notes, setNotes] = useState("");
  const [answers, setAnswers] = useState<Record<string, string>>({});
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState<string | null>(null);
  const [confirmed, setConfirmed] = useState<BookedConfirmation | null>(null);

  useEffect(() => {
    let cancelled = false;
    async function load() {
      setLoading(true);
      setNotFound(false);
      setError(null);
      try {
        const res = await fetch(
          `/api/v1/public/slot-offers/${encodeURIComponent(ownerSlug)}/${encodeURIComponent(token)}`,
        );
        if (res.status === 404) {
          if (!cancelled) setNotFound(true);
          return;
        }
        if (!res.ok) {
          throw new Error("Could not load this scheduling link.");
        }
        const json = (await res.json()) as PublicSlotOfferResponse;
        if (cancelled) return;
        setData(json);
        if (json.offer.invitee_name) setInviteeName(json.offer.invitee_name);
        if (json.offer.invitee_email) setInviteeEmail(json.offer.invitee_email);
        if (json.slots.length === 1) {
          setSelectedSlot(json.slots[0]);
        }
        const hide = Boolean(json.branding?.hide_branding);
        document.title = hide
          ? `${json.offer.title} — Pick a time`
          : `${json.offer.title} — Pick a time | VisiCal`;
      } catch (e) {
        if (!cancelled) {
          setError(e instanceof Error ? e.message : "Could not load this scheduling link.");
        }
      } finally {
        if (!cancelled) setLoading(false);
      }
    }
    load();
    return () => {
      cancelled = true;
    };
  }, [ownerSlug, token]);

  const groupedDays = useMemo(() => {
    const slots = data?.slots || [];
    const map = new Map<string, { heading: string; slots: SlotInterval[] }>();
    for (const sl of slots) {
      const key = formatDayKey(sl.start_utc, tz);
      let entry = map.get(key);
      if (!entry) {
        entry = { heading: formatDayHeading(sl.start_utc, tz), slots: [] };
        map.set(key, entry);
      }
      entry.slots.push(sl);
    }
    return Array.from(map.entries());
  }, [data?.slots, tz]);

  const tzOptions = useMemo(() => {
    const set = new Set<string>(COMMON_TIMEZONES);
    set.add(tz);
    if (data?.offer.timezone) set.add(data.offer.timezone);
    return Array.from(set);
  }, [tz, data?.offer.timezone]);

  async function handleBook(e: React.FormEvent) {
    e.preventDefault();
    if (!selectedSlot || !data) return;
    setSubmitting(true);
    setSubmitError(null);
    try {
      const guests = guestsText
        .split(/[\n,;]+/)
        .map((s) => s.trim())
        .filter(Boolean);
      const res = await fetch(
        `/api/v1/public/slot-offers/${encodeURIComponent(ownerSlug)}/${encodeURIComponent(token)}/book`,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            start_utc: selectedSlot.start_utc,
            invitee_name: inviteeName.trim(),
            invitee_email: inviteeEmail.trim(),
            invitee_timezone: tz,
            guests,
            notes: notes.trim(),
            answers,
          }),
        },
      );
      const body = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(body?.error || "Could not confirm booking.");
      }
      setConfirmed({
        title: body.title || data.offer.title,
        start_utc: body.start_utc || selectedSlot.start_utc,
        end_utc: body.end_utc || selectedSlot.end_utc,
        location: body.location,
        meeting_url: body.meeting_url,
        invitee_name: body.invitee_name || inviteeName.trim(),
        invitee_email: body.invitee_email || inviteeEmail.trim(),
      });
    } catch (err) {
      setSubmitError(err instanceof Error ? err.message : "Could not confirm booking.");
    } finally {
      setSubmitting(false);
    }
  }

  const theme = data?.branding?.booking_theme || "auto";
  const accent = data?.branding?.brand_color || "#14b8a6";
  const hideBranding = Boolean(data?.branding?.hide_branding);
  const locText = data ? conferencingLabel(data.offer.conferencing, data.offer.location) : "";

  return (
    <div
      className="public-page-shell"
      data-vc-theme={theme}
      style={{ "--pub-accent": accent } as React.CSSProperties}
    >
      <main className="public-host-container" style={{ maxWidth: 680 }}>
        {loading ? (
          <div className="public-host-card public-host-state" role="status" aria-live="polite">
            <div className="public-host-skeleton-avatar" />
            <div className="public-host-skeleton-line" style={{ width: 200 }} />
            <div className="public-host-skeleton-line" style={{ width: 280, opacity: 0.6 }} />
          </div>
        ) : notFound ? (
          <div className="public-host-card public-host-state" role="alert">
            <h1 className="public-host-notfound-title">Scheduling link not found</h1>
            <p className="public-host-muted">
              This time offer link doesn&apos;t exist or may have been removed.
            </p>
            <a className="public-host-home-link" href="https://visical.app">
              Go to VisiCal &rarr;
            </a>
          </div>
        ) : error || !data ? (
          <div className="public-host-card public-host-state" role="alert">
            <div className="vc-error">{error || "Scheduling link unavailable."}</div>
          </div>
        ) : confirmed ? (
          <div className="public-host-card" style={{ padding: 28, textAlign: "center" }}>
            <div
              style={{
                width: 48,
                height: 48,
                borderRadius: "50%",
                background: "color-mix(in srgb, var(--pub-accent) 18%, transparent)",
                color: "var(--pub-accent)",
                display: "inline-flex",
                alignItems: "center",
                justifyContent: "center",
                fontSize: 22,
                fontWeight: 700,
                marginBottom: 14,
              }}
            >
              ✓
            </div>
            <h1 style={{ margin: "0 0 8px", fontSize: 22 }}>{confirmed.title}</h1>
            <p className="public-host-muted" style={{ margin: "0 0 18px", fontSize: 15 }}>
              {formatFullRange(confirmed.start_utc, confirmed.end_utc, tz)}
            </p>
            {confirmed.meeting_url && (
              <p style={{ margin: "0 0 14px" }}>
                <a
                  href={confirmed.meeting_url}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="btn btn-primary btn-sm"
                >
                  Join video meeting &rarr;
                </a>
              </p>
            )}
            {confirmed.location && !confirmed.meeting_url && (
              <p className="public-host-muted" style={{ margin: "0 0 14px", fontSize: 13.5 }}>
                Location: {confirmed.location}
              </p>
            )}
            <p className="public-host-muted" style={{ margin: 0, fontSize: 13 }}>
              A calendar invitation has been sent to <strong>{confirmed.invitee_email}</strong>.
            </p>
          </div>
        ) : data.offer.status !== "open" ? (
          <div className="public-host-card public-host-state">
            <div className="public-host-avatar" aria-hidden="true" style={{ margin: "0 auto 12px" }}>
              {initialsOf(data.owner_name)}
            </div>
            <h1 style={{ margin: "0 0 8px", fontSize: 20 }}>
              {data.offer.status === "booked"
                ? "This time has already been booked"
                : "This scheduling link is no longer active"}
            </h1>
            <p className="public-host-muted" style={{ margin: 0, fontSize: 14 }}>
              {data.offer.status === "booked" && data.offer.booked_start_utc
                ? `Booked for ${formatFullRange(data.offer.booked_start_utc, data.offer.booked_end_utc || data.offer.booked_start_utc + data.offer.duration_min * 60, tz)}.`
                : `Reach out to ${data.owner_name} if you need fresh times.`}
            </p>
          </div>
        ) : (
          <>
            <div className="public-host-card" style={{ padding: 24 }}>
              <header style={{ display: "flex", alignItems: "center", gap: 14, marginBottom: 16 }}>
                {data.branding?.logo_url ? (
                  <img
                    src={data.branding.logo_url}
                    alt={data.owner_name}
                    className="public-host-logo"
                    style={{ width: 46, height: 46, margin: 0 }}
                  />
                ) : (
                  <div className="public-host-avatar" aria-hidden="true" style={{ width: 46, height: 46, margin: 0, fontSize: 16 }}>
                    {initialsOf(data.owner_name)}
                  </div>
                )}
                <div style={{ minWidth: 0 }}>
                  <div className="public-host-muted" style={{ fontSize: 12.5 }}>
                    {data.owner_name}
                  </div>
                  <h1 style={{ margin: "2px 0 0", fontSize: 20, lineHeight: 1.25 }}>
                    {data.offer.title}
                  </h1>
                </div>
              </header>

              <div className="public-et-meta" style={{ marginBottom: data.offer.description ? 12 : 18 }}>
                <span className="public-et-pill">{data.offer.duration_min} min</span>
                {locText && <span className="public-et-pill">{locText}</span>}
                <select
                  aria-label="Timezone"
                  className="input"
                  value={tz}
                  onChange={(e) => setTZ(e.target.value)}
                  style={{
                    width: "auto",
                    padding: "4px 10px",
                    fontSize: 12.5,
                    marginLeft: "auto",
                  }}
                >
                  {tzOptions.map((z) => (
                    <option key={z} value={z}>
                      {z}
                    </option>
                  ))}
                </select>
              </div>

              {data.offer.description && (
                <p className="public-host-muted" style={{ margin: "0 0 18px", fontSize: 14, whiteSpace: "pre-wrap" }}>
                  {data.offer.description}
                </p>
              )}

              {groupedDays.length === 0 ? (
                <div style={{ padding: "18px 0", textAlign: "center" }}>
                  <p className="public-host-muted" style={{ margin: 0 }}>
                    None of the offered times are still open. Please reply to {data.owner_name} for new times.
                  </p>
                </div>
              ) : (
                <div style={{ display: "grid", gap: 16 }}>
                  {groupedDays.map(([dayKey, grp]) => (
                    <div key={dayKey}>
                      <div style={{ fontWeight: 600, fontSize: 13.5, marginBottom: 8 }}>
                        {grp.heading}
                      </div>
                      <div style={{ display: "flex", flexWrap: "wrap", gap: 8 }}>
                        {grp.slots.map((sl) => {
                          const active = selectedSlot?.start_utc === sl.start_utc;
                          return (
                            <button
                              key={sl.start_utc}
                              type="button"
                              onClick={() => setSelectedSlot(sl)}
                              className={`btn btn-sm ${active ? "btn-primary" : ""}`}
                              style={{
                                minWidth: 92,
                                justifyContent: "center",
                                borderColor: active ? "var(--pub-accent)" : undefined,
                                background: active ? "var(--pub-accent)" : undefined,
                              }}
                            >
                              {formatTimePill(sl.start_utc, tz)}
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  ))}
                </div>
              )}

              {selectedSlot && (
                <form
                  onSubmit={handleBook}
                  style={{
                    marginTop: 22,
                    paddingTop: 20,
                    borderTop: "1px solid var(--border, rgba(148,163,184,0.2))",
                    display: "grid",
                    gap: 12,
                  }}
                >
                  <div style={{ fontSize: 13.5, fontWeight: 600 }}>
                    Selected: {formatFullRange(selectedSlot.start_utc, selectedSlot.end_utc, tz)}
                  </div>
                  <div style={{ display: "grid", gridTemplateColumns: "1fr 1fr", gap: 10 }}>
                    <label style={{ display: "grid", gap: 4, fontSize: 12.5 }}>
                      <span>Your name</span>
                      <input
                        className="input"
                        required
                        value={inviteeName}
                        onChange={(e) => setInviteeName(e.target.value)}
                        placeholder="Alex Rivera"
                      />
                    </label>
                    <label style={{ display: "grid", gap: 4, fontSize: 12.5 }}>
                      <span>Your email</span>
                      <input
                        className="input"
                        type="email"
                        required
                        value={inviteeEmail}
                        onChange={(e) => setInviteeEmail(e.target.value)}
                        placeholder="alex@company.com"
                      />
                    </label>
                  </div>

                  {(data.offer.questions || []).map((q) => (
                    <label key={q.id} style={{ display: "grid", gap: 4, fontSize: 12.5 }}>
                      <span>
                        {q.label}
                        {q.required ? " *" : ""}
                      </span>
                      {q.type === "textarea" ? (
                        <textarea
                          className="input"
                          rows={2}
                          required={q.required}
                          value={answers[q.id] || ""}
                          onChange={(e) => setAnswers((prev) => ({ ...prev, [q.id]: e.target.value }))}
                        />
                      ) : (
                        <input
                          className="input"
                          required={q.required}
                          value={answers[q.id] || ""}
                          onChange={(e) => setAnswers((prev) => ({ ...prev, [q.id]: e.target.value }))}
                        />
                      )}
                    </label>
                  ))}

                  <label style={{ display: "grid", gap: 4, fontSize: 12.5 }}>
                    <span>Additional guests (optional, comma-separated emails)</span>
                    <input
                      className="input"
                      value={guestsText}
                      onChange={(e) => setGuestsText(e.target.value)}
                      placeholder="teammate@company.com"
                    />
                  </label>

                  <label style={{ display: "grid", gap: 4, fontSize: 12.5 }}>
                    <span>Notes (optional)</span>
                    <textarea
                      className="input"
                      rows={2}
                      value={notes}
                      onChange={(e) => setNotes(e.target.value)}
                      placeholder="Anything helpful to know ahead of our meeting"
                    />
                  </label>

                  {submitError && (
                    <div className="vc-error" role="alert">
                      {submitError}
                    </div>
                  )}

                  <button
                    type="submit"
                    className="btn btn-primary"
                    disabled={submitting}
                    style={{
                      background: "var(--pub-accent)",
                      borderColor: "var(--pub-accent)",
                      justifyContent: "center",
                    }}
                  >
                    {submitting ? "Confirming…" : "Confirm booking"}
                  </button>
                </form>
              )}
            </div>

            {!hideBranding && (
              <footer className="public-host-footer">
                <a href="https://visical.app" target="_blank" rel="noopener noreferrer">
                  Powered by <strong>VisiCal</strong>
                </a>
              </footer>
            )}
          </>
        )}
      </main>
    </div>
  );
}
