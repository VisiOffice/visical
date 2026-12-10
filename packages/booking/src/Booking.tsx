import React, { useEffect, useMemo, useRef, useState } from "react";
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
  max_advance_days?: number;
  location_type: string;
  location_value: string;
  requires_approval: boolean;
  redirect_url?: string;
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
  meeting_url?: string;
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
  /** Optional pre-filled invitee name (defaults to ?name= query parameter if present) */
  initialName?: string;
  /** Optional pre-filled invitee email (defaults to ?email= query parameter if present) */
  initialEmail?: string;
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
  /** Optional single-use link token from ?token=... */
  singleUseToken?: string;
  /** Allow post-booking redirect to eventType.redirect_url (disable in host previews) */
  allowRedirect?: boolean;
  /** Optional callback fired once host metadata & branding are loaded */
  onMetaLoaded?: (meta: { owner_name: string; branding: BookingBranding }) => void;
}

const FALLBACK_TIMEZONES = [
  "UTC",
  "America/New_York",
  "America/Chicago",
  "America/Denver",
  "America/Phoenix",
  "America/Los_Angeles",
  "America/Anchorage",
  "Pacific/Honolulu",
  "America/Toronto",
  "America/Vancouver",
  "America/Mexico_City",
  "America/Sao_Paulo",
  "America/Argentina/Buenos_Aires",
  "Europe/London",
  "Europe/Dublin",
  "Europe/Paris",
  "Europe/Berlin",
  "Europe/Amsterdam",
  "Europe/Madrid",
  "Europe/Rome",
  "Europe/Zurich",
  "Europe/Stockholm",
  "Europe/Warsaw",
  "Europe/Athens",
  "Europe/Istanbul",
  "Africa/Johannesburg",
  "Asia/Dubai",
  "Asia/Kolkata",
  "Asia/Bangkok",
  "Asia/Singapore",
  "Asia/Hong_Kong",
  "Asia/Shanghai",
  "Asia/Tokyo",
  "Asia/Seoul",
  "Australia/Sydney",
  "Australia/Melbourne",
  "Australia/Perth",
  "Pacific/Auckland",
];

const WEEKDAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

