import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type {
  WorkspaceAccount as Account,
  WorkspaceEventType as EventType,
} from "./types";

export interface SlotWindow {
  start_utc: number;
  end_utc: number;
}

export interface SlotsCalendarOption {
  id: string;
  source: "native" | "google" | "microsoft";
  name: string;
  color: string;
  writable: boolean;
  isMain: boolean;
  accountLabel?: string;
}

interface ActiveSlotOfferItem {
  id: string;
  token: string;
  title: string;
  duration_min: number;
  windows: SlotWindow[];
  hold_event_ids: string[];
  status: string;
  url: string;
  created_at: number;
}

interface CustomQuestionDraft {
  id: string;
  label: string;
  type: "text" | "textarea";
  required: boolean;
}

interface SlotsPrefs {
  linkStyle: "plaintext_url" | "plaintext_only" | "hyperlinked";
  dateFormat: "default" | "short" | "24h";
  createHolds: boolean;
  holdTitle: string;
  holdColor: string;
  holdAttendees: string;
  holdBusy: "free" | "busy";
  titleTemplate: string;
  attendees: string;
  durationMin: number;
  conferencing: "" | "google_meet" | "teams" | "custom";
  location: string;
  calendarId: string;
  ignoreAllConflicts: boolean;
  ignoreInternalConflicts: boolean;
  ignoreFlexibleMeetings: boolean;
  checkConflictCalId: string;
}

const HOLD_COLORS = [
  { hex: "#0ea5e9", label: "Sky" },
  { hex: "#14b8a6", label: "Teal" },
  { hex: "#6366f1", label: "Indigo" },
  { hex: "#a855f7", label: "Purple" },
  { hex: "#f59e0b", label: "Amber" },
  { hex: "#f43f5e", label: "Rose" },
  { hex: "#64748b", label: "Slate" },
];

const DURATIONS = [15, 20, 25, 30, 40, 45, 50, 60, 80, 90, 120];
const PREFS_KEY = "visical-slots-prefs-v1";

function loadSlotsPrefs(defaultName: string, defaultDurationMin = 30): SlotsPrefs {
  const base: SlotsPrefs = {
    linkStyle: "plaintext_url",
    dateFormat: "default",
    createHolds: false,
    holdTitle: "Hold",
    holdColor: "#0ea5e9",
    holdAttendees: "",
    holdBusy: "free",
    titleTemplate: defaultName ? `${defaultName} <> {{invitee_name}}` : "Meeting <> {{invitee_name}}",
    attendees: "",
    durationMin: defaultDurationMin,
    conferencing: "",
    location: "",
    calendarId: "",
    ignoreAllConflicts: false,
    ignoreInternalConflicts: false,
    ignoreFlexibleMeetings: true,
    checkConflictCalId: "",
  };
  try {
    const raw = localStorage.getItem(PREFS_KEY);
    if (!raw) return base;
    const parsed = JSON.parse(raw) as Partial<SlotsPrefs>;
    return { ...base, ...parsed };
  } catch {
    return base;
  }
}

function parseEmailList(raw: string): Array<{ name: string; email: string }> {
  return raw
    .split(/[\n,;]+/)
    .map((s) => s.trim())
    .filter((s) => s.includes("@"))
    .map((email) => ({ name: "", email }));
}

function formatCompact12h(utcSec: number, tz: string): string {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone: tz,
    hour: "numeric",
    minute: "2-digit",
    hour12: true,
  }).formatToParts(new Date(utcSec * 1000));
  const h = parts.find((p) => p.type === "hour")?.value || "12";
  const m = parts.find((p) => p.type === "minute")?.value || "00";
  const dp = (parts.find((p) => p.type === "dayPeriod")?.value || "am").toLowerCase();
  return m === "00" ? `${h}${dp}` : `${h}:${m}${dp}`;
}

function format24h(utcSec: number, tz: string): string {
  return new Intl.DateTimeFormat("en-GB", {
    timeZone: tz,
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  }).format(new Date(utcSec * 1000));
}

