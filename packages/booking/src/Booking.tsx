import React, { useEffect, useMemo, useState } from "react";
import { Button } from "@ui-sdk/react/button";
import "./styles.css";

export interface SlotInterval {
  start_utc: number;
  end_utc: number;
}

export interface EventTypePublic {
  id: string;
  slug: string;
  name: string;
  description: string;
  duration_min: number;
  location_type: string;
  location_value: string;
  requires_approval: boolean;
  questions: Array<{
    id: string;
    label: string;
    type: string;
    required: boolean;
    options?: string[];
  }>;
}

export interface BookingResult {
  id: string;
  start_utc: number;
  end_utc: number;
  status: string;
  cancel_token?: string;
  reschedule_token?: string;
}

export interface BookingBranding {
  welcome_message?: string;
  brand_color?: string;
  booking_theme?: "auto" | "light" | "dark";
  hide_branding?: boolean;
  logo_url?: string;
  time_format?: "12h" | "24h";
}

export interface BookingProps {
  /** Base URL of the VisiCal API, e.g. "https://visical.app" or "" for same-origin */
  apiBaseUrl?: string;
  ownerSlug: string;
  eventSlug: string;
  /** Optional pre-selected slot start unix timestamp (e.g. from a Slots one-click link) */
  initialSlotUTC?: number;
  /** Optional external reference attached by an embedding product (e.g. lease_id) */
  externalRef?: string;
  /** Invoked after a booking is confirmed or submitted for approval */
  onBooked?: (booking: BookingResult) => void;
  /** Hide the subtle footer link */
  hideBranding?: boolean;
  /** Optional live branding override (used by host Settings live preview) */
  brandingOverride?: BookingBranding;
  /** Update document.title when rendered as a standalone booking page */
  updateDocumentTitle?: boolean;
  /** Optional callback fired once host metadata & branding are loaded */
  onMetaLoaded?: (meta: { owner_name: string; branding: BookingBranding }) => void;
}

function contrastInk(hex: string): string {
  const m = /^#([0-9a-f]{6})$/i.exec(hex || "");
  if (!m) return "#ffffff";
  const n = parseInt(m[1], 16);
  const r = (n >> 16) & 255;
  const g = (n >> 8) & 255;
  const b = n & 255;
  const lum = (0.299 * r + 0.587 * g + 0.114 * b) / 255;
  return lum > 0.62 ? "#041311" : "#ffffff";
}

function detectTimezone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

