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

function tzShortAbbr(tz: string): string {
  try {
    const parts = new Intl.DateTimeFormat("en-US", {
      timeZone: tz,
      timeZoneName: "short",
    }).formatToParts(new Date());
    return parts.find((p) => p.type === "timeZoneName")?.value || "";
  } catch {
    return "";
  }
}

function formatDayKey(utcSec: number, tz: string): string {
  return new Intl.DateTimeFormat("en-CA", {
    timeZone: tz,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).format(new Date(utcSec * 1000));
}

function formatDayParts(utcSec: number, tz: string) {
  const dt = new Date(utcSec * 1000);
  return {
    monthShort: new Intl.DateTimeFormat("en-US", { timeZone: tz, month: "short" })
      .format(dt)
      .toUpperCase(),
    dayNum: new Intl.DateTimeFormat("en-US", { timeZone: tz, day: "numeric" }).format(dt),
    weekdayLong: new Intl.DateTimeFormat("en-US", { timeZone: tz, weekday: "long" }).format(dt),
    weekdayShort: new Intl.DateTimeFormat("en-US", { timeZone: tz, weekday: "short" }).format(dt),
    monthDayLong: new Intl.DateTimeFormat("en-US", {
      timeZone: tz,
      month: "long",
      day: "numeric",
    }).format(dt),
  };
}

function formatTimePill(utcSec: number, tz: string, use24h: boolean): string {
  return new Intl.DateTimeFormat(use24h ? "en-GB" : "en-US", {
    timeZone: tz,
    hour: use24h ? "2-digit" : "numeric",
    minute: "2-digit",
    hour12: !use24h,
  }).format(new Date(utcSec * 1000));
}

function formatDateLine(utcSec: number, tz: string): string {
  return new Intl.DateTimeFormat("en-US", {
    timeZone: tz,
    weekday: "long",
    month: "long",
    day: "numeric",
    year: "numeric",
  }).format(new Date(utcSec * 1000));
}

function formatTimeRangeLine(startUTC: number, endUTC: number, tz: string, use24h: boolean): string {
  const st = formatTimePill(startUTC, tz, use24h);
  const en = formatTimePill(endUTC, tz, use24h);
  const abbr = tzShortAbbr(tz);
  return abbr ? `${st} – ${en} (${abbr})` : `${st} – ${en}`;
}

function formatICSDate(utcSec: number): string {
  return new Date(utcSec * 1000)
    .toISOString()
    .replace(/[-:]/g, "")
    .replace(/\.\d{3}Z$/, "Z");
}

function downloadICS(conf: BookedConfirmation, hostName: string) {
  const loc = conf.meeting_url || conf.location || "";
  const lines = [
    "BEGIN:VCALENDAR",
    "VERSION:2.0",
    "PRODID:-//VisiCal//Openings//EN",
    "BEGIN:VEVENT",
    `UID:opening-${conf.start_utc}@visical.app`,
    `DTSTAMP:${formatICSDate(Math.floor(Date.now() / 1000))}`,
    `DTSTART:${formatICSDate(conf.start_utc)}`,
    `DTEND:${formatICSDate(conf.end_utc)}`,
    `SUMMARY:${conf.title.replace(/[\r\n]/g, " ")}`,
    loc ? `LOCATION:${loc.replace(/[\r\n]/g, " ")}` : "",
    `DESCRIPTION:Scheduled with ${hostName} via VisiCal`,
    "END:VEVENT",
    "END:VCALENDAR",
  ].filter(Boolean);
  const blob = new Blob([lines.join("\r\n")], { type: "text/calendar;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = "invite.ics";
  a.click();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

function renderTitle(raw: string) {
  const idx = raw.indexOf("<>");
  if (idx === -1) return raw;
  const left = raw.slice(0, idx).trim();
  const right = raw.slice(idx + 2).trim();
  return (
    <>
      <span>{left}</span>
      <span className="pub-offer-title-sep" aria-hidden="true">
        &harr;
      </span>
      <span>{right}</span>
    </>
  );
}

function ClockIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <circle cx="8" cy="8" r="6" />
      <path d="M8 4.8V8l2.2 1.3" />
    </svg>
  );
}

function VideoIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <rect x="1.8" y="4" width="8.7" height="8" rx="1.6" />
      <path d="M10.5 6.8l3.7-2v6.4l-3.7-2" />
    </svg>
  );
}

function PinIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <path d="M8 14s4.5-3.8 4.5-7.5a4.5 4.5 0 10-9 0C3.5 10.2 8 14 8 14z" />
      <circle cx="8" cy="6.5" r="1.5" />
    </svg>
  );
}

function GlobeIcon() {
  return (
    <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <circle cx="8" cy="8" r="6" />
      <path d="M2 8h12M8 2a9.5 9.5 0 010 12M8 2a9.5 9.5 0 000 12" />
    </svg>
  );
}

function CalendarIcon() {
  return (
    <svg width="15" height="15" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
      <rect x="2" y="3" width="12" height="11" rx="2" />
      <path d="M5 1.8v2.4M11 1.8v2.4M2 6.8h12" />
    </svg>
  );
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
  const [use24h, setUse24h] = useState(false);
  const [activeDayFilter, setActiveDayFilter] = useState<string>("all");
  const [selectedSlot, setSelectedSlot] = useState<SlotInterval | null>(null);

  const [inviteeName, setInviteeName] = useState("");
  const [inviteeEmail, setInviteeEmail] = useState("");
  const [showGuests, setShowGuests] = useState(false);
  const [guestsText, setGuestsText] = useState("");
  const [showNotes, setShowNotes] = useState(false);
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
    const map = new Map<
      string,
      { parts: ReturnType<typeof formatDayParts>; slots: SlotInterval[] }
    >();
    for (const sl of slots) {
      const key = formatDayKey(sl.start_utc, tz);
      let entry = map.get(key);
      if (!entry) {
        entry = { parts: formatDayParts(sl.start_utc, tz), slots: [] };
        map.set(key, entry);
      }
      entry.slots.push(sl);
    }
    return Array.from(map.entries());
  }, [data?.slots, tz]);

  const visibleDays = useMemo(() => {
    if (activeDayFilter === "all") return groupedDays;
    return groupedDays.filter(([k]) => k === activeDayFilter);
  }, [groupedDays, activeDayFilter]);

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
  const isVideo = data?.offer.conferencing === "google_meet" || data?.offer.conferencing === "teams";
  const totalOpenings = data?.slots.length || 0;

  return (
    <div
      className="public-page-shell pub-offer-shell"
      data-vc-theme={theme}
      style={{ "--pub-accent": accent } as React.CSSProperties}
    >
      <main className="pub-offer-wrap">
        {loading ? (
          <div className="pub-offer-card pub-offer-state-card" role="status" aria-live="polite">
            <div className="public-host-skeleton-avatar" />
            <div className="public-host-skeleton-line" style={{ width: 200 }} />
            <div className="public-host-skeleton-line" style={{ width: 280, opacity: 0.6 }} />
          </div>
        ) : notFound ? (
          <div className="pub-offer-card pub-offer-state-card" role="alert">
            <h1 className="pub-offer-state-title">Scheduling link not found</h1>
            <p className="pub-offer-state-sub">
              This link doesn&apos;t exist or may have been removed.
            </p>
            <a className="public-host-home-link" href="https://visical.app">
              Go to VisiCal &rarr;
            </a>
          </div>
        ) : error || !data ? (
          <div className="pub-offer-card pub-offer-state-card" role="alert">
            <div className="pub-offer-error">{error || "Scheduling link unavailable."}</div>
          </div>
        ) : confirmed ? (
          <div className="pub-offer-card pub-offer-confirmed-card">
            <div className="pub-offer-accent-top" aria-hidden="true" />
            <div className="pub-offer-confirmed-body">
              <div className="pub-offer-check-ring" aria-hidden="true">
                <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4" strokeLinecap="round" strokeLinejoin="round">
                  <path d="M5 13l4.5 4.5L19 7" />
                </svg>
              </div>
              <h1 className="pub-offer-confirmed-title">You&apos;re scheduled</h1>
              <p className="pub-offer-confirmed-sub">
                A calendar invitation has been sent to <strong>{confirmed.invitee_email}</strong>.
              </p>

              <div className="pub-offer-summary-box">
                <div className="pub-offer-summary-row">
                  <span className="pub-offer-summary-label">Meeting</span>
                  <span className="pub-offer-summary-val">{confirmed.title}</span>
                </div>
                <div className="pub-offer-summary-row">
                  <span className="pub-offer-summary-label">Date</span>
                  <span className="pub-offer-summary-val">
                    {formatDateLine(confirmed.start_utc, tz)}
                  </span>
                </div>
                <div className="pub-offer-summary-row">
                  <span className="pub-offer-summary-label">Time</span>
                  <span className="pub-offer-summary-val">
                    {formatTimeRangeLine(confirmed.start_utc, confirmed.end_utc, tz, use24h)}
                  </span>
                </div>
                {(confirmed.meeting_url || confirmed.location) && (
                  <div className="pub-offer-summary-row">
                    <span className="pub-offer-summary-label">Where</span>
                    <span className="pub-offer-summary-val">
                      {confirmed.meeting_url ? (
                        <a
                          href={confirmed.meeting_url}
                          target="_blank"
                          rel="noopener noreferrer"
                          className="pub-offer-link"
                        >
                          Join video meeting &rarr;
                        </a>
                      ) : (
                        confirmed.location
                      )}
                    </span>
                  </div>
                )}
              </div>

              <div className="pub-offer-confirmed-actions">
                {confirmed.meeting_url && (
                  <a
                    href={confirmed.meeting_url}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="pub-offer-primary-btn"
                  >
                    Join video meeting
                  </a>
                )}
                <button
                  type="button"
                  className="pub-offer-secondary-btn"
                  onClick={() => downloadICS(confirmed, data.owner_name)}
                >
                  <CalendarIcon />
                  Add to Calendar (.ics)
                </button>
              </div>
            </div>
          </div>
        ) : data.offer.status !== "open" ? (
          <div className="pub-offer-card pub-offer-state-card">
            <div className="pub-offer-accent-top" aria-hidden="true" />
            <div className="pub-offer-avatar" aria-hidden="true">
              {initialsOf(data.owner_name)}
            </div>
            <span className="pub-offer-status-pill">
              {data.offer.status === "booked" ? "Already booked" : "Link expired"}
            </span>
            <h1 className="pub-offer-state-title">
              {data.offer.status === "booked"
                ? "This time has already been booked"
                : "This scheduling link is no longer active"}
            </h1>
            <p className="pub-offer-state-sub">
              {data.offer.status === "booked" && data.offer.booked_start_utc
                ? `${formatDateLine(data.offer.booked_start_utc, tz)} · ${formatTimeRangeLine(
                    data.offer.booked_start_utc,
                    data.offer.booked_end_utc ||
                      data.offer.booked_start_utc + data.offer.duration_min * 60,
                    tz,
                    use24h,
                  )}`
                : `Reply to ${data.owner_name} if you need fresh times.`}
            </p>
          </div>
        ) : (
          <div className="pub-offer-card pub-offer-split">
            <div className="pub-offer-accent-top" aria-hidden="true" />

            {/* Left Column: Host & Meeting Info */}
            <aside className="pub-offer-info">
              <div className="pub-offer-host-row">
                {data.branding?.logo_url ? (
                  <img
                    src={data.branding.logo_url}
                    alt={data.owner_name}
                    className="pub-offer-logo"
                  />
                ) : (
                  <div className="pub-offer-avatar" aria-hidden="true">
                    {initialsOf(data.owner_name)}
                  </div>
                )}
                <div className="pub-offer-host-meta">
                  <div className="pub-offer-host-name">{data.owner_name}</div>
                  {data.offer.invitee_name && (
                    <span className="pub-offer-personal-pill">
                      For {data.offer.invitee_name}
                    </span>
                  )}
                </div>
              </div>

              <h1 className="pub-offer-title">{renderTitle(data.offer.title)}</h1>

              <div className="pub-offer-meta-list">
                <div className="pub-offer-meta-item">
                  <ClockIcon />
                  <span>{data.offer.duration_min} minutes</span>
                </div>
                {locText && (
                  <div className="pub-offer-meta-item">
                    {isVideo ? <VideoIcon /> : <PinIcon />}
                    <span>{locText}</span>
                  </div>
                )}
              </div>

              {data.offer.description && (
                <p className="pub-offer-desc">{data.offer.description}</p>
              )}

              <div className="pub-offer-tz-block">
                <div className="pub-offer-tz-head">
                  <span className="pub-offer-tz-label">
                    <GlobeIcon />
                    Time zone
                  </span>
                  <div className="pub-offer-ampm" role="group" aria-label="Time format">
                    <button
                      type="button"
                      className={!use24h ? "active" : ""}
                      onClick={() => setUse24h(false)}
                    >
                      12h
                    </button>
                    <button
                      type="button"
                      className={use24h ? "active" : ""}
                      onClick={() => setUse24h(true)}
                    >
                      24h
                    </button>
                  </div>
                </div>
                <select
                  aria-label="Time zone"
                  className="pub-offer-select"
                  value={tz}
                  onChange={(e) => setTZ(e.target.value)}
                >
                  {tzOptions.map((z) => {
                    const abbr = tzShortAbbr(z);
                    return (
                      <option key={z} value={z}>
                        {z.replace(/_/g, " ")}
                        {abbr ? ` (${abbr})` : ""}
                      </option>
                    );
                  })}
                </select>
              </div>
            </aside>

            {/* Right Column: Time Picker OR Confirm Form */}
            <section className="pub-offer-main">
              {!selectedSlot ? (
                <>
                  <div className="pub-offer-main-head">
                    <h2>Select a time</h2>
                    {totalOpenings > 0 && (
                      <span className="pub-offer-count-pill">
                        {totalOpenings} {totalOpenings === 1 ? "time" : "times"}
                      </span>
                    )}
                  </div>

                  {groupedDays.length > 2 && (
                    <div className="pub-offer-day-tabs" role="tablist">
                      <button
                        type="button"
                        role="tab"
                        aria-selected={activeDayFilter === "all"}
                        className={`pub-offer-day-tab${activeDayFilter === "all" ? " active" : ""}`}
                        onClick={() => setActiveDayFilter("all")}
                      >
                        All days
                      </button>
                      {groupedDays.map(([dayKey, grp]) => (
                        <button
                          key={dayKey}
                          type="button"
                          role="tab"
                          aria-selected={activeDayFilter === dayKey}
                          className={`pub-offer-day-tab${activeDayFilter === dayKey ? " active" : ""}`}
                          onClick={() => setActiveDayFilter(dayKey)}
                        >
                          {grp.parts.weekdayShort} {grp.parts.dayNum}
                        </button>
                      ))}
                    </div>
                  )}

                  {visibleDays.length === 0 ? (
                    <div className="pub-offer-empty">
                      <p>
                        None of the offered times are still open. Please reply to{" "}
                        <strong>{data.owner_name}</strong> for fresh openings.
                      </p>
                    </div>
                  ) : (
                    <div className="pub-offer-days">
                      {visibleDays.map(([dayKey, grp]) => (
                        <div key={dayKey} className="pub-offer-day-block">
                          <div className="pub-offer-day-header">
                            <div className="pub-offer-date-chip" aria-hidden="true">
                              <span className="pub-offer-date-mon">{grp.parts.monthShort}</span>
                              <span className="pub-offer-date-num">{grp.parts.dayNum}</span>
                            </div>
                            <div className="pub-offer-day-titles">
                              <div className="pub-offer-day-wk">{grp.parts.weekdayLong}</div>
                              <div className="pub-offer-day-md">{grp.parts.monthDayLong}</div>
                            </div>
                          </div>
                          <div className="pub-offer-slots-grid">
                            {grp.slots.map((sl) => (
                              <button
                                key={sl.start_utc}
                                type="button"
                                className="pub-offer-slot-btn"
                                onClick={() => setSelectedSlot(sl)}
                              >
                                <span>{formatTimePill(sl.start_utc, tz, use24h)}</span>
                              </button>
                            ))}
                          </div>
                        </div>
                      ))}
                    </div>
                  )}
                </>
              ) : (
                <form className="pub-offer-form" onSubmit={handleBook}>
                  <div className="pub-offer-form-top">
                    <button
                      type="button"
                      className="pub-offer-back-btn"
                      onClick={() => {
                        setSelectedSlot(null);
                        setSubmitError(null);
                      }}
                    >
                      &larr; Change time
                    </button>
                  </div>

                  <div className="pub-offer-chosen-banner">
                    <div className="pub-offer-chosen-icon" aria-hidden="true">
                      <CalendarIcon />
                    </div>
                    <div>
                      <div className="pub-offer-chosen-date">
                        {formatDateLine(selectedSlot.start_utc, tz)}
                      </div>
                      <div className="pub-offer-chosen-time">
                        {formatTimeRangeLine(selectedSlot.start_utc, selectedSlot.end_utc, tz, use24h)}
                      </div>
                    </div>
                  </div>

                  <div className="pub-offer-field-grid">
                    <label className="pub-offer-field">
                      <span>Your name *</span>
                      <input
                        className="pub-offer-input"
                        required
                        autoFocus={!inviteeName}
                        value={inviteeName}
                        onChange={(e) => setInviteeName(e.target.value)}
                        placeholder="Alex Rivera"
                      />
                    </label>
                    <label className="pub-offer-field">
                      <span>Your email *</span>
                      <input
                        className="pub-offer-input"
                        type="email"
                        required
                        value={inviteeEmail}
                        onChange={(e) => setInviteeEmail(e.target.value)}
                        placeholder="alex@company.com"
                      />
                    </label>
                  </div>

                  {(data.offer.questions || []).map((q) => (
                    <label key={q.id} className="pub-offer-field">
                      <span>
                        {q.label}
                        {q.required ? " *" : ""}
                      </span>
                      {q.type === "textarea" ? (
                        <textarea
                          className="pub-offer-input"
                          rows={2}
                          required={q.required}
                          value={answers[q.id] || ""}
                          onChange={(e) =>
                            setAnswers((prev) => ({ ...prev, [q.id]: e.target.value }))
                          }
                        />
                      ) : (
                        <input
                          className="pub-offer-input"
                          required={q.required}
                          value={answers[q.id] || ""}
                          onChange={(e) =>
                            setAnswers((prev) => ({ ...prev, [q.id]: e.target.value }))
                          }
                        />
                      )}
                    </label>
                  ))}

                  <div className="pub-offer-extras-row">
                    {!showGuests && (
                      <button
                        type="button"
                        className="pub-offer-text-btn"
                        onClick={() => setShowGuests(true)}
                      >
                        + Add guests
                      </button>
                    )}
                    {!showNotes && (
                      <button
                        type="button"
                        className="pub-offer-text-btn"
                        onClick={() => setShowNotes(true)}
                      >
                        + Add notes
                      </button>
                    )}
                  </div>

                  {showGuests && (
                    <label className="pub-offer-field">
                      <span>Additional guests (comma-separated emails)</span>
                      <input
                        className="pub-offer-input"
                        value={guestsText}
                        onChange={(e) => setGuestsText(e.target.value)}
                        placeholder="teammate@company.com"
                      />
                    </label>
                  )}

                  {showNotes && (
                    <label className="pub-offer-field">
                      <span>Notes</span>
                      <textarea
                        className="pub-offer-input"
                        rows={3}
                        value={notes}
                        onChange={(e) => setNotes(e.target.value)}
                        placeholder="Anything helpful to share ahead of our meeting"
                      />
                    </label>
                  )}

                  {submitError && (
                    <div className="pub-offer-error" role="alert">
                      {submitError}
                    </div>
                  )}

                  <button
                    type="submit"
                    className="pub-offer-primary-btn pub-offer-submit-btn"
                    disabled={submitting}
                  >
                    {submitting ? "Confirming…" : "Confirm booking"}
                  </button>
                </form>
              )}
            </section>
          </div>
        )}

        {!hideBranding && (
          <footer className="public-host-footer">
            <a href="https://visical.app" target="_blank" rel="noopener noreferrer">
              Powered by <strong>VisiCal</strong>
            </a>
          </footer>
        )}
      </main>
    </div>
  );
}