function tzShortAbbr(utcSec: number, tz: string): string {
  try {
    const parts = new Intl.DateTimeFormat("en-US", {
      timeZone: tz,
      timeZoneName: "short",
    }).formatToParts(new Date(utcSec * 1000));
    return parts.find((p) => p.type === "timeZoneName")?.value || tz;
  } catch {
    return tz;
  }
}

function buildLocalPreview(
  windows: SlotWindow[],
  tz: string,
  linkStyle: SlotsPrefs["linkStyle"],
  dateFormat: SlotsPrefs["dateFormat"],
  bookingURL: string,
): string {
  if (windows.length === 0) return "";
  const sorted = [...windows].sort((a, b) => a.start_utc - b.start_utc);
  const tzAbbr = tzShortAbbr(sorted[0].start_utc, tz);
  const lines: string[] = [`Do any of these times (${tzAbbr}) work for you?`, ""];

  const byDay = new Map<string, { header: string; items: string[] }>();
  for (const w of sorted) {
    const dt = new Date(w.start_utc * 1000);
    const key = new Intl.DateTimeFormat("en-CA", {
      timeZone: tz,
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
    }).format(dt);
    let grp = byDay.get(key);
    if (!grp) {
      const monthDay = new Intl.DateTimeFormat("en-US", {
        timeZone: tz,
        month: dateFormat === "short" ? "short" : "long",
        day: "numeric",
      }).format(dt);
      const weekday = new Intl.DateTimeFormat("en-US", {
        timeZone: tz,
        weekday: dateFormat === "short" ? "short" : "long",
      }).format(dt);
      grp = { header: `${monthDay} (${weekday}):`, items: [] };
      byDay.set(key, grp);
    }
    const range =
      dateFormat === "24h"
        ? `${format24h(w.start_utc, tz)} - ${format24h(w.end_utc, tz)}`
        : `${formatCompact12h(w.start_utc, tz)} - ${formatCompact12h(w.end_utc, tz)}`;
    grp.items.push(`   • ${range}`);
  }

  for (const grp of byDay.values()) {
    lines.push(grp.header);
    lines.push(...grp.items);
  }

  if (linkStyle !== "plaintext_only" && bookingURL) {
    lines.push("");
    lines.push("If it's easier, you can click on a time below to book:");
    lines.push(bookingURL);
  }

  return lines.join("\n");
}

async function copyRichToClipboard(plain: string, html?: string) {
  try {
    if (html && typeof ClipboardItem !== "undefined" && navigator.clipboard?.write) {
      await navigator.clipboard.write([
        new ClipboardItem({
          "text/plain": new Blob([plain], { type: "text/plain" }),
          "text/html": new Blob([html], { type: "text/html" }),
        }),
      ]);
      return;
    }
  } catch {
    // Fallback to plain text clipboard write
  }
  await navigator.clipboard.writeText(plain);
}

export interface SlotsRailPanelProps {
  account: Account;
  primaryTZ: string;
  pickedSlots: SlotWindow[];
  allCalendars: SlotsCalendarOption[];
  eventTypes: EventType[];
  apiFetch: <T>(path: string, init?: RequestInit) => Promise<T>;
  onClearSlots: () => void;
  onExitSlotsMode: () => void;
  onRefreshEvents: () => Promise<void>;
  onToast: (msg: string) => void;
  onError: (msg: string | null) => void;
}