function formatDayKey(utcSec: number, tz: string): string {
  const d = new Date(utcSec * 1000);
  return new Intl.DateTimeFormat("en-CA", {
    timeZone: tz,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).format(d);
}

function formatDayLabel(utcSec: number, tz: string): string {
  return new Intl.DateTimeFormat(undefined, {
    timeZone: tz,
    weekday: "short",
    month: "short",
    day: "numeric",
  }).format(new Date(utcSec * 1000));
}

function formatTime(utcSec: number, tz: string, hour12?: boolean): string {
  return new Intl.DateTimeFormat(undefined, {
    timeZone: tz,
    hour: "numeric",
    minute: "2-digit",
    hour12,
  }).format(new Date(utcSec * 1000));
}

export function Booking({
  apiBaseUrl = "",
  ownerSlug,
  eventSlug,
  initialSlotUTC,
  externalRef,
  onBooked,
  hideBranding = false,
  brandingOverride,
  updateDocumentTitle = false,
  onMetaLoaded,
}: BookingProps) {
  const base = apiBaseUrl.replace(/\/$/, "");
  const [ownerName, setOwnerName] = useState("");
  const [branding, setBranding] = useState<BookingBranding>({});
  const [eventType, setEventType] = useState<EventTypePublic | null>(null);
  const [slots, setSlots] = useState<SlotInterval[]>([]);
  const [timezone, setTimezone] = useState<string>(detectTimezone);
  const [selectedDay, setSelectedDay] = useState<string>("");
  const [selectedSlot, setSelectedSlot] = useState<SlotInterval | null>(null);
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [notes, setNotes] = useState("");
  const [answers, setAnswers] = useState<Record<string, string>>({});
  const [loading, setLoading] = useState(true);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [booked, setBooked] = useState<BookingResult | null>(null);

  useEffect(() => {
    let cancelled = false;
    async function load() {
      setLoading(true);
      setError(null);
      setSelectedSlot(null);
      setBooked(null);
      try {
        const metaRes = await fetch(
          `${base}/api/v1/public/events/${encodeURIComponent(ownerSlug)}/${encodeURIComponent(eventSlug)}`,
        );
        if (!metaRes.ok) {
          throw new Error("Booking page not found.");
        }
        const meta = await metaRes.json();
        const now = new Date();
        const end = new Date(now.getTime() + 14 * 86400 * 1000);
        const slotsRes = await fetch(
          `${base}/api/v1/public/events/${encodeURIComponent(ownerSlug)}/${encodeURIComponent(eventSlug)}/slots?start=${encodeURIComponent(now.toISOString())}&end=${encodeURIComponent(end.toISOString())}`,
        );
        if (!slotsRes.ok) {
          throw new Error("Failed to load available times.");
        }
        const slotsData = await slotsRes.json();
        if (cancelled) return;
        setOwnerName(meta.owner_name || ownerSlug);
        setBranding(meta.branding || {});
        setEventType(meta.event_type);
        onMetaLoaded?.({
          owner_name: meta.owner_name || ownerSlug,
          branding: meta.branding || {},
        });
        if (updateDocumentTitle && meta.event_type?.name) {
          const hide = hideBranding || Boolean(meta.branding?.hide_branding);
          document.title = hide
            ? `${meta.event_type.name} — ${meta.owner_name || ownerSlug}`
            : `${meta.event_type.name} — ${meta.owner_name || ownerSlug} | VisiCal`;
        }
        const list: SlotInterval[] = slotsData.slots || [];
        setSlots(list);

        if (initialSlotUTC) {
          const match = list.find((s) => s.start_utc === initialSlotUTC);
          if (match) {
            setSelectedDay(formatDayKey(match.start_utc, timezone));
            setSelectedSlot(match);
            return;
          }
        }
        if (list.length > 0) {
          setSelectedDay(formatDayKey(list[0].start_utc, timezone));
        }
      } catch (e) {
        if (!cancelled) {
          setError(e instanceof Error ? e.message : "Failed to load availability.");
        }
      } finally {
        if (!cancelled) setLoading(false);
      }
    }
    load();
    return () => {
      cancelled = true;
    };
  }, [base, ownerSlug, eventSlug, initialSlotUTC]);

  const groupedByDay = useMemo(() => {
    const map = new Map<string, { label: string; slots: SlotInterval[] }>();
    for (const s of slots) {
      const key = formatDayKey(s.start_utc, timezone);
      let entry = map.get(key);
      if (!entry) {
        entry = { label: formatDayLabel(s.start_utc, timezone), slots: [] };
        map.set(key, entry);
      }
      entry.slots.push(s);
    }
    return Array.from(map.entries());
  }, [slots, timezone]);

  const activeSlots = useMemo(() => {
    const found = groupedByDay.find(([k]) => k === selectedDay);
    return found ? found[1].slots : groupedByDay[0]?.[1].slots ?? [];
  }, [groupedByDay, selectedDay]);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!selectedSlot) return;
    setSubmitting(true);
    setError(null);
    try {
      const res = await fetch(
        `${base}/api/v1/public/events/${encodeURIComponent(ownerSlug)}/${encodeURIComponent(eventSlug)}/bookings`,
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({
            start_utc: selectedSlot.start_utc,
            invitee_name: name,
            invitee_email: email,
            invitee_timezone: timezone,
            answers,
            notes,
            external_ref: externalRef,
          }),
        },
      );
      const data = await res.json();
      if (!res.ok) {
        throw new Error(data.error || "That time is no longer available.");
      }
      setBooked(data);
      onBooked?.(data);
      if (typeof window !== "undefined" && window.parent !== window) {
        window.parent.postMessage({ type: "visical:booked", booking: data }, "*");
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : "Booking failed.");
    } finally {
      setSubmitting(false);
    }
  }

  if (loading) {
    return (
      <div className="vc-booking" role="status" aria-live="polite">
        <div className="vc-booking-main">Loading availability…</div>
      </div>
    );
  }

  if (!eventType) {
    return (
      <div className="vc-booking" role="alert">
        <div className="vc-booking-main">
          <div className="vc-error">{error || "Booking page unavailable."}</div>
        </div>
      </div>
    );
  }

  const effectiveBranding: BookingBranding = {
    ...branding,
    ...brandingOverride,
  };
  const accentColor = effectiveBranding.brand_color || "#14b8a6";
  const bookingTheme = effectiveBranding.booking_theme || "auto";
  const shouldHideBranding = hideBranding || Boolean(effectiveBranding.hide_branding);
  const hour12 = effectiveBranding.time_format === "24h" ? false : effectiveBranding.time_format === "12h" ? true : undefined;
  const themeStyle = {
    "--visical-accent": accentColor,
    "--visical-accent-text": contrastInk(accentColor),
  } as React.CSSProperties;

  return (
    <section
      className="vc-booking"
      data-vc-theme={bookingTheme}
      style={themeStyle}
      aria-label={`${eventType.name} with ${ownerName}`}
    >
      <aside className="vc-booking-sidebar">
        {effectiveBranding.logo_url && (
          <img
            src={effectiveBranding.logo_url}
            alt={ownerName}
            className="vc-booking-logo"
          />
        )}
        <div className="vc-muted">{ownerName}</div>
        <h2 style={{ margin: 0, fontSize: "1.25rem" }}>{eventType.name}</h2>
        <div className="vc-muted">{eventType.duration_min} min</div>
        {eventType.location_value && (
          <div className="vc-muted">{eventType.location_value}</div>
        )}
        {effectiveBranding.welcome_message && (
          <p style={{ margin: "6px 0 0", fontSize: "0.875rem", lineHeight: 1.5, color: "var(--visical-muted)" }}>
            {effectiveBranding.welcome_message}
          </p>
        )}
        {eventType.description && (
          <p style={{ margin: "6px 0 0", fontSize: "0.875rem", lineHeight: 1.5 }}>
            {eventType.description}
          </p>
        )}
        <div style={{ marginTop: "auto", paddingTop: 16 }}>
          <label className="vc-muted" htmlFor="vc-tz-input">
            Your timezone
          </label>
          <input
            id="vc-tz-input"
            className="vc-input"
            style={{ width: "100%", marginTop: 4, boxSizing: "border-box" }}
            value={timezone}
            onChange={(e) => setTimezone(e.target.value)}
            aria-label="Invitee timezone"
          />
          {!shouldHideBranding && (
            <div className="vc-muted" style={{ marginTop: 12, fontSize: "0.75rem" }}>
              Powered by VisiCal
            </div>
          )}
        </div>
      </aside>

      <div className="vc-booking-main">
        {error && (
          <div className="vc-error" role="alert">
            {error}
          </div>
        )}

        {booked ? (
          <div className="vc-confirm" role="status">
            <h3 style={{ margin: 0 }}>
              {booked.status === "pending_approval"
                ? "Request submitted"
                : "You're booked"}
            </h3>
            <div>
              {formatDayLabel(booked.start_utc, timezone)} ·{" "}
              {formatTime(booked.start_utc, timezone, hour12)} –{" "}
              {formatTime(booked.end_utc, timezone, hour12)} ({timezone})
            </div>
            <div className="vc-muted">
              {booked.status === "pending_approval"
                ? `${ownerName} will confirm shortly. Your slot is held.`
                : "A calendar invite and confirmation details are ready."}
            </div>
          </div>
        ) : !selectedSlot ? (
          <>
            <div>
              <h3 style={{ margin: "0 0 8px", fontSize: "1rem" }}>Select a day</h3>
              {groupedByDay.length === 0 ? (
                <p className="vc-muted">No open times in the next 14 days.</p>
              ) : (
                <div className="vc-days" role="group" aria-label="Available dates">
                  {groupedByDay.map(([key, info]) => (
                    <button
                      key={key}
                      type="button"
                      className="vc-day-btn"
                      aria-pressed={(selectedDay || groupedByDay[0][0]) === key}
                      onClick={() => setSelectedDay(key)}
                    >
                      {info.label}
                    </button>
                  ))}
                </div>
              )}
            </div>

            {activeSlots.length > 0 && (
              <div>
                <h3 style={{ margin: "0 0 8px", fontSize: "1rem" }}>Select a time</h3>
                <div className="vc-slots-grid" role="group" aria-label="Available times">
                  {activeSlots.map((slot) => (
                    <button
                      key={slot.start_utc}
                      type="button"
                      className="vc-slot-btn"
                      aria-pressed={false}
                      onClick={() => setSelectedSlot(slot)}
                    >
                      {formatTime(slot.start_utc, timezone, hour12)}
                    </button>
                  ))}
                </div>
              </div>
            )}
          </>
        ) : (
          <form className="vc-form" onSubmit={handleSubmit}>
            <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
              <strong>
                {formatDayLabel(selectedSlot.start_utc, timezone)} ·{" "}
                {formatTime(selectedSlot.start_utc, timezone, hour12)}
              </strong>
              <button
                type="button"
                className="vc-day-btn"
                onClick={() => setSelectedSlot(null)}
              >
                Change time
              </button>
            </div>

            <div className="vc-field">
              <label htmlFor="vc-name">Your name</label>
              <input
                id="vc-name"
                name="name"
                type="text"
                autoComplete="name"
                required
                className="vc-input"
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </div>

            <div className="vc-field">
              <label htmlFor="vc-email">Email address</label>
              <input
                id="vc-email"
                name="email"
                type="email"
                autoComplete="email"
                required
                className="vc-input"
                value={email}
                onChange={(e) => setEmail(e.target.value)}
              />
            </div>

            {eventType.questions?.map((q) => (
              <div className="vc-field" key={q.id}>
                <label htmlFor={`vc-q-${q.id}`}>{q.label}</label>
                <input
                  id={`vc-q-${q.id}`}
                  className="vc-input"
                  required={q.required}
                  value={answers[q.id] || ""}
                  onChange={(e) =>
                    setAnswers((prev) => ({ ...prev, [q.id]: e.target.value }))
                  }
                />
              </div>
            ))}

            <div className="vc-field">
              <label htmlFor="vc-notes">Additional notes</label>
              <textarea
                id="vc-notes"
                rows={3}
                className="vc-input"
                value={notes}
                onChange={(e) => setNotes(e.target.value)}
              />
            </div>

            <Button type="submit" className="vc-primary-btn" disabled={submitting}>
              {submitting
                ? "Confirming…"
                : eventType.requires_approval
                  ? "Request booking"
                  : "Confirm booking"}
            </Button>
          </form>
        )}
      </div>
    </section>
  );
}