function getAllTimezones(): string[] {
  try {
    const fn = (Intl as unknown as { supportedValuesOf?: (key: string) => string[] })
      .supportedValuesOf;
    if (typeof fn === "function") {
      const list = fn("timeZone");
      if (Array.isArray(list) && list.length > 0) {
        return list.includes("UTC") ? list : ["UTC", ...list];
      }
    }
  } catch {
    // fall through
  }
  return FALLBACK_TIMEZONES;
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
  return new Intl.DateTimeFormat("en-CA", {
    timeZone: tz,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).format(new Date(utcSec * 1000));
}

function formatTodayKey(tz: string): string {
  return formatDayKey(Math.floor(Date.now() / 1000), tz);
}

function parseYMD(dayKey: string): { year: number; month: number; day: number } {
  const [y, m, d] = dayKey.split("-").map(Number);
  return { year: y, month: m - 1, day: d };
}

function formatYMD(year: number, month: number, day: number): string {
  return `${year}-${String(month + 1).padStart(2, "0")}-${String(day).padStart(2, "0")}`;
}

function monthKeyOf(year: number, month: number): string {
  return `${year}-${String(month + 1).padStart(2, "0")}`;
}

function formatMonthTitle(year: number, month: number): string {
  return new Intl.DateTimeFormat(undefined, {
    month: "long",
    year: "numeric",
    timeZone: "UTC",
  }).format(new Date(Date.UTC(year, month, 15)));
}

function formatDayHeading(dayKey: string): string {
  const { year, month, day } = parseYMD(dayKey);
  return new Intl.DateTimeFormat(undefined, {
    weekday: "short",
    month: "short",
    day: "numeric",
    timeZone: "UTC",
  }).format(new Date(Date.UTC(year, month, day, 12)));
}

function formatDayAriaLabel(year: number, month: number, day: number): string {
  return new Intl.DateTimeFormat(undefined, {
    weekday: "long",
    month: "long",
    day: "numeric",
    year: "numeric",
    timeZone: "UTC",
  }).format(new Date(Date.UTC(year, month, day, 12)));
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

function formatNowInTZ(tz: string, hour12?: boolean): string {
  try {
    return new Intl.DateTimeFormat(undefined, {
      timeZone: tz,
      hour: "numeric",
      minute: "2-digit",
      hour12,
    }).format(new Date());
  } catch {
    return "";
  }
}

function formatGoogleCalURL(
  title: string,
  startSec: number,
  endSec: number,
  details: string,
  location: string,
): string {
  const fmt = (sec: number) =>
    new Date(sec * 1000)
      .toISOString()
      .replace(/[-:]/g, "")
      .replace(/\.\d{3}Z$/, "Z");
  const params = new URLSearchParams({
    action: "TEMPLATE",
    text: title,
    dates: `${fmt(startSec)}/${fmt(endSec)}`,
    details,
    location,
  });
  return `https://calendar.google.com/calendar/render?${params.toString()}`;
}

function buildClientICS(opts: {
  uid: string;
  summary: string;
  description: string;
  location: string;
  startSec: number;
  endSec: number;
}): string {
  const fmt = (sec: number) =>
    new Date(sec * 1000)
      .toISOString()
      .replace(/[-:]/g, "")
      .replace(/\.\d{3}Z$/, "Z");
  const esc = (s: string) =>
    s
      .replace(/\\/g, "\\\\")
      .replace(/\r?\n/g, "\\n")
      .replace(/;/g, "\\;")
      .replace(/,/g, "\\,");
  const lines = [
    "BEGIN:VCALENDAR",
    "VERSION:2.0",
    "PRODID:-//VisiOffice//VisiCal//EN",
    "CALSCALE:GREGORIAN",
    "METHOD:PUBLISH",
    "BEGIN:VEVENT",
    `UID:${esc(opts.uid)}@visical`,
    `DTSTAMP:${fmt(Math.floor(Date.now() / 1000))}`,
    `DTSTART:${fmt(opts.startSec)}`,
    `DTEND:${fmt(opts.endSec)}`,
    `SUMMARY:${esc(opts.summary)}`,
  ];
  if (opts.description) lines.push(`DESCRIPTION:${esc(opts.description)}`);
  if (opts.location) lines.push(`LOCATION:${esc(opts.location)}`);
  lines.push("END:VEVENT", "END:VCALENDAR");
  return lines.join("\r\n") + "\r\n";
}

function buildMonthGrid(year: number, month: number): Array<{ day: number; key: string } | null> {
  const firstDow = new Date(Date.UTC(year, month, 1)).getUTCDay();
  const daysInMonth = new Date(Date.UTC(year, month + 1, 0)).getUTCDate();
  const cells: Array<{ day: number; key: string } | null> = [];
  for (let i = 0; i < firstDow; i++) cells.push(null);
  for (let d = 1; d <= daysInMonth; d++) {
    cells.push({ day: d, key: formatYMD(year, month, d) });
  }
  while (cells.length % 7 !== 0) cells.push(null);
  return cells;
}

export function Booking({
  apiBaseUrl = "",
  ownerSlug,
  eventSlug,
  initialSlotUTC,
  initialName,
  initialEmail,
  externalRef,
  onBooked,
  hideBranding = false,
  brandingOverride,
  updateDocumentTitle = false,
  singleUseToken,
  allowRedirect = false,
  onMetaLoaded,
}: BookingProps) {
  const base = apiBaseUrl.replace(/\/$/, "");
  const allTimezones = useMemo(() => getAllTimezones(), []);

  const [ownerName, setOwnerName] = useState("");
  const [branding, setBranding] = useState<BookingBranding>({});
  const [eventType, setEventType] = useState<EventTypePublic | null>(null);
  const [timezone, setTimezone] = useState<string>(detectTimezone);
  const [tzOpen, setTzOpen] = useState(false);
  const [tzQuery, setTzQuery] = useState("");
  const tzRef = useRef<HTMLDivElement | null>(null);
  const tzInputRef = useRef<HTMLInputElement | null>(null);

  const [timeFormatOverride, setTimeFormatOverride] = useState<"12h" | "24h" | null>(null);

  const todayInitial = useMemo(() => parseYMD(formatTodayKey(detectTimezone())), []);
  const [viewYear, setViewYear] = useState<number>(todayInitial.year);
  const [viewMonth, setViewMonth] = useState<number>(todayInitial.month);
  const [monthSlots, setMonthSlots] = useState<Record<string, SlotInterval[]>>({});
  const [monthLoading, setMonthLoading] = useState<boolean>(false);

  const [selectedDay, setSelectedDay] = useState<string>("");
  const [selectedSlot, setSelectedSlot] = useState<SlotInterval | null>(null);
  const [name, setName] = useState(() => {
    if (initialName !== undefined) return initialName;
    if (typeof window !== "undefined") {
      return new URLSearchParams(window.location.search).get("name") || "";
    }
    return "";
  });
  const [email, setEmail] = useState(() => {
    if (initialEmail !== undefined) return initialEmail;
    if (typeof window !== "undefined") {
      return new URLSearchParams(window.location.search).get("email") || "";
    }
    return "";
  });
  const [showGuests, setShowGuests] = useState(false);
  const [guestDraft, setGuestDraft] = useState("");
  const [guests, setGuests] = useState<string[]>([]);
  const [notes, setNotes] = useState("");
  const [answers, setAnswers] = useState<Record<string, string>>({});
  const [loading, setLoading] = useState(true);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [booked, setBooked] = useState<BookingResult | null>(null);

  const fetchedMonthsRef = useRef<Set<string>>(new Set());

  async function fetchSlotsForMonth(year: number, month: number, signal?: AbortSignal): Promise<SlotInterval[]> {
    const now = new Date();
    const rawStart = new Date(Date.UTC(year, month, 1) - 86400 * 1000);
    const start = rawStart.getTime() < now.getTime() ? now : rawStart;
    const end = new Date(Date.UTC(year, month + 1, 1) + 86400 * 1000);
    if (end.getTime() <= start.getTime()) return [];

    const res = await fetch(
      `${base}/api/v1/public/events/${encodeURIComponent(ownerSlug)}/${encodeURIComponent(eventSlug)}/slots?start=${encodeURIComponent(start.toISOString())}&end=${encodeURIComponent(end.toISOString())}`,
      { signal },
    );
    if (!res.ok) {
      throw new Error("Failed to load available times.");
    }
    const data = await res.json();
    return (data.slots || []) as SlotInterval[];
  }

  // Initial load: fetch event metadata + initial month (and auto-advance if current month has no remaining slots)
  useEffect(() => {
    const controller = new AbortController();
    let cancelled = false;
    fetchedMonthsRef.current = new Set();

    async function load() {
      setLoading(true);
      setError(null);
      setSelectedSlot(null);
      setBooked(null);
      setMonthSlots({});

      try {
        const tokenQuery = singleUseToken ? `?token=${encodeURIComponent(singleUseToken)}` : "";
        const metaRes = await fetch(
          `${base}/api/v1/public/events/${encodeURIComponent(ownerSlug)}/${encodeURIComponent(eventSlug)}${tokenQuery}`,
          { signal: controller.signal },
        );
        if (!metaRes.ok) {
          let msg = "Booking page not found.";
          try {
            const errBody = await metaRes.json();
            if (errBody?.error) msg = errBody.error;
          } catch {
            // ignore
          }
          throw new Error(msg);
        }
        const meta = await metaRes.json();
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

        const tz = detectTimezone();
        const initialDate = initialSlotUTC
          ? parseYMD(formatDayKey(initialSlotUTC, tz))
          : parseYMD(formatTodayKey(tz));
        let targetYear = initialDate.year;
        let targetMonth = initialDate.month;
        const firstKey = monthKeyOf(targetYear, targetMonth);

        const firstSlots = await fetchSlotsForMonth(targetYear, targetMonth, controller.signal);
        if (cancelled) return;
        fetchedMonthsRef.current.add(firstKey);
        const nextMap: Record<string, SlotInterval[]> = { [firstKey]: firstSlots };

        // If the remainder of the current month has no slots (e.g. month-end weekend), peek at next month.
        let chosenSlots = firstSlots;
        if (firstSlots.length === 0 && !initialSlotUTC) {
          const nextDate = new Date(Date.UTC(targetYear, targetMonth + 1, 1));
          const ny = nextDate.getUTCFullYear();
          const nm = nextDate.getUTCMonth();
          const nk = monthKeyOf(ny, nm);
          const nextMonthSlots = await fetchSlotsForMonth(ny, nm, controller.signal);
          if (cancelled) return;
          fetchedMonthsRef.current.add(nk);
          nextMap[nk] = nextMonthSlots;
          if (nextMonthSlots.length > 0) {
            targetYear = ny;
            targetMonth = nm;
            chosenSlots = nextMonthSlots;
          }
        }

        setMonthSlots(nextMap);
        setViewYear(targetYear);
        setViewMonth(targetMonth);

        if (initialSlotUTC) {
          const match = chosenSlots.find((s) => s.start_utc === initialSlotUTC);
          if (match) {
            setSelectedDay(formatDayKey(match.start_utc, tz));
            setSelectedSlot(match);
            return;
          }
        }
        if (chosenSlots.length > 0) {
          setSelectedDay(formatDayKey(chosenSlots[0].start_utc, tz));
        } else {
          setSelectedDay("");
        }
      } catch (e) {
        if (!cancelled && (e as { name?: string })?.name !== "AbortError") {
          setError(e instanceof Error ? e.message : "Failed to load availability.");
        }
      } finally {
        if (!cancelled) setLoading(false);
      }
    }

    load();
    return () => {
      cancelled = true;
      controller.abort();
    };
  }, [base, ownerSlug, eventSlug, initialSlotUTC, singleUseToken]);

  // Fetch additional months lazily when user navigates with < / >
  useEffect(() => {
    if (loading || !eventType) return;
    const mk = monthKeyOf(viewYear, viewMonth);
    if (fetchedMonthsRef.current.has(mk)) return;

    const controller = new AbortController();
    let cancelled = false;
    setMonthLoading(true);
    fetchSlotsForMonth(viewYear, viewMonth, controller.signal)
      .then((list) => {
        if (cancelled) return;
        fetchedMonthsRef.current.add(mk);
        setMonthSlots((prev) => ({ ...prev, [mk]: list }));
      })
      .catch((e) => {
        if (!cancelled && (e as { name?: string })?.name !== "AbortError") {
          setError(e instanceof Error ? e.message : "Failed to load availability.");
        }
      })
      .finally(() => {
        if (!cancelled) setMonthLoading(false);
      });

    return () => {
      cancelled = true;
      controller.abort();
    };
  }, [viewYear, viewMonth, loading, eventType, base, ownerSlug, eventSlug]);

  // Close timezone dropdown on outside click or Escape
  useEffect(() => {
    if (!tzOpen) return;
    const onDocClick = (ev: MouseEvent) => {
      if (tzRef.current && !tzRef.current.contains(ev.target as Node)) {
        setTzOpen(false);
      }
    };
    const onKey = (ev: KeyboardEvent) => {
      if (ev.key === "Escape") setTzOpen(false);
    };
    document.addEventListener("mousedown", onDocClick);
    document.addEventListener("keydown", onKey);
    const id = window.setTimeout(() => tzInputRef.current?.focus(), 0);
    return () => {
      document.removeEventListener("mousedown", onDocClick);
      document.removeEventListener("keydown", onKey);
      window.clearTimeout(id);
    };
  }, [tzOpen]);

  const currentMonthKey = monthKeyOf(viewYear, viewMonth);
  const currentMonthRawSlots = monthSlots[currentMonthKey] || [];

  // Group slots for the viewed month by invitee-timezone YYYY-MM-DD, deduplicated
  const slotsByDay = useMemo(() => {
    const map = new Map<string, SlotInterval[]>();
    const seen = new Set<number>();
    const monthPrefix = `${currentMonthKey}-`;
    for (const s of currentMonthRawSlots) {
      if (seen.has(s.start_utc)) continue;
      seen.add(s.start_utc);
      const dayKey = formatDayKey(s.start_utc, timezone);
      if (!dayKey.startsWith(monthPrefix)) continue;
      const arr = map.get(dayKey);
      if (arr) {
        arr.push(s);
      } else {
        map.set(dayKey, [s]);
      }
    }
    return map;
  }, [currentMonthRawSlots, currentMonthKey, timezone]);

  // Ensure selectedDay points to an available day in the viewed month when possible
  useEffect(() => {
    if (selectedDay && slotsByDay.has(selectedDay)) return;
    const firstAvailable = Array.from(slotsByDay.keys()).sort()[0] || "";
    setSelectedDay(firstAvailable);
  }, [slotsByDay, selectedDay]);

  const activeSlots = selectedDay ? slotsByDay.get(selectedDay) || [] : [];
  const todayKey = useMemo(() => formatTodayKey(timezone), [timezone]);
  const todayParts = useMemo(() => parseYMD(todayKey), [todayKey]);

  const maxAdvanceDays = Math.max(14, Math.min(365, eventType?.max_advance_days || 60));
  const maxDate = useMemo(() => {
    const d = new Date(Date.now() + maxAdvanceDays * 86400 * 1000);
    return { year: d.getUTCFullYear(), month: d.getUTCMonth() };
  }, [maxAdvanceDays]);

  const canGoPrev =
    viewYear > todayParts.year ||
    (viewYear === todayParts.year && viewMonth > todayParts.month);
  const canGoNext =
    viewYear < maxDate.year ||
    (viewYear === maxDate.year && viewMonth < maxDate.month);

  function stepMonth(delta: number) {
    const d = new Date(Date.UTC(viewYear, viewMonth + delta, 1));
    setViewYear(d.getUTCFullYear());
    setViewMonth(d.getUTCMonth());
  }

  const calendarCells = useMemo(() => buildMonthGrid(viewYear, viewMonth), [viewYear, viewMonth]);

  const filteredTimezones = useMemo(() => {
    const q = tzQuery.trim().toLowerCase();
    if (!q) return allTimezones.slice(0, 80);
    return allTimezones
      .filter((tz) => tz.toLowerCase().includes(q) || tz.replace(/_/g, " ").toLowerCase().includes(q))
      .slice(0, 60);
  }, [allTimezones, tzQuery]);

  function addGuestEmails(raw: string) {
    const pieces = raw
      .split(/[\s,;]+/)
      .map((s) => s.trim().toLowerCase())
      .filter((s) => s.includes("@") && s.includes("."));
    if (pieces.length === 0) return;
    setGuests((prev) => {
      const next = [...prev];
      for (const em of pieces) {
        if (next.length >= 10) break;
        if (!next.includes(em)) next.push(em);
      }
      return next;
    });
    setGuestDraft("");
  }

  function downloadBookingICS(bk: BookingResult) {
    if (!eventType) return;
    const loc = bk.meeting_url || eventType.location_value || "";
    const descParts: string[] = [];
    if (bk.meeting_url) descParts.push(`Join meeting: ${bk.meeting_url}`);
    if (eventType.description) descParts.push(eventType.description);
    if (bk.reschedule_token) {
      descParts.push(`Reschedule: ${base || window.location.origin}/bookings/reschedule/${bk.reschedule_token}`);
    }
    if (bk.cancel_token) {
      descParts.push(`Cancel: ${base || window.location.origin}/bookings/cancel/${bk.cancel_token}`);
    }
    const content = buildClientICS({
      uid: bk.id,
      summary: `${eventType.name} with ${ownerName}`,
      description: descParts.join("\n\n"),
      location: loc,
      startSec: bk.start_utc,
      endSec: bk.end_utc,
    });
    const blob = new Blob([content], { type: "text/calendar;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `${eventType.slug || "booking"}.ics`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  }

  useEffect(() => {
    if (!booked || !allowRedirect || !eventType?.redirect_url) return;
    if (!eventType.redirect_url.startsWith("https://")) return;
    const target = eventType.redirect_url;
    const timer = window.setTimeout(() => {
      window.location.assign(target);
    }, 1500);
    return () => window.clearTimeout(timer);
  }, [booked, allowRedirect, eventType?.redirect_url]);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!selectedSlot) return;
    setSubmitting(true);
    setError(null);
    const finalGuests = [...guests];
    if (guestDraft.trim()) {
      for (const piece of guestDraft.split(/[\s,;]+/)) {
        const em = piece.trim().toLowerCase();
        if (em && !finalGuests.includes(em) && finalGuests.length < 10) {
          finalGuests.push(em);
        }
      }
    }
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
            guests: finalGuests.length > 0 ? finalGuests : undefined,
            answers,
            notes,
            external_ref: externalRef,
            single_use_token: singleUseToken || undefined,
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
      <div className="vc-booking vc-booking-compact" role="status" aria-live="polite">
        <div className="vc-booking-main">
          <div className="vc-muted">Loading availability…</div>
        </div>
      </div>
    );
  }

  if (!eventType) {
    return (
      <div className="vc-booking vc-booking-compact" role="alert">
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
  const activeTimeFmt = timeFormatOverride || effectiveBranding.time_format || "12h";
  const hour12 = activeTimeFmt === "24h" ? false : true;
  const themeStyle = {
    "--visical-accent": accentColor,
    "--visical-accent-text": contrastInk(accentColor),
  } as React.CSSProperties;

  const isPickingTime = !booked && !selectedSlot;

  return (
    <section
      className={`vc-booking ${isPickingTime ? "vc-booking-picker" : "vc-booking-compact"}`}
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
        <div className="vc-host-name">{ownerName}</div>
        <h2 className="vc-event-title">{eventType.name}</h2>

        <div className="vc-meta-list">
          <div className="vc-meta-item">
            <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <circle cx="8" cy="8" r="5.5" />
              <path d="M8 5v3.2l2.1 1.2" />
            </svg>
            <span>{eventType.duration_min} min</span>
          </div>
          {eventType.location_value && (
            <div className="vc-meta-item">
              <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <rect x="2" y="4" width="8.5" height="8" rx="1.6" />
                <path d="M10.5 6.8l3.5-2v6.4l-3.5-2" />
              </svg>
              <span>{eventType.location_value}</span>
            </div>
          )}
          {eventType.requires_approval && (
            <div className="vc-meta-item">
              <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
                <path d="M8 2.5l4.5 2v3.8c0 2.8-1.9 4.7-4.5 5.7-2.6-1-4.5-2.9-4.5-5.7V4.5l4.5-2z" />
              </svg>
              <span>Requires confirmation</span>
            </div>
          )}
        </div>

        {effectiveBranding.welcome_message && (
          <p className="vc-sidebar-copy vc-muted">{effectiveBranding.welcome_message}</p>
        )}
        {eventType.description && (
          <p className="vc-sidebar-copy">{eventType.description}</p>
        )}

        <div className="vc-sidebar-foot">
          <div className="vc-tz-wrap" ref={tzRef}>
            <span className="vc-tz-label">Timezone</span>
            <button
              type="button"
              className="vc-tz-trigger"
              aria-haspopup="listbox"
              aria-expanded={tzOpen}
              onClick={() => {
                setTzOpen((o) => !o);
                setTzQuery("");
              }}
            >
              <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" style={{ flexShrink: 0 }}>
                <circle cx="8" cy="8" r="5.5" />
                <path d="M2.5 8h11M8 2.5a8.5 8.5 0 010 11M8 2.5a8.5 8.5 0 000 11" />
              </svg>
              <span className="vc-tz-name">{timezone.replace(/_/g, " ")}</span>
              <span className="vc-tz-now">{formatNowInTZ(timezone, hour12)}</span>
            </button>

            {tzOpen && (
              <div className="vc-tz-popover" role="dialog" aria-label="Choose timezone">
                <input
                  ref={tzInputRef}
                  type="search"
                  className="vc-input vc-tz-search"
                  placeholder="Search city or timezone…"
                  value={tzQuery}
                  onChange={(e) => setTzQuery(e.target.value)}
                />
                <div className="vc-tz-list" role="listbox">
                  {filteredTimezones.length === 0 ? (
                    <div className="vc-tz-empty">No matching timezones</div>
                  ) : (
                    filteredTimezones.map((tz) => (
                      <button
                        key={tz}
                        type="button"
                        role="option"
                        aria-selected={tz === timezone}
                        className={`vc-tz-option ${tz === timezone ? "selected" : ""}`}
                        onClick={() => {
                          setTimezone(tz);
                          setTzOpen(false);
                        }}
                      >
                        <span>{tz.replace(/_/g, " ")}</span>
                        <span className="vc-tz-opt-time">{formatNowInTZ(tz, hour12)}</span>
                      </button>
                    ))
                  )}
                </div>
              </div>
            )}
          </div>

          {!shouldHideBranding && (
            <div className="vc-powered">
              Powered by{" "}
              <a href="https://visical.app" target="_blank" rel="noopener noreferrer">
                VisiCal
              </a>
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
            <div className="vc-confirm-badge" aria-hidden="true">
              ✓
            </div>
            <h3 style={{ margin: 0, fontSize: "1.12rem" }}>
              {booked.status === "pending_approval"
                ? "Booking request submitted"
                : "You're booked"}
            </h3>
            <div className="vc-confirm-time">
              {formatDayLabel(booked.start_utc, timezone)} ·{" "}
              {formatTime(booked.start_utc, timezone, hour12)} –{" "}
              {formatTime(booked.end_utc, timezone, hour12)}
              <span className="vc-muted"> ({timezone.replace(/_/g, " ")})</span>
            </div>
            <div className="vc-muted">
              {booked.status === "pending_approval"
                ? `${ownerName} will review and confirm shortly. Your slot is held.`
                : "A confirmation email and calendar invite are on the way."}
            </div>
            {booked.meeting_url && (
              <div className="vc-confirm-meeting">
                <a
                  className="vc-primary-btn"
                  style={{ textDecoration: "none", display: "inline-flex", alignItems: "center", gap: 6 }}
                  href={booked.meeting_url}
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  Join video meeting &rarr;
                </a>
              </div>
            )}
            <div className="vc-confirm-actions">
              <a
                className="vc-day-btn"
                style={{ textDecoration: "none" }}
                target="_blank"
                rel="noopener noreferrer"
                href={formatGoogleCalURL(
                  `${eventType.name} with ${ownerName}`,
                  booked.start_utc,
                  booked.end_utc,
                  booked.meeting_url
                    ? `Join meeting: ${booked.meeting_url}\n\n${eventType.description || "Booked via VisiCal"}`
                    : eventType.description || "Booked via VisiCal",
                  booked.meeting_url || eventType.location_value || "",
                )}
              >
                Add to Google Calendar
              </a>
              <button
                type="button"
                className="vc-day-btn"
                onClick={() => downloadBookingICS(booked)}
              >
                Download .ics
              </button>
              {booked.reschedule_token && (
                <a
                  className="vc-day-btn"
                  style={{ textDecoration: "none" }}
                  href={`${base}/bookings/reschedule/${encodeURIComponent(booked.reschedule_token)}`}
                >
                  Reschedule
                </a>
              )}
              {booked.cancel_token && (
                <a
                  className="vc-day-btn"
                  style={{ textDecoration: "none" }}
                  href={`${base}/bookings/cancel/${encodeURIComponent(booked.cancel_token)}`}
                >
                  Cancel
                </a>
              )}
            </div>
            {allowRedirect && eventType.redirect_url && eventType.redirect_url.startsWith("https://") && (
              <div className="vc-muted" style={{ fontSize: "0.8rem", marginTop: 4 }}>
                Redirecting you to{" "}
                <a href={eventType.redirect_url} style={{ color: "var(--visical-accent)" }}>
                  {eventType.redirect_url}
                </a>
                …
              </div>
            )}
          </div>
        ) : !selectedSlot ? (
          <div className="vc-picker-layout">
            <div className="vc-calendar-pane">
              <div className="vc-cal-head">
                <h3 className="vc-cal-month">{formatMonthTitle(viewYear, viewMonth)}</h3>
                <div className="vc-cal-nav">
                  <button
                    type="button"
                    className="vc-cal-nav-btn"
                    aria-label="Previous month"
                    disabled={!canGoPrev}
                    onClick={() => stepMonth(-1)}
                  >
                    ‹
                  </button>
                  <button
                    type="button"
                    className="vc-cal-nav-btn"
                    aria-label="Next month"
                    disabled={!canGoNext}
                    onClick={() => stepMonth(1)}
                  >
                    ›
                  </button>
                </div>
              </div>

              <div className="vc-cal-weekdays" aria-hidden="true">
                {WEEKDAYS.map((wd) => (
                  <div key={wd} className="vc-cal-wd">
                    {wd}
                  </div>
                ))}
              </div>

              <div className="vc-cal-grid" role="grid" aria-label={formatMonthTitle(viewYear, viewMonth)}>
                {calendarCells.map((cell, idx) => {
                  if (!cell) {
                    return <div key={`empty-${idx}`} className="vc-cal-empty" />;
                  }
                  const hasSlots = slotsByDay.has(cell.key);
                  const isSelected = selectedDay === cell.key;
                  const isToday = cell.key === todayKey;
                  const parsed = parseYMD(cell.key);
                  return (
                    <button
                      key={cell.key}
                      type="button"
                      disabled={!hasSlots}
                      aria-pressed={isSelected}
                      aria-label={formatDayAriaLabel(parsed.year, parsed.month, parsed.day)}
                      className={`vc-cal-day ${hasSlots ? "available" : "unavailable"} ${isSelected ? "selected" : ""} ${isToday ? "today" : ""}`}
                      onClick={() => setSelectedDay(cell.key)}
                    >
                      <span>{cell.day}</span>
                      {isToday && <span className="vc-cal-today-dot" aria-hidden="true" />}
                    </button>
                  );
                })}
              </div>
            </div>

            <div className="vc-slots-pane">
              <div className="vc-slots-head">
                <span className="vc-slots-day-title">
                  {selectedDay ? formatDayHeading(selectedDay) : "Available times"}
                </span>
                <div className="vc-fmt-toggle" role="group" aria-label="Time format">
                  <button
                    type="button"
                    className={`vc-fmt-btn ${hour12 ? "active" : ""}`}
                    onClick={() => setTimeFormatOverride("12h")}
                  >
                    12h
                  </button>
                  <button
                    type="button"
                    className={`vc-fmt-btn ${!hour12 ? "active" : ""}`}
                    onClick={() => setTimeFormatOverride("24h")}
                  >
                    24h
                  </button>
                </div>
              </div>

              {monthLoading ? (
                <div className="vc-muted" style={{ padding: "12px 0" }}>
                  Loading times…
                </div>
              ) : activeSlots.length === 0 ? (
                <div className="vc-slots-empty">
                  <p className="vc-muted" style={{ margin: 0 }}>
                    No open times in {formatMonthTitle(viewYear, viewMonth)}.
                  </p>
                  {canGoNext && (
                    <button
                      type="button"
                      className="vc-day-btn"
                      onClick={() => stepMonth(1)}
                    >
                      Check next month &rarr;
                    </button>
                  )}
                </div>
              ) : (
                <div className="vc-slots-list" role="group" aria-label="Available times">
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
              )}
            </div>
          </div>
        ) : (
          <form className="vc-form" onSubmit={handleSubmit}>
            <div className="vc-selected-bar">
              <div>
                <div className="vc-selected-date">
                  {formatDayLabel(selectedSlot.start_utc, timezone)} ·{" "}
                  {formatTime(selectedSlot.start_utc, timezone, hour12)}
                </div>
                <div className="vc-muted" style={{ fontSize: "0.78rem" }}>
                  {timezone.replace(/_/g, " ")}
                </div>
              </div>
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

            {!showGuests ? (
              <div>
                <button
                  type="button"
                  className="vc-guest-toggle"
                  onClick={() => setShowGuests(true)}
                >
                  + Add guests
                </button>
              </div>
            ) : (
              <div className="vc-field">
                <label htmlFor="vc-guests">Additional guests (up to 10)</label>
                {guests.length > 0 && (
                  <div className="vc-guest-chips">
                    {guests.map((g) => (
                      <span key={g} className="vc-guest-chip">
                        <span>{g}</span>
                        <button
                          type="button"
                          aria-label={`Remove ${g}`}
                          onClick={() => setGuests((prev) => prev.filter((x) => x !== g))}
                        >
                          &times;
                        </button>
                      </span>
                    ))}
                  </div>
                )}
                <div style={{ display: "flex", gap: 6 }}>
                  <input
                    id="vc-guests"
                    type="email"
                    placeholder="coworker@company.com"
                    className="vc-input"
                    style={{ flex: 1 }}
                    value={guestDraft}
                    onChange={(e) => setGuestDraft(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" || e.key === ",") {
                        e.preventDefault();
                        addGuestEmails(guestDraft);
                      }
                    }}
                    onBlur={() => {
                      if (guestDraft.trim()) addGuestEmails(guestDraft);
                    }}
                  />
                  <button
                    type="button"
                    className="vc-day-btn"
                    onClick={() => addGuestEmails(guestDraft)}
                  >
                    Add
                  </button>
                </div>
              </div>
            )}

            {eventType.questions?.map((q) => (
              <div className="vc-field" key={q.id}>
                <label htmlFor={`vc-q-${q.id}`}>
                  {q.label}
                  {q.required && <span aria-hidden="true"> *</span>}
                </label>
                {q.type === "textarea" ? (
                  <textarea
                    id={`vc-q-${q.id}`}
                    rows={3}
                    className="vc-input"
                    required={q.required}
                    value={answers[q.id] || ""}
                    onChange={(e) =>
                      setAnswers((prev) => ({ ...prev, [q.id]: e.target.value }))
                    }
                  />
                ) : q.type === "select" && q.options && q.options.length > 0 ? (
                  <select
                    id={`vc-q-${q.id}`}
                    className="vc-input"
                    required={q.required}
                    value={answers[q.id] || ""}
                    onChange={(e) =>
                      setAnswers((prev) => ({ ...prev, [q.id]: e.target.value }))
                    }
                  >
                    <option value="">Select an option…</option>
                    {q.options.map((opt) => (
                      <option key={opt} value={opt}>
                        {opt}
                      </option>
                    ))}
                  </select>
                ) : (
                  <input
                    id={`vc-q-${q.id}`}
                    type="text"
                    className="vc-input"
                    required={q.required}
                    value={answers[q.id] || ""}
                    onChange={(e) =>
                      setAnswers((prev) => ({ ...prev, [q.id]: e.target.value }))
                    }
                  />
                )}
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