export function SlotsRailPanel({
  account,
  primaryTZ,
  pickedSlots,
  allCalendars,
  eventTypes,
  apiFetch,
  onClearSlots,
  onExitSlotsMode,
  onRefreshEvents,
  onToast,
  onError,
}: SlotsRailPanelProps) {
  const [prefs, setPrefs] = useState<SlotsPrefs>(() => {
    const rawMin = account.calendar_prefs?.default_meeting_min || 30;
    const defMin = account.calendar_prefs?.speedy_meetings
      ? rawMin >= 60
        ? rawMin - 10
        : Math.max(5, rawMin - 5)
      : rawMin;
    return loadSlotsPrefs(account.name || account.slug || "", defMin);
  });

  // Per-offer transient fields (reset per invitee rather than persisted)
  const [inviteeEmail, setInviteeEmail] = useState("");
  const [inviteeName, setInviteeName] = useState("");
  const [showDescription, setShowDescription] = useState(false);
  const [description, setDescription] = useState("");
  const [showQuestions, setShowQuestions] = useState(false);
  const [questionsEventTypeId, setQuestionsEventTypeId] = useState("");
  const [customQuestions, setCustomQuestions] = useState<CustomQuestionDraft[]>([]);
  const [newQuestionLabel, setNewQuestionLabel] = useState("");

  // Section accordions
  const [openStyling, setOpenStyling] = useState(true);
  const [openHolds, setOpenHolds] = useState(true);
  const [openPersonalize, setOpenPersonalize] = useState(true);
  const [openDetails, setOpenDetails] = useState(true);
  const [openActiveOffers, setOpenActiveOffers] = useState(false);

  const [copying, setCopying] = useState(false);
  const [copiedState, setCopiedState] = useState(false);
  const [lastCreatedURL, setLastCreatedURL] = useState("");
  const [lastCreatedSignature, setLastCreatedSignature] = useState("");
  const [lastCreatedResult, setLastCreatedResult] = useState<{
    text: string;
    html?: string;
    url: string;
  } | null>(null);
  const [activeOffers, setActiveOffers] = useState<ActiveSlotOfferItem[]>([]);
  const [releasingId, setReleasingId] = useState<string | null>(null);

  const writableCalendars = useMemo(
    () => allCalendars.filter((c) => c.writable),
    [allCalendars],
  );

  // Persist user preferences cleanly
  useEffect(() => {
    try {
      localStorage.setItem(PREFS_KEY, JSON.stringify(prefs));
    } catch {}
  }, [prefs]);

  // Load active open offers so user can release holds or re-copy links
  const loadActiveOffers = useCallback(async () => {
    try {
      const res = await apiFetch<{ slot_offers: ActiveSlotOfferItem[] }>(
        "/api/v1/slot-offers?status=open",
      );
      setActiveOffers(res.slot_offers || []);
    } catch {
      // Non-fatal
    }
  }, [apiFetch]);

  useEffect(() => {
    loadActiveOffers();
  }, [loadActiveOffers]);

  const patchPrefs = useCallback((patch: Partial<SlotsPrefs>) => {
    setPrefs((prev) => ({ ...prev, ...patch }));
  }, []);

  const currentSignature = useMemo(
    () =>
      JSON.stringify({
        pickedSlots,
        primaryTZ,
        prefs,
        inviteeName,
        inviteeEmail,
        description,
        questionsEventTypeId,
        customQuestions,
      }),
    [
      pickedSlots,
      primaryTZ,
      prefs,
      inviteeName,
      inviteeEmail,
      description,
      questionsEventTypeId,
      customQuestions,
    ],
  );

  const previewURL = useMemo(() => {
    if (lastCreatedURL && lastCreatedSignature === currentSignature) {
      return lastCreatedURL;
    }
    const origin =
      typeof window !== "undefined" &&
      (window.location.hostname === "cal.visioffice.app" ||
        window.location.hostname.endsWith("visical.app"))
        ? "https://visical.app"
        : typeof window !== "undefined"
          ? window.location.origin
          : "https://visical.app";
    return `${origin}/t/${account.slug}/${prefs.durationMin}-min-••••••`;
  }, [lastCreatedURL, lastCreatedSignature, currentSignature, account.slug, prefs.durationMin]);

  const previewText = useMemo(
    () =>
      buildLocalPreview(
        pickedSlots,
        primaryTZ,
        prefs.linkStyle,
        prefs.dateFormat,
        previewURL,
      ),
    [pickedSlots, primaryTZ, prefs.linkStyle, prefs.dateFormat, previewURL],
  );

  const handleCopySlots = useCallback(async () => {
    if (pickedSlots.length === 0 || copying) return;

    // If user already created this exact offer, just re-copy immediately without duplicating holds!
    if (lastCreatedResult && lastCreatedSignature === currentSignature) {
      await copyRichToClipboard(
        lastCreatedResult.text,
        prefs.linkStyle === "hyperlinked" ? lastCreatedResult.html : undefined,
      );
      setCopiedState(true);
      onToast("Copied Openings to clipboard!");
      window.setTimeout(() => setCopiedState(false), 1800);
      return;
    }

    setCopying(true);
    onError(null);
    try {
      const payload = {
        event_type_id: questionsEventTypeId || "",
        title: prefs.titleTemplate.trim(),
        description: showDescription ? description.trim() : "",
        duration_min: prefs.durationMin,
        timezone: primaryTZ,
        windows: pickedSlots,
        conferencing: prefs.conferencing,
        location: prefs.location.trim(),
        calendar_id: prefs.calendarId,
        attendees: parseEmailList(prefs.attendees),
        invitee_name: inviteeName.trim(),
        invitee_email: inviteeEmail.trim(),
        questions: showQuestions ? customQuestions : [],
        link_style: prefs.linkStyle,
        date_format: prefs.dateFormat,
        ignore_all_conflicts: prefs.ignoreAllConflicts,
        ignore_internal_conflicts: prefs.ignoreInternalConflicts,
        ignore_flexible_meetings: prefs.ignoreFlexibleMeetings,
        check_conflict_calendar_ids: prefs.checkConflictCalId ? [prefs.checkConflictCalId] : [],
        create_holds: prefs.createHolds,
        hold_title: prefs.holdTitle.trim() || "Hold",
        hold_color: prefs.holdColor || "#0ea5e9",
        hold_busy: prefs.holdBusy,
        hold_attendees: parseEmailList(prefs.holdAttendees),
      };

      const res = await apiFetch<{
        slot_offer: ActiveSlotOfferItem;
        url: string;
        text: string;
        markdown: string;
        html: string;
        holds_created: number;
      }>("/api/v1/slot-offers", {
        method: "POST",
        body: JSON.stringify(payload),
      });

      await copyRichToClipboard(
        res.text,
        prefs.linkStyle === "hyperlinked" ? res.html : undefined,
      );
      setLastCreatedURL(res.url);
      setLastCreatedSignature(currentSignature);
      setLastCreatedResult({ text: res.text, html: res.html, url: res.url });
      setCopiedState(true);
      window.setTimeout(() => setCopiedState(false), 2000);

      if (res.holds_created > 0) {
        onToast(
          `Copied Openings & created ${res.holds_created} hold${res.holds_created === 1 ? "" : "s"}!`,
        );
        await onRefreshEvents();
      } else {
        onToast("Copied Openings & booking link to clipboard!");
      }
      await loadActiveOffers();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not create Openings link.");
    } finally {
      setCopying(false);
    }
  }, [
    pickedSlots,
    copying,
    lastCreatedResult,
    lastCreatedSignature,
    currentSignature,
    prefs,
    questionsEventTypeId,
    showDescription,
    description,
    primaryTZ,
    inviteeName,
    inviteeEmail,
    showQuestions,
    customQuestions,
    apiFetch,
    onToast,
    onError,
    onRefreshEvents,
    loadActiveOffers,
  ]);

  // Ctrl+C / Cmd+C copies Slots when user is not editing an input or selecting text
  const handleCopyRef = useRef(handleCopySlots);
  handleCopyRef.current = handleCopySlots;
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (!(e.ctrlKey || e.metaKey) || e.shiftKey || e.altKey) return;
      if (e.key.toLowerCase() !== "c") return;
      const el = e.target as HTMLElement | null;
      if (el && (el.tagName === "INPUT" || el.tagName === "TEXTAREA" || el.isContentEditable)) {
        return;
      }
      const sel = window.getSelection()?.toString();
      if (sel && sel.length > 0) return;
      if (pickedSlots.length === 0) return;
      e.preventDefault();
      void handleCopyRef.current();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [pickedSlots.length]);

  async function releaseOffer(id: string) {
    setReleasingId(id);
    try {
      const res = await apiFetch<{ holds_released: number }>(`/api/v1/slot-offers/${id}`, {
        method: "DELETE",
      });
      await loadActiveOffers();
      if (res.holds_released > 0) {
        await onRefreshEvents();
        onToast(`Released ${res.holds_released} calendar hold${res.holds_released === 1 ? "" : "s"}.`);
      } else {
        onToast("Opening link expired.");
      }
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not release opening.");
    } finally {
      setReleasingId(null);
    }
  }

  function addCustomQuestion() {
    const lbl = newQuestionLabel.trim();
    if (!lbl) return;
    setCustomQuestions((prev) => [
      ...prev,
      { id: `q_${Date.now().toString(36)}`, label: lbl, type: "text", required: false },
    ]);
    setNewQuestionLabel("");
  }

  const isMac =
    typeof navigator !== "undefined" && /Mac|iPhone|iPad/i.test(navigator.platform || navigator.userAgent);

  return (
    <aside className="vcal-rail vcal-slots-rail">
      <div className="vcal-slots-header">
        <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
          <strong>Openings</strong>
          {pickedSlots.length > 0 && (
            <span className="badge">{pickedSlots.length}</span>
          )}
        </div>
        <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
          {pickedSlots.length > 0 && (
            <button type="button" className="vcal-rail-link" onClick={onClearSlots}>
              Clear
            </button>
          )}
          <button
            type="button"
            className="btn btn-sm"
            onClick={onExitSlotsMode}
            title="Exit Openings mode (A or Esc)"
          >
            Done
          </button>
        </div>
      </div>

      <div className="vcal-slots-scroll">
        {/* Live email preview */}
        <div className="vcal-slots-preview-wrap">
          {pickedSlots.length === 0 ? (
            <div className="vcal-slots-empty">
              Drag across open gaps on your calendar to offer bookable times.
            </div>
          ) : (
            <pre className="vcal-snippet-box">{previewText}</pre>
          )}
        </div>

        {/* Section 1: Styling */}
        <section className="vcal-slots-group">
          <button
            type="button"
            className="vcal-slots-group-head"
            onClick={() => setOpenStyling((v) => !v)}
          >
            <span>Styling</span>
            <span className="vcal-slots-chev">{openStyling ? "⌃" : "⌄"}</span>
          </button>
          {openStyling && (
            <div className="vcal-slots-fields">
              <label className="vcal-slots-row">
                <span>Booking link style</span>
                <select
                  className="input"
                  value={prefs.linkStyle}
                  onChange={(e) =>
                    patchPrefs({ linkStyle: e.target.value as SlotsPrefs["linkStyle"] })
                  }
                >
                  <option value="plaintext_url">Plaintext + URL</option>
                  <option value="plaintext_only">Plaintext only</option>
                  <option value="hyperlinked">Hyperlinked</option>
                </select>
              </label>
              <label className="vcal-slots-row">
                <span>Date &amp; time</span>
                <select
                  className="input"
                  value={prefs.dateFormat}
                  onChange={(e) =>
                    patchPrefs({ dateFormat: e.target.value as SlotsPrefs["dateFormat"] })
                  }
                >
                  <option value="default">Default</option>
                  <option value="short">Short (Dec 11)</option>
                  <option value="24h">24-hour (14:00)</option>
                </select>
              </label>
            </div>
          )}
        </section>

        {/* Section 2: Holds */}
        <section className="vcal-slots-group">
          <button
            type="button"
            className="vcal-slots-group-head"
            onClick={() => setOpenHolds((v) => !v)}
          >
            <span>Holds</span>
            <span className="vcal-slots-chev">{openHolds ? "⌃" : "⌄"}</span>
          </button>
          {openHolds && (
            <div className="vcal-slots-fields">
              <label className="vcal-slots-check">
                <input
                  type="checkbox"
                  checked={prefs.createHolds}
                  onChange={(e) => patchPrefs({ createHolds: e.target.checked })}
                />
                <span>Create Holds for Openings</span>
              </label>
              <p className="vcal-slots-hint">
                Auto-create calendar holds from dragged openings. Unused holds are released automatically when booked.
              </p>

              <div className={`vcal-slots-subfields${prefs.createHolds ? "" : " disabled"}`}>
                <label className="vcal-slots-row">
                  <span>Title</span>
                  <input
                    className="input"
                    disabled={!prefs.createHolds}
                    value={prefs.holdTitle}
                    onChange={(e) => patchPrefs({ holdTitle: e.target.value })}
                    placeholder="Hold"
                  />
                </label>

                <div className="vcal-slots-row">
                  <span>Holds color</span>
                  <div className="vcal-slots-swatches">
                    {HOLD_COLORS.map((c) => (
                      <button
                        key={c.hex}
                        type="button"
                        disabled={!prefs.createHolds}
                        className={`vcal-slots-swatch${prefs.holdColor === c.hex ? " active" : ""}`}
                        style={{ background: c.hex }}
                        title={c.label}
                        onClick={() => patchPrefs({ holdColor: c.hex })}
                      />
                    ))}
                  </div>
                </div>

                <label className="vcal-slots-row">
                  <span>Attendees</span>
                  <input
                    className="input"
                    disabled={!prefs.createHolds}
                    value={prefs.holdAttendees}
                    onChange={(e) => patchPrefs({ holdAttendees: e.target.value })}
                    placeholder="Add attendees"
                  />
                </label>

                <label className="vcal-slots-row">
                  <span>Availability</span>
                  <select
                    className="input"
                    disabled={!prefs.createHolds}
                    value={prefs.holdBusy}
                    onChange={(e) =>
                      patchPrefs({ holdBusy: e.target.value as "free" | "busy" })
                    }
                  >
                    <option value="free">Free</option>
                    <option value="busy">Busy</option>
                  </select>
                </label>
              </div>
            </div>
          )}
        </section>

        {/* Section 3: Personalize invite */}
        <section className="vcal-slots-group">
          <button
            type="button"
            className="vcal-slots-group-head"
            onClick={() => setOpenPersonalize((v) => !v)}
          >
            <span>Personalize invite</span>
            <span className="vcal-slots-chev">{openPersonalize ? "⌃" : "⌄"}</span>
          </button>
          {openPersonalize && (
            <div className="vcal-slots-fields">
              <label className="vcal-slots-row">
                <span>Invitee Email</span>
                <input
                  className="input"
                  type="email"
                  value={inviteeEmail}
                  onChange={(e) => setInviteeEmail(e.target.value)}
                  placeholder="alex@company.com"
                />
              </label>
              <label className="vcal-slots-row">
                <span>Invitee Name</span>
                <input
                  className="input"
                  value={inviteeName}
                  onChange={(e) => setInviteeName(e.target.value)}
                  placeholder="Alex Rivera"
                />
              </label>
            </div>
          )}
        </section>

        {/* Section 4: Meeting details */}
        <section className="vcal-slots-group">
          <button
            type="button"
            className="vcal-slots-group-head"
            onClick={() => setOpenDetails((v) => !v)}
          >
            <span>Meeting details</span>
            <span className="vcal-slots-chev">{openDetails ? "⌃" : "⌄"}</span>
          </button>
          {openDetails && (
            <div className="vcal-slots-fields">
              <div className="vcal-slots-row">
                <span>Title</span>
                <div style={{ display: "flex", flexDirection: "column", gap: 4, flex: 1, minWidth: 0 }}>
                  <input
                    className="input"
                    value={prefs.titleTemplate}
                    onChange={(e) => patchPrefs({ titleTemplate: e.target.value })}
                    placeholder={`${account.name || "Me"} <> {{invitee_name}}`}
                  />
                  {!prefs.titleTemplate.includes("{{invitee_name}}") && (
                    <button
                      type="button"
                      className="vcal-rail-link"
                      style={{ alignSelf: "flex-start", fontSize: 10.5 }}
                      onClick={() =>
                        patchPrefs({
                          titleTemplate: `${prefs.titleTemplate.trim()} {{invitee_name}}`.trim(),
                        })
                      }
                    >
                      + Insert {"{{invitee_name}}"}
                    </button>
                  )}
                </div>
              </div>

              <label className="vcal-slots-row">
                <span>Attendees</span>
                <input
                  className="input"
                  value={prefs.attendees}
                  onChange={(e) => patchPrefs({ attendees: e.target.value })}
                  placeholder="Add attendees"
                />
              </label>

              <label className="vcal-slots-row">
                <span>Duration</span>
                <div style={{ display: "flex", alignItems: "center", gap: 6, flex: 1 }}>
                  <select
                    className="input"
                    style={{ width: 82 }}
                    value={prefs.durationMin}
                    onChange={(e) => patchPrefs({ durationMin: Number(e.target.value) })}
                  >
                    {DURATIONS.map((d) => (
                      <option key={d} value={d}>
                        {d}
                      </option>
                    ))}
                  </select>
                  <span className="muted" style={{ fontSize: 11.5 }}>
                    minutes
                  </span>
                </div>
              </label>

              <label className="vcal-slots-row">
                <span>Conferencing</span>
                <select
                  className="input"
                  value={prefs.conferencing}
                  onChange={(e) =>
                    patchPrefs({
                      conferencing: e.target.value as SlotsPrefs["conferencing"],
                    })
                  }
                >
                  <option value="">None</option>
                  <option value="google_meet">Google Meet</option>
                  <option value="teams">Microsoft Teams</option>
                  <option value="custom">Custom link</option>
                </select>
              </label>

              <label className="vcal-slots-row">
                <span>Location</span>
                <input
                  className="input"
                  value={prefs.location}
                  onChange={(e) => patchPrefs({ location: e.target.value })}
                  placeholder={
                    prefs.conferencing === "custom" ? "https://meet.example.com/room" : "Optional"
                  }
                />
              </label>

              <label className="vcal-slots-row">
                <span>Calendar</span>
                <select
                  className="input"
                  value={prefs.calendarId}
                  onChange={(e) => patchPrefs({ calendarId: e.target.value })}
                >
                  <option value="">Default calendar</option>
                  {writableCalendars.map((c) => (
                    <option key={c.id} value={c.id}>
                      {c.name}
                      {c.accountLabel ? ` (${c.accountLabel})` : ""}
                    </option>
                  ))}
                </select>
              </label>

              {/* Conflict overrides */}
              <div className="vcal-slots-divider" />

              <label className="vcal-slots-switch-row">
                <span>Ignore all conflicts</span>
                <input
                  type="checkbox"
                  className="vcal-switch"
                  checked={prefs.ignoreAllConflicts}
                  onChange={(e) => patchPrefs({ ignoreAllConflicts: e.target.checked })}
                />
              </label>

              <label className="vcal-slots-switch-row">
                <span>Ignore my internal conflicts</span>
                <input
                  type="checkbox"
                  className="vcal-switch"
                  disabled={prefs.ignoreAllConflicts}
                  checked={prefs.ignoreInternalConflicts}
                  onChange={(e) => patchPrefs({ ignoreInternalConflicts: e.target.checked })}
                />
              </label>

              <label className="vcal-slots-switch-row">
                <span>Ignore flexible meetings</span>
                <input
                  type="checkbox"
                  className="vcal-switch"
                  disabled={prefs.ignoreAllConflicts}
                  checked={prefs.ignoreFlexibleMeetings}
                  onChange={(e) => patchPrefs({ ignoreFlexibleMeetings: e.target.checked })}
                />
              </label>

              <label className="vcal-slots-row">
                <span>Check for conflict</span>
                <select
                  className="input"
                  disabled={prefs.ignoreAllConflicts}
                  value={prefs.checkConflictCalId}
                  onChange={(e) => patchPrefs({ checkConflictCalId: e.target.value })}
                >
                  <option value="">Default (Main)</option>
                  {allCalendars.map((c) => (
                    <option key={c.id} value={c.id}>
                      {c.name}
                    </option>
                  ))}
                </select>
              </label>

              {/* Expandable description & custom questions */}
              <div className="vcal-slots-divider" />

              <button
                type="button"
                className="vcal-slots-add-btn"
                onClick={() => setShowDescription((v) => !v)}
              >
                {showDescription ? "− Hide description" : "+ Add description"}
              </button>
              {showDescription && (
                <textarea
                  className="input"
                  rows={2}
                  value={description}
                  onChange={(e) => setDescription(e.target.value)}
                  placeholder="Agenda or notes included in the invite…"
                />
              )}

              <button
                type="button"
                className="vcal-slots-add-btn"
                onClick={() => setShowQuestions((v) => !v)}
              >
                {showQuestions ? "− Hide Custom Questions" : "+ Show Custom Questions"}
              </button>
              {showQuestions && (
                <div className="vcal-slots-questions-box">
                  {eventTypes.length > 0 && (
                    <select
                      className="input"
                      value={questionsEventTypeId}
                      onChange={(e) => setQuestionsEventTypeId(e.target.value)}
                    >
                      <option value="">Use custom questions below</option>
                      {eventTypes.map((et) => (
                        <option key={et.id} value={et.id}>
                          Copy questions from: {et.name}
                        </option>
                      ))}
                    </select>
                  )}
                  {customQuestions.map((q) => (
                    <div key={q.id} className="vcal-slots-q-item">
                      <span>{q.label}</span>
                      <button
                        type="button"
                        className="vcal-rail-link"
                        onClick={() =>
                          setCustomQuestions((prev) => prev.filter((x) => x.id !== q.id))
                        }
                      >
                        &times;
                      </button>
                    </div>
                  ))}
                  <div style={{ display: "flex", gap: 6 }}>
                    <input
                      className="input"
                      value={newQuestionLabel}
                      onChange={(e) => setNewQuestionLabel(e.target.value)}
                      placeholder="Add intake question…"
                      onKeyDown={(e) => {
                        if (e.key === "Enter") {
                          e.preventDefault();
                          addCustomQuestion();
                        }
                      }}
                    />
                    <button type="button" className="btn btn-sm" onClick={addCustomQuestion}>
                      Add
                    </button>
                  </div>
                </div>
              )}
            </div>
          )}
        </section>

        {/* Section 5: Active Slot Offers & Holds */}
        {activeOffers.length > 0 && (
          <section className="vcal-slots-group">
            <button
              type="button"
              className="vcal-slots-group-head"
              onClick={() => setOpenActiveOffers((v) => !v)}
            >
              <span>Active openings ({activeOffers.length})</span>
              <span className="vcal-slots-chev">{openActiveOffers ? "⌃" : "⌄"}</span>
            </button>
            {openActiveOffers && (
              <div className="vcal-slots-offers-list">
                {activeOffers.map((o) => (
                  <div key={o.id} className="vcal-slots-offer-card">
                    <div className="vcal-slots-offer-title">{o.title}</div>
                    <div className="vcal-slots-offer-meta">
                      {o.duration_min}m · {o.windows.length} window
                      {o.windows.length === 1 ? "" : "s"}
                      {o.hold_event_ids.length > 0
                        ? ` · ${o.hold_event_ids.length} hold${o.hold_event_ids.length === 1 ? "" : "s"}`
                        : ""}
                    </div>
                    <div style={{ display: "flex", gap: 6, marginTop: 4 }}>
                      <button
                        type="button"
                        className="btn btn-sm"
                        onClick={() => {
                          navigator.clipboard?.writeText(o.url).catch(() => {});
                          onToast("Copied booking link!");
                        }}
                      >
                        Copy link
                      </button>
                      <button
                        type="button"
                        className="btn btn-sm btn-danger"
                        disabled={releasingId === o.id}
                        onClick={() => releaseOffer(o.id)}
                      >
                        {releasingId === o.id
                          ? "Releasing…"
                          : o.hold_event_ids.length > 0
                            ? "Release holds"
                            : "Expire"}
                      </button>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </section>
        )}
      </div>

      {/* Sticky Vimcal-style footer CTA */}
      <div className="vcal-slots-footer">
        <button
          type="button"
          className="btn btn-primary vcal-slots-copy-btn"
          disabled={pickedSlots.length === 0 || copying}
          onClick={() => void handleCopySlots()}
        >
          <span>
            {copying
              ? "Creating link…"
              : copiedState
                ? "Copied to clipboard!"
                : "Copy to clipboard"}
          </span>
          <span className="vcal-slots-copy-keys">
            <kbd>{isMac ? "⌘" : "Ctrl"}</kbd>
            <kbd>C</kbd>
          </span>
        </button>
      </div>
    </aside>
  );
}
