import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { vcFetch, type VisiCalClientOptions } from "../client";
import type {
  WorkspaceAccount as Account,
  WorkspaceCalendarEvent as CalendarEventItem,
  WorkspaceConnection as ConnectionItem,
  WorkspaceEventType as EventType,
  WorkspaceNativeCalendar as NativeCalendarItem,
} from "./types";
import {
  getZonedParts,
  parseQuickEventInput,
  zonedWallTimeToUTC,
  type NLPContact,
  type NLPToken,
} from "./nlpEvent";
import {
  calendarShortcutSections,
  formatHourDelta,
  formatZoneLiveClock,
  getAllTravelZones,
  keyLabel,
} from "./calendarShortcuts";
import {
  deleteEventTemplate,
  eventTypeToTemplate,
  loadEventTemplates,
  saveEventTemplate,
  type EventTemplate,
} from "./eventTemplates";
import { SlotsRailPanel } from "./SlotsRailPanel";

const NON_TEXT_INPUTS = new Set(["checkbox", "radio", "button", "submit", "reset", "color", "file", "image"]);

function isTypingTarget(target: EventTarget | null): boolean {
  const el = target as HTMLElement | null;
  if (!el) return false;
  if (el.isContentEditable || el.tagName === "TEXTAREA" || el.tagName === "SELECT") return true;
  return el.tagName === "INPUT" && !NON_TEXT_INPUTS.has((el as HTMLInputElement).type);
}

type ViewMode = "day" | "4day" | "week" | "month" | "agenda";

function eventStateClass(ev: { status?: string; rsvp_status?: string }): string {
  if (ev.status === "cancelled") return "cancelled";
  if (ev.rsvp_status === "declined") return "declined";
  if (ev.rsvp_status === "needs_action") return "pending";
  if (ev.rsvp_status === "tentative" || ev.status === "tentative") return "tentative";
  return "";
}

export interface CalendarWorkspaceProps extends VisiCalClientOptions {
  /** Optional pre-loaded account (auto-fetched from /api/v1/me when omitted). */
  account?: Account;
  /** Optional pre-loaded external calendar connections (auto-fetched from /api/v1/connections when omitted). */
  connections?: ConnectionItem[];
  /** Optional pre-loaded booking event types (auto-fetched from /api/v1/event-types when omitted). */
  eventTypes?: EventType[];
  /** Theme override ("dark" or "light"); defaults to host document data-theme. */
  theme?: "light" | "dark";
  /** Disable calendar keyboard shortcuts when the host app has its own dialog open. */
  shortcutsEnabled?: boolean;
  sidebarCollapsed?: boolean;
  onSetSidebarCollapsed?: (collapsed: boolean) => void;
  onSwitchTab?: (tab: string) => void;
  onRefreshWorkspace?: () => Promise<void>;
  onError?: (msg: string | null) => void;
}

interface UnifiedCalendarMeta {
  id: string;
  source: "native" | "google" | "microsoft";
  name: string;
  color: string;
  writable: boolean;
  isMain: boolean;
  accountLabel?: string;
}

type DraftLockField =
  | "title"
  | "date"
  | "time"
  | "allDay"
  | "rrule"
  | "location"
  | "conferencing"
  | "attendees"
  | "timezone";

interface DraftInspectorState {
  mode: "create" | "edit";
  eventId?: string;
  nlpText: string;
  ignoredTokenIds: string[];
  tokens: NLPToken[];
  baseDateYMD: string;
  baseStartMin: number;
  baseEndMin: number;
  locked: Partial<Record<DraftLockField, boolean>>;
  title: string;
  calendarId: string;
  dateStr: string; // YYYY-MM-DD (in primaryTZ)
  startTime: string; // HH:MM (in primaryTZ)
  endTime: string; // HH:MM (in primaryTZ)
  allDay: boolean;
  timezone: string; // Source TZ if inline TZ was parsed, else primaryTZ
  location: string;
  conferencing: "" | "google_meet" | "zoom" | "teams" | "custom";
  meetingUrl: string;
  attendees: NLPContact[];
  description: string;
  rrule: string;
  busy: "busy" | "free";
}

interface DragState {
  kind: "create" | "move" | "resize";
  dayIndex: number;
  startMin: number;
  currentMin: number;
  originClientX: number;
  originClientY: number;
  moved: boolean;
  event?: CalendarEventItem;
  durationMin?: number;
  offsetMin?: number;
}

const DEFAULT_HOUR_HEIGHT = 56; // px per hour at 50% zoom
const HOURS = Array.from({ length: 24 }, (_, i) => i);
const WEEKDAY_SHORT = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const WORKWEEK_SHORT = ["Mon", "Tue", "Wed", "Thu", "Fri"];

function getISOWeekNumber(year: number, month: number, day: number): number {
  const d = new Date(Date.UTC(year, month, day));
  const dayNum = d.getUTCDay() || 7;
  d.setUTCDate(d.getUTCDate() + 4 - dayNum);
  const yearStart = new Date(Date.UTC(d.getUTCFullYear(), 0, 1));
  return Math.ceil(((d.getTime() - yearStart.getTime()) / 86400000 + 1) / 7);
}

const QUICK_PIN_ZONES = [
  { tz: "America/Los_Angeles", label: "PST · Los Angeles" },
  { tz: "America/Denver", label: "MST · Denver" },
  { tz: "America/Chicago", label: "CST · Chicago" },
  { tz: "America/New_York", label: "EST · New York" },
  { tz: "UTC", label: "UTC · Universal" },
  { tz: "Europe/London", label: "GMT · London" },
  { tz: "Europe/Berlin", label: "CET · Berlin" },
  { tz: "Asia/Dubai", label: "GST · Dubai" },
  { tz: "Asia/Singapore", label: "SGT · Singapore" },
  { tz: "Asia/Tokyo", label: "JST · Tokyo" },
  { tz: "Australia/Sydney", label: "AEDT · Sydney" },
];

function shortTZLabel(tz: string): string {
  try {
    const parts = new Intl.DateTimeFormat("en-US", {
      timeZone: tz,
      timeZoneName: "short",
    }).formatToParts(new Date());
    const name = parts.find((p) => p.type === "timeZoneName")?.value;
    if (name && name.length <= 5) return name;
  } catch {
    // ignore
  }
  const seg = tz.split("/").pop() || tz;
  return seg.slice(0, 4).toUpperCase();
}

function formatHourInTZ(utcSec: number, tz: string, hour12: boolean): string {
  try {
    return new Intl.DateTimeFormat(undefined, {
      timeZone: tz,
      hour: "numeric",
      hour12,
    })
      .format(new Date(utcSec * 1000))
      .replace(" AM", "a")
      .replace(" PM", "p");
  } catch {
    return "";
  }
}

function formatClock(utcSec: number, tz: string, hour12: boolean): string {
  try {
    return new Intl.DateTimeFormat(undefined, {
      timeZone: tz,
      hour: "numeric",
      minute: "2-digit",
      hour12,
    }).format(new Date(utcSec * 1000));
  } catch {
    return "";
  }
}

function formatDayYMD(year: number, month: number, day: number): string {
  return `${year}-${String(month + 1).padStart(2, "0")}-${String(day).padStart(2, "0")}`;
}

function minToHHMM(min: number): string {
  const clamped = Math.max(0, Math.min(23 * 60 + 45, min));
  const h = Math.floor(clamped / 60);
  const m = clamped % 60;
  return `${String(h).padStart(2, "0")}:${String(m).padStart(2, "0")}`;
}

function hhmmToMin(s: string): number {
  const [h, m] = s.split(":").map(Number);
  if (Number.isNaN(h) || Number.isNaN(m)) return 540;
  return Math.max(0, Math.min(24 * 60, h * 60 + m));
}

function snap15(min: number): number {
  return Math.max(0, Math.min(24 * 60, Math.round(min / 15) * 15));
}

interface PositionedEvent {
  event: CalendarEventItem;
  topPx: number;
  heightPx: number;
  col: number;
  totalCols: number;
  leftPct: number;
  widthPct: number;
  zIndex: number;
  overlapping: boolean;
}

function layoutDayEvents(
  dayEvents: CalendarEventItem[],
  dayStartUTC: number,
  dayEndUTC: number,
  hourHeight: number,
  eventLayout: "side_by_side" | "overlap",
): PositionedEvent[] {
  if (dayEvents.length === 0) return [];
  const sorted = [...dayEvents].sort((a, b) => a.start_utc - b.start_utc || b.end_utc - a.end_utc);

  // Build overlap clusters so non-overlapping events take full width.
  const clusters: CalendarEventItem[][] = [];
  let cur: CalendarEventItem[] = [];
  let clusterEnd = -1;
  for (const ev of sorted) {
    const s = Math.max(ev.start_utc, dayStartUTC);
    const e = Math.min(ev.end_utc, dayEndUTC);
    if (cur.length === 0) {
      cur.push(ev);
      clusterEnd = e;
    } else if (s < clusterEnd) {
      cur.push(ev);
      if (e > clusterEnd) clusterEnd = e;
    } else {
      clusters.push(cur);
      cur = [ev];
      clusterEnd = e;
    }
  }
  if (cur.length > 0) clusters.push(cur);

  const out: PositionedEvent[] = [];
  for (const cluster of clusters) {
    const colEnds: number[] = [];
    const assigned: Array<{ ev: CalendarEventItem; col: number }> = [];
    for (const ev of cluster) {
      const s = Math.max(ev.start_utc, dayStartUTC);
      const e = Math.min(ev.end_utc, dayEndUTC);
      let col = colEnds.findIndex((endT) => endT <= s);
      if (col === -1) {
        col = colEnds.length;
        colEnds.push(e);
      } else {
        colEnds[col] = e;
      }
      assigned.push({ ev, col });
    }
    const totalCols = Math.max(1, colEnds.length);
    for (const { ev, col } of assigned) {
      const s = Math.max(ev.start_utc, dayStartUTC);
      const e = Math.min(ev.end_utc, dayEndUTC);
      const startMin = (s - dayStartUTC) / 60;
      const durMin = Math.max(18, (e - s) / 60);

      let leftPct = (col / totalCols) * 100;
      let widthPct = (1 / totalCols) * 100;
      let zIndex = 2;
      let overlapping = false;

      if (eventLayout === "overlap" && totalCols > 1) {
        overlapping = true;
        const step = Math.min(100 / totalCols, 58 / Math.max(1, totalCols - 1));
        leftPct = Math.min(72, col * step);
        widthPct = col === totalCols - 1
          ? Math.max(28, 100 - leftPct)
          : Math.min(100 - leftPct, Math.max(38, step + 24));
        zIndex = 2 + col;
      }

      out.push({
        event: ev,
        topPx: (startMin / 60) * hourHeight,
        heightPx: Math.max(20, (durMin / 60) * hourHeight - 2),
        col,
        totalCols,
        leftPct,
        widthPct,
        zIndex,
        overlapping,
      });
    }
  }
  return out;
}

export function CalendarWorkspace({
  apiBaseUrl,
  authToken,
  account: propAccount,
  connections: propConnections,
  eventTypes: propEventTypes,
  theme,
  shortcutsEnabled = true,
  sidebarCollapsed = false,
  onSetSidebarCollapsed,
  onSwitchTab: propOnSwitchTab,
  onRefreshWorkspace: propOnRefreshWorkspace,
  onError: propOnError,
}: CalendarWorkspaceProps) {
  const clientOpts = useMemo<VisiCalClientOptions>(
    () => ({ apiBaseUrl, authToken }),
    [apiBaseUrl, authToken],
  );
  const apiFetch = useCallback(
    <T,>(path: string, init?: RequestInit) => vcFetch<T>(clientOpts, path, init),
    [clientOpts],
  );

  const [fetchedAccount, setFetchedAccount] = useState<Account | null>(null);
  const [fetchedConnections, setFetchedConnections] = useState<ConnectionItem[]>([]);
  const [fetchedEventTypes, setFetchedEventTypes] = useState<EventType[]>([]);
  const [internalError, setInternalError] = useState<string | null>(null);

  const onError = useCallback(
    (msg: string | null) => {
      if (propOnError) propOnError(msg);
      else setInternalError(msg);
    },
    [propOnError],
  );
  const onSwitchTab = useCallback(
    (tab: string) => {
      propOnSwitchTab?.(tab);
    },
    [propOnSwitchTab],
  );

  const loadSelfMetadata = useCallback(async () => {
    if (propAccount && propConnections && propEventTypes) return;
    try {
      const tasks: Promise<void>[] = [];
      if (!propAccount) {
        tasks.push(
          apiFetch<{ account: Account }>("/api/v1/me").then((r) => setFetchedAccount(r.account)),
        );
      }
      if (!propConnections) {
        tasks.push(
          apiFetch<{ connections: ConnectionItem[] }>("/api/v1/connections").then((r) =>
            setFetchedConnections(r.connections || []),
          ),
        );
      }
      if (!propEventTypes) {
        tasks.push(
          apiFetch<{ event_types: EventType[] }>("/api/v1/event-types").then((r) =>
            setFetchedEventTypes(r.event_types || []),
          ),
        );
      }
      await Promise.all(tasks);
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not load VisiCal workspace.");
    }
  }, [apiFetch, propAccount, propConnections, propEventTypes, onError]);

  useEffect(() => {
    void loadSelfMetadata();
  }, [loadSelfMetadata]);

  const onRefreshWorkspace = useCallback(async () => {
    if (propOnRefreshWorkspace) {
      await propOnRefreshWorkspace();
    } else {
      await loadSelfMetadata();
    }
  }, [propOnRefreshWorkspace, loadSelfMetadata]);

  const account: Account = propAccount || fetchedAccount || {
    id: "",
    slug: "",
    email: "",
    name: "",
    timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC",
    time_format: "12h",
  };
  const connections = propConnections ?? fetchedConnections;
  const eventTypes = propEventTypes ?? fetchedEventTypes;

  const homeTZ = account.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  const [travelTZ, setTravelTZ] = useState<string | null>(null);
  const [lastTravelTZ, setLastTravelTZ] = useState<string | null>(() => {
    try {
      return localStorage.getItem("visical-last-travel-tz") || null;
    } catch {
      return null;
    }
  });
  const primaryTZ = travelTZ || homeTZ;
  const hour12 = account.time_format !== "24h";

  const [view, setView] = useState<ViewMode>("week");
  const [anchorDate, setAnchorDate] = useState<{ year: number; month: number; day: number }>(() => {
    const p = getZonedParts(Math.floor(Date.now() / 1000), primaryTZ);
    return { year: p.year, month: p.month, day: p.day };
  });

  const [nativeCals, setNativeCals] = useState<NativeCalendarItem[]>([]);
  const [events, setEvents] = useState<CalendarEventItem[]>([]);
  const [loading, setLoading] = useState(false);

  const [hiddenCalIds, setHiddenCalIds] = useState<Record<string, boolean>>(() => {
    try {
      return JSON.parse(localStorage.getItem("visical-hidden-cals") || "{}");
    } catch {
      return {};
    }
  });
  const [pinnedTZs, setPinnedTZs] = useState<string[]>(() => {
    try {
      const saved = JSON.parse(localStorage.getItem("visical-pinned-tzs") || "[]");
      return Array.isArray(saved) ? saved.slice(0, 2) : [];
    } catch {
      return [];
    }
  });
  const [tzMenuOpen, setTzMenuOpen] = useState(false);
  const [showRail, setShowRail] = useState(true);

  // Slots overlay mode (Vimcal S key!)
  const [slotsMode, setSlotsMode] = useState(false);
  const [pickedSlots, setPickedSlots] = useState<Array<{ start_utc: number; end_utc: number }>>([]);

  // Command Palette (Cmd+K) & Docked Right-Hand Inspector (Create / Edit / View)
  const [cmdOpen, setCmdOpen] = useState(false);
  const [cmdQuery, setCmdQuery] = useState("");
  const cmdInputRef = useRef<HTMLInputElement | null>(null);

  const [inspected, setInspected] = useState<CalendarEventItem | null>(null);
  const [draft, setDraft] = useState<DraftInspectorState | null>(null);
  const [attendeeInput, setAttendeeInput] = useState("");
  const [savingDraft, setSavingDraft] = useState(false);
  const nlpInputRef = useRef<HTMLInputElement | null>(null);

  // Instant Event Search ("/") & Mini-Month state & transient toast ("V" join feedback)
  const [searchOpen, setSearchOpen] = useState(false);
  const [searchQuery, setSearchQuery] = useState("");
  const [searchMainOnly, setSearchMainOnly] = useState(false);
  const [searchPool, setSearchPool] = useState<CalendarEventItem[]>([]);
  const [searchLoading, setSearchLoading] = useState(false);
  const [searchIdx, setSearchIdx] = useState(0);
  const searchInputRef = useRef<HTMLInputElement | null>(null);

  const [miniMonth, setMiniMonth] = useState<{ year: number; month: number }>(() => {
    const p = getZonedParts(Math.floor(Date.now() / 1000), primaryTZ);
    return { year: p.year, month: p.month };
  });
  const [togglingMainId, setTogglingMainId] = useState<string | null>(null);
  const [toastMsg, setToastMsg] = useState<string | null>(null);

  // Time Travel ("Z") modal, Searchable Shortcuts Drawer ("?"), and 2-key chord buffer ("G"/"Y")
  const [travelOpen, setTravelOpen] = useState(false);
  const [travelQuery, setTravelQuery] = useState("");
  const [travelIdx, setTravelIdx] = useState(0);
  const travelInputRef = useRef<HTMLInputElement | null>(null);

  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [shortcutsQuery, setShortcutsQuery] = useState("");
  const shortcutsInputRef = useRef<HTMLInputElement | null>(null);

  // Event Templates ("Mod+;" / Command Palette) — user-saved templates + existing Event Types
  const [savedTemplates, setSavedTemplates] = useState<EventTemplate[]>(() => loadEventTemplates());
  const [templateOpen, setTemplateOpen] = useState(false);
  const [templateMode, setTemplateMode] = useState<"pick" | "edit">("pick");
  const [templateQuery, setTemplateQuery] = useState("");
  const [templateIdx, setTemplateIdx] = useState(0);
  const templateInputRef = useRef<HTMLInputElement | null>(null);
  const [tplDraft, setTplDraft] = useState<{
    id?: string;
    name: string;
    title: string;
    durationMin: number;
    location: string;
    conferencing: "" | "google_meet" | "zoom" | "teams" | "custom";
    meetingUrl: string;
    attendeesText: string;
    description: string;
    rrule: string;
    busy: "busy" | "free";
    allDay: boolean;
  }>({
    name: "",
    title: "",
    durationMin: 30,
    location: "",
    conferencing: "",
    meetingUrl: "",
    attendeesText: "",
    description: "",
    rrule: "",
    busy: "busy",
    allDay: false,
  });

  const [pendingChord, setPendingChord] = useState<"g" | "y" | null>(null);
  const chordTimerRef = useRef<number | null>(null);

  // Keep mini-month synced whenever the main grid moves to a new month.
  useEffect(() => {
    setMiniMonth((cur) =>
      cur.year === anchorDate.year && cur.month === anchorDate.month
        ? cur
        : { year: anchorDate.year, month: anchorDate.month },
    );
  }, [anchorDate.year, anchorDate.month]);

  // Pointer drag state (create / move / resize)
  const [drag, setDrag] = useState<DragState | null>(null);
  const gridColsRef = useRef<HTMLDivElement | null>(null);
  const scrollBodyRef = useRef<HTMLDivElement | null>(null);

  // Live clock for "Now" line & "Up Next" HUD
  const [nowSec, setNowSec] = useState(() => Math.floor(Date.now() / 1000));
  useEffect(() => {
    const id = window.setInterval(() => setNowSec(Math.floor(Date.now() / 1000)), 30_000);
    return () => window.clearInterval(id);
  }, []);

  // Account Calendar Preferences (layout, zoom, filters, dedup, speedy meetings)
  const [rsvpNotice, setRsvpNotice] = useState<string | null>(null);
  const [showDeclinedOverride, setShowDeclinedOverride] = useState<boolean | null>(null);
  const [savingDeclinedPref, setSavingDeclinedPref] = useState(false);

  const calPrefs = useMemo(() => {
    const raw = account.calendar_prefs;
    const z = raw?.zoom;
    const zoom: 25 | 50 | 75 | 100 = z === 25 || z === 50 || z === 75 || z === 100 ? z : 50;
    return {
      eventLayout: (raw?.event_layout === "overlap" ? "overlap" : "side_by_side") as
        | "side_by_side"
        | "overlap",
      zoom,
      showWeekNumbers: Boolean(raw?.show_week_numbers),
      dimPastEvents: raw?.dim_past_events ?? true,
      mergeDuplicates: raw?.merge_duplicates ?? true,
      hideWeekends: Boolean(raw?.hide_weekends),
      showDeclinedEvents: showDeclinedOverride !== null ? showDeclinedOverride : Boolean(raw?.show_declined_events),
      defaultMeetingMin:
        raw?.default_meeting_min && raw.default_meeting_min >= 5 && raw.default_meeting_min <= 240
          ? raw.default_meeting_min
          : 30,
      speedyMeetings: Boolean(raw?.speedy_meetings),
    };
  }, [account.calendar_prefs, showDeclinedOverride]);

  useEffect(() => {
    setShowDeclinedOverride(null);
  }, [account.calendar_prefs?.show_declined_events]);

  useEffect(() => {
    setRsvpNotice(null);
  }, [inspected?.id]);

  const hourHeight =
    calPrefs.zoom === 25
      ? 42
      : calPrefs.zoom === 75
        ? 76
        : calPrefs.zoom === 100
          ? 104
          : DEFAULT_HOUR_HEIGHT;

  const effectiveDefaultMin = useMemo(() => {
    const base = calPrefs.defaultMeetingMin;
    if (!calPrefs.speedyMeetings) return base;
    return base >= 60 ? base - 10 : Math.max(5, base - 5);
  }, [calPrefs.defaultMeetingMin, calPrefs.speedyMeetings]);

  // Auto-scroll to 8:00 AM on first mount or switching into day/week view
  useEffect(() => {
    if (view !== "month" && view !== "agenda" && scrollBodyRef.current) {
      scrollBodyRef.current.scrollTop = 7.5 * hourHeight;
    }
  }, [view, hourHeight]);

  // Unified calendar metadata list (Native + Google + Microsoft), with Main Calendar flag mapped from check_conflicts
  const allCalendars = useMemo<UnifiedCalendarMeta[]>(() => {
    const list: UnifiedCalendarMeta[] = [];
    for (const nc of nativeCals) {
      list.push({
        id: nc.id,
        source: "native",
        name: nc.name,
        color: nc.color || "#14b8a6",
        writable: true,
        isMain: Boolean(nc.check_conflicts),
        accountLabel: "VisiCal",
      });
    }
    for (const conn of connections) {
      const defaultColor = conn.provider === "microsoft" ? "#0ea5e9" : "#6366f1";
      for (const c of conn.calendars || []) {
        list.push({
          id: c.id,
          source: conn.provider === "microsoft" ? "microsoft" : "google",
          name: c.name || c.external_id,
          color: defaultColor,
          writable: true,
          isMain: Boolean(c.check_conflicts),
          accountLabel: conn.provider_email || conn.provider,
        });
      }
    }
    return list;
  }, [nativeCals, connections]);

  const calById = useMemo(() => {
    const m = new Map<string, UnifiedCalendarMeta>();
    for (const c of allCalendars) m.set(c.id, c);
    return m;
  }, [allCalendars]);

  const mainCalendars = useMemo(() => allCalendars.filter((c) => c.isMain), [allCalendars]);
  const otherCalendars = useMemo(() => allCalendars.filter((c) => !c.isMain), [allCalendars]);
  const mainCalIds = useMemo(() => new Set(mainCalendars.map((c) => c.id)), [mainCalendars]);

  // Visible days for current view
  const visibleDays = useMemo(() => {
    const base = new Date(Date.UTC(anchorDate.year, anchorDate.month, anchorDate.day, 12));
    if (view === "day") {
      return [{ year: anchorDate.year, month: anchorDate.month, day: anchorDate.day }];
    }
    if (view === "4day") {
      return Array.from({ length: 4 }, (_, i) => {
        const d = new Date(base.getTime() + i * 86400_000);
        return { year: d.getUTCFullYear(), month: d.getUTCMonth(), day: d.getUTCDate() };
      });
    }
    if (view === "week") {
      const dow = base.getUTCDay(); // 0=Sun..6=Sat
      if (calPrefs.hideWeekends) {
        const mondayOffset = dow === 0 ? -6 : 1 - dow;
        const mon = new Date(Date.UTC(anchorDate.year, anchorDate.month, anchorDate.day + mondayOffset, 12));
        return Array.from({ length: 5 }, (_, i) => {
          const d = new Date(mon.getTime() + i * 86400_000);
          return { year: d.getUTCFullYear(), month: d.getUTCMonth(), day: d.getUTCDate() };
        });
      }
      const start = new Date(Date.UTC(anchorDate.year, anchorDate.month, anchorDate.day - dow, 12));
      return Array.from({ length: 7 }, (_, i) => {
        const d = new Date(start.getTime() + i * 86400_000);
        return { year: d.getUTCFullYear(), month: d.getUTCMonth(), day: d.getUTCDate() };
      });
    }
    if (view === "agenda") {
      const days = Array.from({ length: 14 }, (_, i) => {
        const d = new Date(base.getTime() + i * 86400_000);
        return { year: d.getUTCFullYear(), month: d.getUTCMonth(), day: d.getUTCDate(), dow: d.getUTCDay() };
      });
      if (calPrefs.hideWeekends) {
        return days
          .filter((d) => d.dow !== 0 && d.dow !== 6)
          .map(({ year, month, day }) => ({ year, month, day }));
      }
      return days.map(({ year, month, day }) => ({ year, month, day }));
    }
    // Month view: 6-week (42-day) grid starting Sunday (or Monday when weekends are hidden)
    const first = new Date(Date.UTC(anchorDate.year, anchorDate.month, 1, 12));
    const lead = first.getUTCDay();
    const gridStart = new Date(Date.UTC(anchorDate.year, anchorDate.month, 1 - lead, 12));
    const full = Array.from({ length: 42 }, (_, i) => {
      const d = new Date(gridStart.getTime() + i * 86400_000);
      return { year: d.getUTCFullYear(), month: d.getUTCMonth(), day: d.getUTCDate(), dow: d.getUTCDay() };
    });
    if (calPrefs.hideWeekends) {
      return full
        .filter((d) => d.dow !== 0 && d.dow !== 6)
        .map(({ year, month, day }) => ({ year, month, day }));
    }
    return full.map(({ year, month, day }) => ({ year, month, day }));
  }, [anchorDate, view, calPrefs.hideWeekends]);

  const rangeBounds = useMemo(() => {
    const first = visibleDays[0];
    const last = visibleDays[visibleDays.length - 1];
    const startUTC = zonedWallTimeToUTC(first.year, first.month, first.day, 0, 0, primaryTZ) - 86400;
    const endUTC = zonedWallTimeToUTC(last.year, last.month, last.day, 23, 59, primaryTZ) + 86400;
    return { startUTC, endUTC };
  }, [visibleDays, primaryTZ]);

  const loadCalendarData = useCallback(async () => {
    setLoading(true);
    try {
      const [ncRes, evRes] = await Promise.all([
        apiFetch<{ native_calendars: NativeCalendarItem[] }>("/api/v1/native-calendars"),
        apiFetch<{ events: CalendarEventItem[] }>(
          `/api/v1/events?start=${rangeBounds.startUTC}&end=${rangeBounds.endUTC}`,
        ),
      ]);
      setNativeCals(ncRes.native_calendars || []);
      setEvents(evRes.events || []);
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not load calendar events.");
    } finally {
      setLoading(false);
    }
  }, [rangeBounds.startUTC, rangeBounds.endUTC, onError]);

  useEffect(() => {
    loadCalendarData();
  }, [loadCalendarData]);

  const { visibleEvents, mergedMetaByEventId } = useMemo(() => {
    const filtered = events.filter((ev) => {
      if (hiddenCalIds[ev.calendar_id]) return false;
      if (!calPrefs.showDeclinedEvents && ev.rsvp_status === "declined") return false;
      return true;
    });
    const mergedMeta = new Map<string, { colors: string[]; names: string[] }>();
    if (!calPrefs.mergeDuplicates) {
      return { visibleEvents: filtered, mergedMetaByEventId: mergedMeta };
    }
    const score = (ev: CalendarEventItem) =>
      (mainCalIds.has(ev.calendar_id) ? 4 : 0) +
      (ev.calendar_source === "native" ? 2 : 0) +
      (ev.rsvp_status === "accepted" ? 1 : 0);

    const groups = new Map<string, CalendarEventItem[]>();
    const unkeyed: CalendarEventItem[] = [];
    for (const ev of filtered) {
      const normTitle = ev.title.trim().toLowerCase();
      if (!normTitle || ev.status === "cancelled") {
        unkeyed.push(ev);
        continue;
      }
      const key = `${ev.all_day ? "a" : "t"}|${ev.start_utc}|${ev.end_utc}|${normTitle}`;
      const list = groups.get(key);
      if (list) list.push(ev);
      else groups.set(key, [ev]);
    }
    const deduped: CalendarEventItem[] = [...unkeyed];
    for (const list of groups.values()) {
      if (list.length === 1) {
        deduped.push(list[0]);
        continue;
      }
      const sorted = [...list].sort((a, b) => score(b) - score(a));
      const primary = sorted[0];
      const primaryColor = primary.calendar_color || calById.get(primary.calendar_id)?.color || "#14b8a6";
      const extraColors: string[] = [];
      const names: string[] = [];
      for (const item of sorted) {
        const nm = item.calendar_name || calById.get(item.calendar_id)?.name;
        if (nm && !names.includes(nm)) names.push(nm);
        const col = item.calendar_color || calById.get(item.calendar_id)?.color || "#14b8a6";
        if (col !== primaryColor && !extraColors.includes(col)) extraColors.push(col);
      }
      if (names.length > 1 || extraColors.length > 0) {
        mergedMeta.set(primary.id, { colors: extraColors.slice(0, 3), names });
      }
      deduped.push(primary);
    }
    deduped.sort((a, b) => a.start_utc - b.start_utc || a.end_utc - b.end_utc);
    return { visibleEvents: deduped, mergedMetaByEventId: mergedMeta };
  }, [events, hiddenCalIds, calPrefs.showDeclinedEvents, calPrefs.mergeDuplicates, mainCalIds, calById]);

  // Live "Up Next" HUD event — prioritizes Main Calendars across all accounts (never hijacked by teammate/holiday feeds).
  const upNextEvent = useMemo(() => {
    const horizon = nowSec + 24 * 3600;
    const pool = mainCalIds.size > 0
      ? events.filter((ev) => mainCalIds.has(ev.calendar_id))
      : visibleEvents;
    return (
      pool
        .filter(
          (ev) =>
            !ev.all_day &&
            ev.status !== "cancelled" &&
            ev.end_utc > nowSec &&
            ev.start_utc <= horizon &&
            ev.rsvp_status !== "declined",
        )
        .sort((a, b) => a.start_utc - b.start_utc)[0] || null
    );
  }, [events, visibleEvents, mainCalIds, nowSec]);

  // Helper to show a brief non-blocking status toast (e.g. when pressing V with no video link).
  const flashToast = useCallback((msg: string) => {
    setToastMsg(msg);
    window.setTimeout(() => setToastMsg((cur) => (cur === msg ? null : cur)), 2400);
  }, []);

  // Vimcal "V" shortcut: instantaneously join the current or next Main Calendar video meeting!
  const joinNextMeeting = useCallback(() => {
    const horizon = nowSec + 12 * 3600;
    const pool = mainCalIds.size > 0
      ? events.filter((ev) => mainCalIds.has(ev.calendar_id))
      : visibleEvents;
    const nextWithVideo = pool
      .filter(
        (ev) =>
          !ev.all_day &&
          ev.status !== "cancelled" &&
          ev.rsvp_status !== "declined" &&
          ev.end_utc > nowSec &&
          ev.start_utc <= horizon &&
          Boolean(ev.meeting_url),
      )
      .sort((a, b) => a.start_utc - b.start_utc)[0];

    if (nextWithVideo?.meeting_url) {
      window.open(nextWithVideo.meeting_url, "_blank", "noopener,noreferrer");
      flashToast(`Joining "${nextWithVideo.title}"…`);
      return;
    }
    if (upNextEvent) {
      setDraft(null);
      setInspected(upNextEvent);
      flashToast(`No video link on "${upNextEvent.title}" — opened details.`);
      return;
    }
    flashToast("No upcoming meetings on your Main Calendars.");
  }, [events, visibleEvents, mainCalIds, nowSec, upNextEvent, flashToast]);

  // Open "/" Event Search and fetch a 6-month window (-30d to +150d) so past & upcoming events are searchable immediately.
  const openSearch = useCallback(() => {
    setSearchOpen(true);
    setSearchIdx(0);
    window.setTimeout(() => searchInputRef.current?.focus(), 0);
    setSearchLoading(true);
    const start = Math.floor(Date.now() / 1000) - 30 * 86400;
    const end = Math.floor(Date.now() / 1000) + 150 * 86400;
    apiFetch<{ events: CalendarEventItem[] }>(`/api/v1/events?start=${start}&end=${end}`)
      .then((res) => setSearchPool(res.events || []))
      .catch(() => {})
      .finally(() => setSearchLoading(false));
  }, []);

  // Filtered & ranked search results: Main Calendars first, then closest upcoming/recent time.
  const searchResults = useMemo(() => {
    const byId = new Map<string, CalendarEventItem>();
    for (const ev of events) byId.set(ev.id, ev);
    for (const ev of searchPool) byId.set(ev.id, ev);

    const q = searchQuery.trim().toLowerCase();
    const list: Array<{ ev: CalendarEventItem; isMain: boolean }> = [];
    for (const ev of byId.values()) {
      if (ev.status === "cancelled") continue;
      const isMain = mainCalIds.has(ev.calendar_id);
      if (searchMainOnly && !isMain) continue;
      if (q) {
        const hay = [
          ev.title,
          ev.location || "",
          ev.description || "",
          ev.organizer_name || "",
          ev.organizer_email || "",
          ...(ev.attendees || []).map((a) => `${a.name || ""} ${a.email}`),
        ]
          .join(" ")
          .toLowerCase();
        if (!hay.includes(q)) continue;
      }
      list.push({ ev, isMain });
    }

    list.sort((a, b) => {
      // Main Calendars always rank ahead of secondary/shared calendars!
      if (a.isMain !== b.isMain) return a.isMain ? -1 : 1;
      // Upcoming events ahead of past events, closest first.
      const aFuture = a.ev.end_utc >= nowSec;
      const bFuture = b.ev.end_utc >= nowSec;
      if (aFuture !== bFuture) return aFuture ? -1 : 1;
      return aFuture ? a.ev.start_utc - b.ev.start_utc : b.ev.start_utc - a.ev.start_utc;
    });
    return list.slice(0, 30);
  }, [events, searchPool, searchQuery, searchMainOnly, mainCalIds, nowSec]);

  const deepLinkedEventRef = useRef<string | null>(null);
  useEffect(() => {
    if (typeof window === "undefined") return;
    const params = new URLSearchParams(window.location.search);
    const evId = params.get("event")?.trim();
    if (!evId || deepLinkedEventRef.current === evId) return;
    // Mark the link handled only once its fetch settles: the time zone loads
    // after first render and re-runs this effect, cancelling the first fetch.
    let cancelled = false;
    (async () => {
      try {
        const raw = await apiFetch<
          Omit<CalendarEventItem, "event_id"> & { id: string; event_id?: string }
        >(`/api/v1/events/${encodeURIComponent(evId)}`);
        if (cancelled) return;
        deepLinkedEventRef.current = evId;
        if (!raw?.id) return;
        const item: CalendarEventItem = {
          ...raw,
          event_id: raw.event_id || raw.id,
          recurring: Boolean(raw.rrule),
          attendees: raw.attendees || [],
        };
        const sp = getZonedParts(item.start_utc, primaryTZ);
        setAnchorDate({ year: sp.year, month: sp.month, day: sp.day });
        setDraft(null);
        setInspected(item);
        if (!item.all_day && scrollBodyRef.current) {
          const targetPx = ((sp.hour * 60 + sp.minute) / 60) * hourHeight;
          window.setTimeout(() => {
            scrollBodyRef.current?.scrollTo({ top: Math.max(0, targetPx - 120), behavior: "smooth" });
          }, 60);
        }
        const nextParams = new URLSearchParams(window.location.search);
        nextParams.delete("event");
        const qs = nextParams.toString();
        window.history.replaceState(null, "", qs ? `${window.location.pathname}?${qs}` : window.location.pathname);
      } catch {
        // Event not found or inaccessible; keep calendar open normally.
        if (!cancelled) deepLinkedEventRef.current = evId;
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [apiFetch, primaryTZ, hourHeight]);

  function jumpToEvent(ev: CalendarEventItem) {
    const sp = getZonedParts(ev.start_utc, primaryTZ);
    setAnchorDate({ year: sp.year, month: sp.month, day: sp.day });
    setSearchOpen(false);
    setDraft(null);
    setInspected(ev);
    if (!ev.all_day && scrollBodyRef.current) {
      const targetPx = ((sp.hour * 60 + sp.minute) / 60) * hourHeight;
      window.setTimeout(() => {
        scrollBodyRef.current?.scrollTo({ top: Math.max(0, targetPx - 120), behavior: "smooth" });
      }, 40);
    }
  }

  async function toggleMainCalendar(cal: UnifiedCalendarMeta) {
    if (togglingMainId) return;
    setTogglingMainId(cal.id);
    onError(null);
    const nextVal = !cal.isMain;
    try {
      if (cal.source === "native") {
        await apiFetch(`/api/v1/native-calendars/${cal.id}`, {
          method: "PATCH",
          body: JSON.stringify({ check_conflicts: nextVal }),
        });
      } else {
        await apiFetch(`/api/v1/calendars/${cal.id}`, {
          method: "PATCH",
          body: JSON.stringify({ check_conflicts: nextVal }),
        });
      }
      await Promise.all([loadCalendarData(), onRefreshWorkspace()]);
      flashToast(nextVal ? `Starred "${cal.name}" as Main Calendar` : `Removed "${cal.name}" from Main Calendars`);
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not update Main Calendar setting.");
    } finally {
      setTogglingMainId(null);
    }
  }

  // Mini-month 42-day grid + set of YMD dates with Main Calendar events (for subtle dot indicators)
  const miniMonthDays = useMemo(() => {
    const first = new Date(Date.UTC(miniMonth.year, miniMonth.month, 1, 12));
    const lead = first.getUTCDay();
    const start = new Date(Date.UTC(miniMonth.year, miniMonth.month, 1 - lead, 12));
    return Array.from({ length: 42 }, (_, i) => {
      const d = new Date(start.getTime() + i * 86400_000);
      return { year: d.getUTCFullYear(), month: d.getUTCMonth(), day: d.getUTCDate() };
    });
  }, [miniMonth]);

  const busyDayYMDs = useMemo(() => {
    const set = new Set<string>();
    const pool = mainCalIds.size > 0
      ? events.filter((ev) => mainCalIds.has(ev.calendar_id))
      : visibleEvents;
    for (const ev of pool) {
      if (ev.status === "cancelled" || ev.rsvp_status === "declined") continue;
      const p = getZonedParts(ev.start_utc, primaryTZ);
      set.add(formatDayYMD(p.year, p.month, p.day));
    }
    return set;
  }, [events, visibleEvents, mainCalIds, primaryTZ]);

  const activeVisibleYMDSet = useMemo(
    () => new Set(visibleDays.map((d) => formatDayYMD(d.year, d.month, d.day))),
    [visibleDays],
  );

  const todayParts = useMemo(() => getZonedParts(nowSec, primaryTZ), [nowSec, primaryTZ]);
  const todayYMD = formatDayYMD(todayParts.year, todayParts.month, todayParts.day);

  // Every address that is "you": the VisiCal account plus each connected calendar account.
  const selfEmails = useMemo(() => {
    const s = new Set<string>();
    if (account.email) s.add(account.email.toLowerCase());
    for (const c of connections) if (c.provider_email) s.add(c.provider_email.toLowerCase());
    return s;
  }, [account.email, connections]);

  // Recent contacts extracted from loaded events for attendee autocomplete & "with Alex" NLP resolution.
  const knownContacts = useMemo<NLPContact[]>(() => {
    const byEmail = new Map<string, NLPContact>();
    const selfEmail = (account.email || "").toLowerCase();
    for (const ev of events) {
      if (ev.organizer_email) {
        const key = ev.organizer_email.toLowerCase();
        if (key !== selfEmail && !byEmail.has(key)) {
          byEmail.set(key, { name: ev.organizer_name || undefined, email: key });
        }
      }
      for (const a of ev.attendees || []) {
        if (!a.email) continue;
        const key = a.email.toLowerCase();
        if (key === selfEmail) continue;
        const existing = byEmail.get(key);
        if (!existing || (!existing.name && a.name)) {
          byEmail.set(key, { name: a.name || existing?.name, email: key });
        }
      }
    }
    return Array.from(byEmail.values());
  }, [events, account.email]);

  const stepPeriod = useCallback(
    (delta: number) => {
      setAnchorDate((cur) => {
        if (view === "day") {
          const d = new Date(Date.UTC(cur.year, cur.month, cur.day + delta, 12));
          return { year: d.getUTCFullYear(), month: d.getUTCMonth(), day: d.getUTCDate() };
        }
        if (view === "4day") {
          const d = new Date(Date.UTC(cur.year, cur.month, cur.day + delta * 4, 12));
          return { year: d.getUTCFullYear(), month: d.getUTCMonth(), day: d.getUTCDate() };
        }
        if (view === "week") {
          const d = new Date(Date.UTC(cur.year, cur.month, cur.day + delta * 7, 12));
          return { year: d.getUTCFullYear(), month: d.getUTCMonth(), day: d.getUTCDate() };
        }
        if (view === "agenda") {
          const d = new Date(Date.UTC(cur.year, cur.month, cur.day + delta * 14, 12));
          return { year: d.getUTCFullYear(), month: d.getUTCMonth(), day: d.getUTCDate() };
        }
        const d = new Date(Date.UTC(cur.year, cur.month + delta, 1, 12));
        return { year: d.getUTCFullYear(), month: d.getUTCMonth(), day: d.getUTCDate() };
      });
    },
    [view],
  );

  const jumpToday = useCallback(() => {
    const p = getZonedParts(Math.floor(Date.now() / 1000), primaryTZ);
    setAnchorDate({ year: p.year, month: p.month, day: p.day });
  }, [primaryTZ]);

  const openQuickCreate = useCallback(() => {
    const nowP = getZonedParts(Math.floor(Date.now() / 1000), primaryTZ);
    const startMin = nowP.minute < 30 ? nowP.hour * 60 + 30 : Math.min(23 * 60, (nowP.hour + 1) * 60);
    const endMin = Math.min(23 * 60 + 45, startMin + effectiveDefaultMin);
    const baseYMD = formatDayYMD(nowP.year, nowP.month, nowP.day);
    setInspected(null);
    setAttendeeInput("");
    setDraft({
      mode: "create",
      nlpText: "",
      ignoredTokenIds: [],
      tokens: [],
      baseDateYMD: baseYMD,
      baseStartMin: startMin,
      baseEndMin: endMin,
      locked: {},
      title: "",
      calendarId: nativeCals[0]?.id || allCalendars[0]?.id || "",
      dateStr: baseYMD,
      startTime: minToHHMM(startMin),
      endTime: minToHHMM(endMin),
      allDay: false,
      timezone: primaryTZ,
      location: "",
      conferencing: "",
      meetingUrl: "",
      attendees: [],
      description: "",
      rrule: "",
      busy: "busy",
    });
    window.setTimeout(() => nlpInputRef.current?.focus(), 0);
  }, [primaryTZ, nativeCals, allCalendars, effectiveDefaultMin]);

  function openDraftForRange(dayIdx: number, startMin: number, endMin: number) {
    const day = visibleDays[dayIdx] || visibleDays[0];
    const baseYMD = formatDayYMD(day.year, day.month, day.day);
    const clampedEnd = Math.max(startMin + 15, endMin);
    setInspected(null);
    setAttendeeInput("");
    setDraft({
      mode: "create",
      nlpText: "",
      ignoredTokenIds: [],
      tokens: [],
      baseDateYMD: baseYMD,
      baseStartMin: startMin,
      baseEndMin: clampedEnd,
      locked: {},
      title: "",
      calendarId: nativeCals[0]?.id || allCalendars[0]?.id || "",
      dateStr: baseYMD,
      startTime: minToHHMM(startMin),
      endTime: minToHHMM(clampedEnd),
      allDay: false,
      timezone: primaryTZ,
      location: "",
      conferencing: "",
      meetingUrl: "",
      attendees: [],
      description: "",
      rrule: "",
      busy: "busy",
    });
    window.setTimeout(() => nlpInputRef.current?.focus(), 0);
  }

  const openEditDraft = useCallback(
    (ev: CalendarEventItem, focusNLP = false) => {
      const sp = getZonedParts(ev.start_utc, primaryTZ);
      const ep = getZonedParts(ev.end_utc, primaryTZ);
      const baseYMD = formatDayYMD(sp.year, sp.month, sp.day);
      const sMin = sp.hour * 60 + sp.minute;
      const eMin = ep.hour * 60 + ep.minute;
      let conf: DraftInspectorState["conferencing"] = "";
      if (ev.meeting_url) {
        if (ev.meeting_url.includes("meet.google.com")) conf = "google_meet";
        else if (ev.meeting_url.includes("zoom.us")) conf = "zoom";
        else if (ev.meeting_url.includes("teams.microsoft.com")) conf = "teams";
        else conf = "custom";
      }
      setInspected(null);
      setAttendeeInput("");
      setDraft({
        mode: "edit",
        eventId: ev.event_id,
        nlpText: "",
        ignoredTokenIds: [],
        tokens: [],
        baseDateYMD: baseYMD,
        baseStartMin: sMin,
        baseEndMin: Math.max(sMin + 15, eMin),
        locked: focusNLP ? { title: true, location: true, attendees: true, conferencing: true } : {},
        title: ev.title,
        calendarId: ev.calendar_id,
        dateStr: baseYMD,
        startTime: minToHHMM(sMin),
        endTime: minToHHMM(Math.max(sMin + 15, eMin)),
        allDay: ev.all_day,
        timezone: ev.timezone || primaryTZ,
        location: ev.location || "",
        conferencing: conf,
        meetingUrl: ev.meeting_url || "",
        attendees: (ev.attendees || []).map((a) => ({ name: a.name || undefined, email: a.email })),
        description: ev.description || "",
        rrule: ev.rrule || "",
        busy: ev.busy === "free" ? "free" : "busy",
      });
      if (focusNLP) {
        window.setTimeout(() => nlpInputRef.current?.focus(), 0);
      }
    },
    [primaryTZ],
  );

  // Apply Vimcal live NLP parsing to the open draft + auto-pan calendar grid to match ghost block!
  const applyNLPToDraft = useCallback(
    (rawText: string, ignoredIds: string[]) => {
      let jumpTo: { year: number; month: number; day: number } | null = null;
      let scrollToMin: number | null = null;

      setDraft((cur) => {
        if (!cur) return null;
        if (!rawText.trim()) {
          return {
            ...cur,
            nlpText: rawText,
            ignoredTokenIds: ignoredIds,
            tokens: [],
            title: cur.locked.title ? cur.title : "",
            dateStr: cur.locked.date ? cur.dateStr : cur.baseDateYMD,
            startTime: cur.locked.time ? cur.startTime : minToHHMM(cur.baseStartMin),
            endTime: cur.locked.time ? cur.endTime : minToHHMM(cur.baseEndMin),
            allDay: cur.locked.allDay ? cur.allDay : false,
            rrule: cur.locked.rrule ? cur.rrule : "",
            timezone: cur.locked.timezone ? cur.timezone : primaryTZ,
            location: cur.locked.location ? cur.location : "",
            conferencing: cur.locked.conferencing ? cur.conferencing : "",
            attendees: cur.locked.attendees ? cur.attendees : [],
          };
        }

        const parsed = parseQuickEventInput(rawText, primaryTZ, {
          baseDateYMD: cur.baseDateYMD,
          baseStartMin: cur.baseStartMin,
          baseEndMin: cur.baseEndMin,
          ignoredTokenIds: new Set(ignoredIds),
          knownContacts,
        });

        let nextDateStr = cur.dateStr;
        let nextStartTime = cur.startTime;
        let nextEndTime = cur.endTime;

        if (parsed.allDay) {
          const d = new Date(parsed.startUTC * 1000);
          const ymd = formatDayYMD(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate());
          if (!cur.locked.date) {
            nextDateStr = ymd;
            if (parsed.hasDate) {
              jumpTo = { year: d.getUTCFullYear(), month: d.getUTCMonth(), day: d.getUTCDate() };
            }
          }
        } else {
          const sp = getZonedParts(parsed.startUTC, primaryTZ);
          const ep = getZonedParts(parsed.endUTC, primaryTZ);
          const ymd = formatDayYMD(sp.year, sp.month, sp.day);
          const sMin = sp.hour * 60 + sp.minute;
          const eMin =
            ep.year === sp.year && ep.month === sp.month && ep.day === sp.day
              ? Math.max(sMin + 15, ep.hour * 60 + ep.minute)
              : 23 * 60 + 45;
          if (!cur.locked.date) {
            nextDateStr = ymd;
            if (parsed.hasDate || parsed.timezone !== primaryTZ) {
              jumpTo = { year: sp.year, month: sp.month, day: sp.day };
            }
          }
          if (!cur.locked.time) {
            nextStartTime = minToHHMM(sMin);
            nextEndTime = minToHHMM(eMin);
            if (parsed.hasTime) scrollToMin = sMin;
          }
        }

        return {
          ...cur,
          nlpText: rawText,
          ignoredTokenIds: ignoredIds,
          tokens: parsed.tokens,
          title: cur.locked.title ? cur.title : parsed.title,
          dateStr: nextDateStr,
          startTime: nextStartTime,
          endTime: nextEndTime,
          allDay: cur.locked.allDay ? cur.allDay : parsed.allDay,
          rrule: cur.locked.rrule ? cur.rrule : parsed.rrule,
          timezone: cur.locked.timezone ? cur.timezone : parsed.timezone,
          location: cur.locked.location ? cur.location : parsed.location,
          conferencing: cur.locked.conferencing
            ? cur.conferencing
            : parsed.conferencing || (cur.meetingUrl ? "custom" : ""),
          attendees: cur.locked.attendees ? cur.attendees : parsed.attendees,
        };
      });

      if (jumpTo) {
        const target = jumpTo as { year: number; month: number; day: number };
        const targetYMD = formatDayYMD(target.year, target.month, target.day);
        const alreadyVisible = visibleDays.some((d) => formatDayYMD(d.year, d.month, d.day) === targetYMD);
        if (!alreadyVisible) {
          setAnchorDate(target);
        }
      }
      if (scrollToMin !== null && scrollBodyRef.current) {
        const targetPx = (scrollToMin / 60) * hourHeight;
        const sc = scrollBodyRef.current;
        if (targetPx < sc.scrollTop + 40 || targetPx > sc.scrollTop + sc.clientHeight - 100) {
          sc.scrollTo({ top: Math.max(0, targetPx - 120), behavior: "smooth" });
        }
      }
    },
    [primaryTZ, knownContacts, visibleDays],
  );

  function dismissNLPToken(tokenId: string) {
    if (!draft) return;
    if (draft.ignoredTokenIds.includes(tokenId)) return;
    const nextIgnored = [...draft.ignoredTokenIds, tokenId];
    applyNLPToDraft(draft.nlpText, nextIgnored);
    nlpInputRef.current?.focus();
  }

  function addDraftAttendee(rawEmail: string, name?: string) {
    const cleaned = rawEmail.trim().toLowerCase();
    if (!cleaned || !cleaned.includes("@")) return;
    setDraft((cur) => {
      if (!cur) return null;
      if (cur.attendees.some((a) => a.email.toLowerCase() === cleaned)) return cur;
      const known = knownContacts.find((c) => c.email.toLowerCase() === cleaned);
      return {
        ...cur,
        locked: { ...cur.locked, attendees: true },
        attendees: [...cur.attendees, { name: name || known?.name, email: cleaned }],
      };
    });
    setAttendeeInput("");
  }

  function removeDraftAttendee(email: string) {
    setDraft((cur) => {
      if (!cur) return null;
      return {
        ...cur,
        locked: { ...cur.locked, attendees: true },
        attendees: cur.attendees.filter((a) => a.email.toLowerCase() !== email.toLowerCase()),
      };
    });
  }

  // Live computed UTC bounds & conflicts for the draft ghost block on the grid
  const draftPreview = useMemo(() => {
    if (!draft || !draft.dateStr) return null;
    const parts = draft.dateStr.split("-").map(Number);
    if (parts.length !== 3 || parts.some(Number.isNaN)) return null;
    const [y, m, d] = parts;
    if (draft.allDay) {
      const startUTC = Date.UTC(y, m - 1, d, 0, 0, 0) / 1000;
      const endUTC = Date.UTC(y, m - 1, d + 1, 0, 0, 0) / 1000;
      return { startUTC, endUTC, startMin: 0, endMin: 1440, conflicts: [] as CalendarEventItem[] };
    }
    const startMin = hhmmToMin(draft.startTime);
    const endMin = Math.max(startMin + 15, hhmmToMin(draft.endTime));
    const startUTC = zonedWallTimeToUTC(y, m - 1, d, Math.floor(startMin / 60), startMin % 60, primaryTZ);
    const endUTC = zonedWallTimeToUTC(y, m - 1, d, Math.floor(endMin / 60), endMin % 60, primaryTZ);
    const conflicts = visibleEvents.filter(
      (ev) =>
        !ev.all_day &&
        ev.event_id !== draft.eventId &&
        ev.status !== "cancelled" &&
        ev.busy !== "free" &&
        ev.rsvp_status !== "declined" &&
        (mainCalIds.size === 0 || mainCalIds.has(ev.calendar_id)) &&
        ev.start_utc < endUTC &&
        ev.end_utc > startUTC,
    );
    return { startUTC, endUTC, startMin, endMin, conflicts };
  }, [draft, primaryTZ, visibleEvents, mainCalIds]);

  // Time Travel ("Z") helpers & filtered IANA zone list
  const allTravelZones = useMemo(() => getAllTravelZones(), []);
  const filteredTravelZones = useMemo(() => {
    const q = travelQuery.trim().toLowerCase();
    if (!q) return allTravelZones.slice(0, 18);
    return allTravelZones.filter((z) => z.searchText.includes(q)).slice(0, 24);
  }, [allTravelZones, travelQuery]);

  const openTimeTravel = useCallback(() => {
    setCmdOpen(false);
    setSearchOpen(false);
    setShortcutsOpen(false);
    setTravelQuery("");
    setTravelIdx(0);
    setTravelOpen(true);
    window.setTimeout(() => travelInputRef.current?.focus(), 0);
  }, []);

  const selectTravelTZ = useCallback(
    (tz: string | null) => {
      setTravelOpen(false);
      if (!tz || tz === homeTZ) {
        setTravelTZ(null);
        flashToast(`Returned to home timezone (${shortTZLabel(homeTZ)})`);
        return;
      }
      setTravelTZ(tz);
      setLastTravelTZ(tz);
      try {
        localStorage.setItem("visical-last-travel-tz", tz);
      } catch {}
      flashToast(`Viewing Local Time: ${tz} (${shortTZLabel(tz)})`);
    },
    [homeTZ, flashToast],
  );

  const toggleTravelHome = useCallback(() => {
    if (travelTZ) {
      setTravelTZ(null);
      flashToast(`Switched back to home (${shortTZLabel(homeTZ)})`);
    } else if (lastTravelTZ && lastTravelTZ !== homeTZ) {
      setTravelTZ(lastTravelTZ);
      flashToast(`Viewing Local Time: ${lastTravelTZ} (${shortTZLabel(lastTravelTZ)})`);
    } else {
      openTimeTravel();
    }
  }, [travelTZ, lastTravelTZ, homeTZ, flashToast, openTimeTravel]);

  const toggleFocusMode = useCallback(() => {
    const entering = !sidebarCollapsed || showRail;
    if (entering) {
      onSetSidebarCollapsed?.(true);
      setShowRail(false);
      flashToast("Focus Mode ON (press 0 to exit)");
    } else {
      onSetSidebarCollapsed?.(false);
      setShowRail(true);
      flashToast("Focus Mode OFF");
    }
  }, [sidebarCollapsed, showRail, onSetSidebarCollapsed, flashToast]);

  const openShortcutsDrawer = useCallback(() => {
    setCmdOpen(false);
    setSearchOpen(false);
    setTravelOpen(false);
    setTemplateOpen(false);
    setShortcutsQuery("");
    setShortcutsOpen((v) => {
      const next = !v;
      if (next) window.setTimeout(() => shortcutsInputRef.current?.focus(), 0);
      return next;
    });
  }, []);

  // Event Templates list = user-saved templates + existing VisiCal Event Types
  const eventTypeTemplates = useMemo(
    () => eventTypes.map(eventTypeToTemplate),
    [eventTypes],
  );

  const filteredTemplates = useMemo(() => {
    const q = templateQuery.trim().toLowerCase();
    const all = [...savedTemplates, ...eventTypeTemplates];
    if (!q) return all;
    return all.filter((t) =>
      `${t.name} ${t.title} ${t.location || ""} ${t.description || ""}`.toLowerCase().includes(q),
    );
  }, [savedTemplates, eventTypeTemplates, templateQuery]);

  const openTemplatePicker = useCallback(() => {
    setCmdOpen(false);
    setSearchOpen(false);
    setTravelOpen(false);
    setShortcutsOpen(false);
    setTemplateMode("pick");
    setTemplateQuery("");
    setTemplateIdx(0);
    setTemplateOpen(true);
    window.setTimeout(() => templateInputRef.current?.focus(), 0);
  }, []);

  const openTemplateCreator = useCallback((prefill?: Partial<EventTemplate>) => {
    setCmdOpen(false);
    setSearchOpen(false);
    setTravelOpen(false);
    setShortcutsOpen(false);
    setTplDraft({
      id: prefill?.fromEventType ? undefined : prefill?.id,
      name: prefill?.name || prefill?.title || "",
      title: prefill?.title || prefill?.name || "",
      durationMin: prefill?.durationMin || 30,
      location: prefill?.location || "",
      conferencing: prefill?.conferencing || "",
      meetingUrl: prefill?.meetingUrl || "",
      attendeesText: (prefill?.attendees || []).map((a) => a.email).join(", "),
      description: prefill?.description || "",
      rrule: prefill?.rrule || "",
      busy: prefill?.busy === "free" ? "free" : "busy",
      allDay: Boolean(prefill?.allDay),
    });
    setTemplateMode("edit");
    setTemplateOpen(true);
  }, []);

  const saveTemplateForm = (e: React.FormEvent) => {
    e.preventDefault();
    const attendees = tplDraft.attendeesText
      .split(/[,\s]+/)
      .map((s) => s.trim().toLowerCase())
      .filter((s) => s.includes("@"))
      .map((email) => {
        const known = knownContacts.find((c) => c.email.toLowerCase() === email);
        return { name: known?.name, email };
      });
    const next = saveEventTemplate(savedTemplates, {
      id: tplDraft.id,
      name: tplDraft.name || tplDraft.title || "Untitled template",
      title: tplDraft.title || tplDraft.name || "New event",
      durationMin: tplDraft.durationMin,
      location: tplDraft.location,
      conferencing: tplDraft.conferencing,
      meetingUrl: tplDraft.meetingUrl,
      attendees,
      description: tplDraft.description,
      rrule: tplDraft.rrule,
      busy: tplDraft.busy,
      allDay: tplDraft.allDay,
    });
    setSavedTemplates(next);
    setTemplateMode("pick");
    setTemplateQuery("");
    setTemplateIdx(0);
    flashToast(`Saved template "${tplDraft.name || tplDraft.title}"`);
  };

  // Non-destructive template application:
  // - If no draft is open, opens composer with template defaults (keeping date/time unlocked for NLP typing!)
  // - If a draft IS open, only populates fields the user hasn't modified yet!
  const applyTemplateToDraft = useCallback(
    (tpl: EventTemplate) => {
      setTemplateOpen(false);
      setInspected(null);

      setDraft((cur) => {
        if (!cur) {
          const nowP = getZonedParts(Math.floor(Date.now() / 1000), primaryTZ);
          const startMin = nowP.minute < 30 ? nowP.hour * 60 + 30 : Math.min(23 * 60, (nowP.hour + 1) * 60);
          const endMin = Math.min(23 * 60 + 45, startMin + (tpl.durationMin || 30));
          const baseYMD = formatDayYMD(nowP.year, nowP.month, nowP.day);
          const locked: DraftInspectorState["locked"] = {};
          if (tpl.title) locked.title = true;
          if (tpl.location) locked.location = true;
          if (tpl.conferencing) locked.conferencing = true;
          if (tpl.attendees && tpl.attendees.length > 0) locked.attendees = true;
          if (tpl.rrule) locked.rrule = true;
          if (tpl.allDay) locked.allDay = true;
          return {
            mode: "create",
            nlpText: "",
            ignoredTokenIds: [],
            tokens: [],
            baseDateYMD: baseYMD,
            baseStartMin: startMin,
            baseEndMin: endMin,
            locked,
            title: tpl.title,
            calendarId: tpl.calendarId || nativeCals[0]?.id || allCalendars[0]?.id || "",
            dateStr: baseYMD,
            startTime: minToHHMM(startMin),
            endTime: minToHHMM(endMin),
            allDay: Boolean(tpl.allDay),
            timezone: primaryTZ,
            location: tpl.location || "",
            conferencing: tpl.conferencing || "",
            meetingUrl: tpl.meetingUrl || "",
            attendees: tpl.attendees ? [...tpl.attendees] : [],
            description: tpl.description || "",
            rrule: tpl.rrule || "",
            busy: tpl.busy === "free" ? "free" : "busy",
          };
        }

        // Draft already open: only fill unmodified / empty fields!
        const nextLocked = { ...cur.locked };
        const nextTitle = !cur.locked.title && !cur.title.trim() ? tpl.title : cur.title;
        if (!cur.locked.title && !cur.title.trim() && tpl.title) nextLocked.title = true;

        let nextEndTime = cur.endTime;
        let nextBaseEndMin = cur.baseEndMin;
        if (!cur.locked.time) {
          const sMin = hhmmToMin(cur.startTime);
          const newEnd = Math.min(23 * 60 + 45, sMin + (tpl.durationMin || 30));
          nextEndTime = minToHHMM(newEnd);
          nextBaseEndMin = newEnd;
        }

        const nextLocation = !cur.locked.location && !cur.location.trim() ? tpl.location || "" : cur.location;
        if (!cur.locked.location && !cur.location.trim() && tpl.location) nextLocked.location = true;

        const nextConf = !cur.locked.conferencing && !cur.conferencing ? tpl.conferencing || "" : cur.conferencing;
        if (!cur.locked.conferencing && !cur.conferencing && tpl.conferencing) nextLocked.conferencing = true;

        const nextMeetingUrl = !cur.meetingUrl.trim() ? tpl.meetingUrl || "" : cur.meetingUrl;
        const nextDesc = !cur.description.trim() ? tpl.description || "" : cur.description;
        const nextRRule = !cur.locked.rrule && !cur.rrule ? tpl.rrule || "" : cur.rrule;
        const nextAllDay = !cur.locked.allDay && !cur.allDay ? Boolean(tpl.allDay) : cur.allDay;
        const nextBusy = cur.busy === "busy" && tpl.busy === "free" ? "free" : cur.busy;

        // Merge template attendees without overwriting existing ones.
        const mergedAttendees = [...cur.attendees];
        for (const a of tpl.attendees || []) {
          if (!mergedAttendees.some((x) => x.email.toLowerCase() === a.email.toLowerCase())) {
            mergedAttendees.push(a);
          }
        }
        if ((tpl.attendees || []).length > 0 && mergedAttendees.length > 0) {
          nextLocked.attendees = true;
        }

        return {
          ...cur,
          baseEndMin: nextBaseEndMin,
          locked: nextLocked,
          title: nextTitle,
          endTime: nextEndTime,
          allDay: nextAllDay,
          location: nextLocation,
          conferencing: nextConf,
          meetingUrl: nextMeetingUrl,
          attendees: mergedAttendees,
          description: nextDesc,
          rrule: nextRRule,
          busy: nextBusy,
        };
      });

      flashToast(`Applied template "${tpl.name}"`);
      window.setTimeout(() => nlpInputRef.current?.focus(), 0);
    },
    [primaryTZ, nativeCals, allCalendars, flashToast],
  );

  const copyEventVideo = useCallback(
    (target: CalendarEventItem | null) => {
      const ev = target || upNextEvent;
      if (!ev?.meeting_url) {
        flashToast("No video conferencing link on this event.");
        return;
      }
      navigator.clipboard?.writeText(ev.meeting_url).catch(() => {});
      flashToast(`Copied video link for "${ev.title}"`);
    },
    [upNextEvent, flashToast],
  );

  const copyEventLocation = useCallback(
    (target: CalendarEventItem | null) => {
      const ev = target || upNextEvent;
      if (!ev?.location) {
        flashToast("No location set on this event.");
        return;
      }
      navigator.clipboard?.writeText(ev.location).catch(() => {});
      flashToast(`Copied location: ${ev.location}`);
    },
    [upNextEvent, flashToast],
  );

  const openEventLocation = useCallback(
    (target: CalendarEventItem | null) => {
      const ev = target || upNextEvent;
      if (!ev?.location) {
        flashToast("No location set on this event.");
        return;
      }
      const loc = ev.location.trim();
      const url = /^https?:\/\//i.test(loc)
        ? loc
        : `https://www.google.com/maps/search/?api=1&query=${encodeURIComponent(loc)}`;
      window.open(url, "_blank", "noopener,noreferrer");
      flashToast(`Opened location: ${loc}`);
    },
    [upNextEvent, flashToast],
  );

  const emailEventGuests = useCallback(
    (target: CalendarEventItem | null) => {
      const ev = target || upNextEvent;
      const emails = (ev?.attendees || [])
        .map((a) => a.email)
        .filter((em) => em && em.toLowerCase() !== (account.email || "").toLowerCase());
      if (!ev || emails.length === 0) {
        flashToast("No other attendees to email on this event.");
        return;
      }
      const subject = encodeURIComponent(ev.title);
      window.location.href = `mailto:${emails.join(",")}?subject=${subject}`;
    },
    [upNextEvent, account.email, flashToast],
  );

  const stepNeighborEvent = useCallback(
    (dir: -1 | 1) => {
      if (!inspected) return;
      const sorted = [...visibleEvents]
        .filter((e) => e.status !== "cancelled")
        .sort((a, b) => a.start_utc - b.start_utc || a.end_utc - b.end_utc);
      const idx = sorted.findIndex((e) => e.id === inspected.id);
      if (idx === -1) return;
      const next = sorted[idx + dir];
      if (!next) return;
      setInspected(next);
      const sp = getZonedParts(next.start_utc, primaryTZ);
      const ymd = formatDayYMD(sp.year, sp.month, sp.day);
      if (!activeVisibleYMDSet.has(ymd)) {
        setAnchorDate({ year: sp.year, month: sp.month, day: sp.day });
      }
    },
    [inspected, visibleEvents, primaryTZ, activeVisibleYMDSet],
  );

  const armChord = useCallback((chord: "g" | "y") => {
    setPendingChord(chord);
    if (chordTimerRef.current) window.clearTimeout(chordTimerRef.current);
    chordTimerRef.current = window.setTimeout(() => {
      setPendingChord(null);
      chordTimerRef.current = null;
    }, 900);
  }, []);

  const clearChord = useCallback(() => {
    if (chordTimerRef.current) {
      window.clearTimeout(chordTimerRef.current);
      chordTimerRef.current = null;
    }
    setPendingChord(null);
  }, []);

  // Full Vimcal keyboard shortcut & 2-key chord handler
  useEffect(() => {
    if (!shortcutsEnabled) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        clearChord();
        setSearchOpen(false);
        setTravelOpen(false);
        setShortcutsOpen(false);
        setTemplateOpen(false);
        setCmdOpen((o) => {
          const next = !o;
          if (next) {
            setCmdQuery("");
            window.setTimeout(() => cmdInputRef.current?.focus(), 0);
          }
          return next;
        });
        return;
      }
      if ((e.metaKey || e.ctrlKey) && e.key === ";") {
        e.preventDefault();
        clearChord();
        if (templateOpen) {
          setTemplateOpen(false);
        } else {
          openTemplatePicker();
        }
        return;
      }
      if (e.key === "Escape") {
        clearChord();
        setCmdOpen(false);
        setSearchOpen(false);
        setTravelOpen(false);
        setShortcutsOpen(false);
        setTemplateOpen(false);
        setInspected(null);
        setDraft(null);
        setTzMenuOpen(false);
        return;
      }
      if (isTypingTarget(e.target)) return;
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      if (cmdOpen || searchOpen || travelOpen || shortcutsOpen || templateOpen) return;

      const lower = e.key.toLowerCase();

      // Handle second key of a 2-key chord ("G" -> Y/M/N/E, "Y" -> V/L)
      if (pendingChord) {
        e.preventDefault();
        const chord = pendingChord;
        clearChord();
        const target = inspected || upNextEvent;
        if (chord === "g") {
          if (lower === "y" && target) {
            void handleRSVP(target, "accepted");
            flashToast(`RSVP: Yes (${target.title})`);
          } else if (lower === "m" && target) {
            void handleRSVP(target, "tentative");
            flashToast(`RSVP: Maybe (${target.title})`);
          } else if (lower === "n" && target) {
            void handleRSVP(target, "declined");
            flashToast(`RSVP: Declined (${target.title})`);
          } else if (lower === "e") {
            emailEventGuests(target);
          }
        } else if (chord === "y") {
          if (lower === "v") copyEventVideo(target);
          else if (lower === "l") copyEventLocation(target);
        }
        return;
      }

      // Shift+Y -> Open Booking Links (Event Types)
      if (e.shiftKey && lower === "y") {
        e.preventDefault();
        onSwitchTab("event-types");
        return;
      }

      // "?" -> Searchable Keyboard Shortcuts Drawer
      if (e.key === "?") {
        e.preventDefault();
        openShortcutsDrawer();
        return;
      }

      if (e.key === "/") {
        e.preventDefault();
        openSearch();
        return;
      }

      if (e.key === "'") {
        e.preventDefault();
        toggleTravelHome();
        return;
      }

      if (e.key === "]") {
        e.preventDefault();
        setShowRail((v) => !v);
        return;
      }

      if (e.key === "0") {
        e.preventDefault();
        toggleFocusMode();
        return;
      }

      if (e.key === "4") {
        e.preventDefault();
        setView("4day");
        return;
      }

      if (e.key === "7") {
        e.preventDefault();
        setView("week");
        return;
      }

      if ((e.key === "Delete" || e.key === "Backspace") && inspected) {
        e.preventDefault();
        void handleDelete(inspected, inspected.recurring && inspected.calendar_source === "native" ? true : false);
        flashToast(`Deleted "${inspected.title}"`);
        return;
      }

      // Neighboring event navigation when an event is inspected
      if (inspected && (e.key === "ArrowUp" || e.key === "ArrowLeft")) {
        e.preventDefault();
        stepNeighborEvent(-1);
        return;
      }
      if (inspected && (e.key === "ArrowDown" || e.key === "ArrowRight")) {
        e.preventDefault();
        stepNeighborEvent(1);
        return;
      }

      switch (lower) {
        case "g":
          e.preventDefault();
          armChord("g");
          break;
        case "y":
          e.preventDefault();
          armChord("y");
          break;
        case "c":
          e.preventDefault();
          openQuickCreate();
          break;
        case "z":
          e.preventDefault();
          openTimeTravel();
          break;
        case "n":
          e.preventDefault();
          if (upNextEvent) {
            jumpToEvent(upNextEvent);
          } else {
            flashToast("No upcoming events on your Main Calendars.");
          }
          break;
        case "v":
          e.preventDefault();
          if (inspected?.meeting_url) {
            window.open(inspected.meeting_url, "_blank", "noopener,noreferrer");
            flashToast(`Joining "${inspected.title}"…`);
          } else {
            joinNextMeeting();
          }
          break;
        case "l":
          e.preventDefault();
          openEventLocation(inspected);
          break;
        case "e":
          if (inspected) {
            e.preventDefault();
            openEditDraft(inspected, false);
          }
          break;
        case "r":
          if (inspected) {
            e.preventDefault();
            openEditDraft(inspected, true);
          }
          break;
        case "t":
          e.preventDefault();
          jumpToday();
          break;
        case "j":
        case "i":
        case "arrowright":
          e.preventDefault();
          stepPeriod(1);
          break;
        case "k":
        case "u":
        case "arrowleft":
          e.preventDefault();
          stepPeriod(-1);
          break;
        case "d":
          e.preventDefault();
          setView("day");
          break;
        case "w":
          e.preventDefault();
          setView("week");
          break;
        case "m":
          e.preventDefault();
          setView("month");
          break;
        case "s":
        case "a":
          e.preventDefault();
          setSlotsMode((v) => !v);
          setShowRail(true);
          break;
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [
    shortcutsEnabled,
    cmdOpen,
    searchOpen,
    travelOpen,
    shortcutsOpen,
    templateOpen,
    pendingChord,
    inspected,
    upNextEvent,
    armChord,
    clearChord,
    openQuickCreate,
    openTimeTravel,
    openShortcutsDrawer,
    openTemplatePicker,
    toggleTravelHome,
    toggleFocusMode,
    joinNextMeeting,
    openSearch,
    openEditDraft,
    openEventLocation,
    copyEventVideo,
    copyEventLocation,
    emailEventGuests,
    stepNeighborEvent,
    jumpToday,
    stepPeriod,
    onSwitchTab,
    flashToast,
  ]);

  // Global pointer tracking for drag-to-create, drag-to-move, drag-to-resize
  useEffect(() => {
    if (!drag) return;
    const onMove = (e: PointerEvent) => {
      const container = gridColsRef.current;
      if (!container) return;
      const rect = container.getBoundingClientRect();
      const relY = e.clientY - rect.top;
      const minAtCursor = snap15((relY / hourHeight) * 60);
      const colCount = visibleDays.length;
      const relX = Math.max(0, Math.min(rect.width - 1, e.clientX - rect.left));
      const dayIdx = Math.max(0, Math.min(colCount - 1, Math.floor((relX / rect.width) * colCount)));

      setDrag((prev) => {
        if (!prev) return null;
        const dist = Math.hypot(e.clientX - prev.originClientX, e.clientY - prev.originClientY);
        const moved = prev.moved || dist > 5;
        if (prev.kind === "move") {
          const nextStart = snap15(minAtCursor - (prev.offsetMin || 0));
          return { ...prev, dayIndex: dayIdx, currentMin: nextStart, moved };
        }
        let clampedMin = minAtCursor;
        if (slotsMode && prev.kind === "create") {
          const dragDay = visibleDays[prev.dayIndex];
          if (dragDay && formatDayYMD(dragDay.year, dragDay.month, dragDay.day) === todayYMD) {
            const np = getZonedParts(Math.floor(Date.now() / 1000), primaryTZ);
            const minFutureMin = Math.ceil((np.hour * 60 + np.minute) / 15) * 15;
            if (clampedMin < minFutureMin) clampedMin = minFutureMin;
          }
        }
        return { ...prev, currentMin: clampedMin, moved };
      });
    };

    const onUp = async () => {
      const d = drag;
      setDrag(null);
      if (!d) return;

      if (d.kind === "create") {
        const sMin = Math.min(d.startMin, d.currentMin);
        const eMin = Math.max(d.startMin, d.currentMin);
        const finalEnd = !d.moved || eMin - sMin < 15
          ? Math.min(24 * 60, sMin + (slotsMode ? 30 : effectiveDefaultMin))
          : eMin;
        const day = visibleDays[d.dayIndex];
        if (!day) return;
        const startUTC = zonedWallTimeToUTC(day.year, day.month, day.day, Math.floor(sMin / 60), sMin % 60, primaryTZ);
        const endUTC = zonedWallTimeToUTC(day.year, day.month, day.day, Math.floor(finalEnd / 60), finalEnd % 60, primaryTZ);

        if (slotsMode) {
          const nowUnix = Math.floor(Date.now() / 1000);
          const minStart = Math.ceil(nowUnix / 900) * 900;
          const effStart = startUTC < nowUnix ? minStart : startUTC;
          if (endUTC <= nowUnix || endUTC - effStart < 15 * 60) {
            flashToast("Can't offer openings in the past.");
            return;
          }
          setPickedSlots((prev) => {
            if (prev.some((x) => x.start_utc === effStart && x.end_utc === endUTC)) return prev;
            return [...prev, { start_utc: effStart, end_utc: endUTC }].sort((a, b) => a.start_utc - b.start_utc);
          });
          setShowRail(true);
        } else {
          openDraftForRange(d.dayIndex, sMin, finalEnd);
        }
        return;
      }

      if ((d.kind === "move" || d.kind === "resize") && d.event) {
        if (!d.moved) {
          setDraft(null);
          setInspected(d.event);
          return;
        }
        const ev = d.event;
        const day = visibleDays[d.dayIndex];
        if (!day) return;

        let newStartUTC = ev.start_utc;
        let newEndUTC = ev.end_utc;
        if (d.kind === "move") {
          const dur = ev.end_utc - ev.start_utc;
          newStartUTC = zonedWallTimeToUTC(
            day.year,
            day.month,
            day.day,
            Math.floor(d.currentMin / 60),
            d.currentMin % 60,
            primaryTZ,
          );
          newEndUTC = newStartUTC + dur;
        } else {
          const sp = getZonedParts(ev.start_utc, primaryTZ);
          const sMin = sp.hour * 60 + sp.minute;
          const eMin = Math.max(sMin + 15, d.currentMin);
          newEndUTC = zonedWallTimeToUTC(
            sp.year,
            sp.month,
            sp.day,
            Math.floor(eMin / 60),
            eMin % 60,
            primaryTZ,
          );
        }
        if (newStartUTC === ev.start_utc && newEndUTC === ev.end_utc) return;

        // Optimistic update
        const snapshot = events;
        setEvents((prev) =>
          prev.map((item) =>
            item.id === ev.id ? { ...item, start_utc: newStartUTC, end_utc: newEndUTC } : item,
          ),
        );
        try {
          await apiFetch(`/api/v1/events/${ev.event_id}`, {
            method: "PATCH",
            body: JSON.stringify({ start_utc: newStartUTC, end_utc: newEndUTC }),
          });
          await loadCalendarData();
        } catch (err) {
          setEvents(snapshot);
          onError(err instanceof Error ? err.message : "Could not move event.");
        }
      }
    };

    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    return () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
    };
  }, [drag, visibleDays, primaryTZ, slotsMode, events, loadCalendarData, onError, hourHeight, effectiveDefaultMin, todayYMD, flashToast]);

  async function submitDraftModal(e: React.FormEvent) {
    e.preventDefault();
    if (!draft || !draftPreview || savingDraft) return;
    const finalTitle = draft.title.trim() || "New event";
    onError(null);
    setSavingDraft(true);

    const attendeePayload = draft.attendees.map((a) => ({
      name: a.name || "",
      email: a.email,
      rsvp: "needs_action",
    }));

    // Include pending email typed in the attendee box if user hit submit directly.
    const pendingEmail = attendeeInput.trim().toLowerCase();
    if (pendingEmail.includes("@") && !attendeePayload.some((a) => a.email === pendingEmail)) {
      attendeePayload.push({ name: "", email: pendingEmail, rsvp: "needs_action" });
    }

    const locationVal =
      draft.location.trim() ||
      (!draft.meetingUrl.trim() && draft.conferencing === "google_meet"
        ? "Google Meet"
        : !draft.meetingUrl.trim() && draft.conferencing === "zoom"
          ? "Zoom"
          : !draft.meetingUrl.trim() && draft.conferencing === "teams"
            ? "Microsoft Teams"
            : "");

    try {
      if (draft.mode === "create") {
        await apiFetch("/api/v1/events", {
          method: "POST",
          body: JSON.stringify({
            calendar_id: draft.calendarId || undefined,
            title: finalTitle,
            description: draft.description.trim(),
            location: locationVal,
            meeting_url: draft.meetingUrl.trim(),
            start_utc: draftPreview.startUTC,
            end_utc: draftPreview.endUTC,
            all_day: draft.allDay,
            timezone: primaryTZ,
            rrule: draft.rrule,
            busy: draft.busy,
            attendees: attendeePayload.length > 0 ? attendeePayload : undefined,
          }),
        });
      } else if (draft.eventId) {
        await apiFetch(`/api/v1/events/${draft.eventId}`, {
          method: "PATCH",
          body: JSON.stringify({
            title: finalTitle,
            description: draft.description.trim(),
            location: locationVal,
            meeting_url: draft.meetingUrl.trim(),
            start_utc: draftPreview.startUTC,
            end_utc: draftPreview.endUTC,
            all_day: draft.allDay,
            timezone: primaryTZ,
            rrule: draft.rrule,
            busy: draft.busy,
            attendees: attendeePayload,
          }),
        });
      }
      setDraft(null);
      setAttendeeInput("");
      await loadCalendarData();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not save event.");
    } finally {
      setSavingDraft(false);
    }
  }

  async function handleRSVP(ev: CalendarEventItem, status: "accepted" | "tentative" | "declined") {
    onError(null);
    setRsvpNotice(null);
    try {
      const res = await apiFetch<{
        organizer_notified?: boolean;
        notice?: string;
        status?: string;
        busy?: string;
      }>(`/api/v1/events/${ev.event_id}/rsvp`, {
        method: "POST",
        body: JSON.stringify({ status }),
      });
      setInspected((cur) =>
        cur
          ? {
              ...cur,
              rsvp_status: status,
              status: res.status || cur.status,
              busy: res.busy || cur.busy,
            }
          : null,
      );
      if (res.notice) {
        setRsvpNotice(res.notice);
        flashToast(res.notice);
      } else if (res.organizer_notified === false) {
        const msg = "Saved. The organizer wasn't told; answer from the email in VisiMail.";
        setRsvpNotice(msg);
        flashToast(msg);
      } else {
        flashToast("Response saved.");
      }
      await loadCalendarData();
    } catch (err) {
      onError(err instanceof Error ? err.message : "RSVP update failed.");
    }
  }

  async function toggleShowDeclined(next: boolean) {
    setShowDeclinedOverride(next);
    setSavingDeclinedPref(true);
    try {
      await apiFetch("/api/v1/me", {
        method: "PATCH",
        body: JSON.stringify({
          calendar_prefs: {
            ...(account.calendar_prefs || {}),
            show_declined_events: next,
          },
        }),
      });
      await onRefreshWorkspace();
    } catch (err) {
      setShowDeclinedOverride(null);
      onError(err instanceof Error ? err.message : "Could not save calendar preference.");
    } finally {
      setSavingDeclinedPref(false);
    }
  }

  async function handleDelete(ev: CalendarEventItem, singleOccurrence: boolean) {
    onError(null);
    try {
      const q = singleOccurrence && ev.recurring ? `?occurrence_start=${ev.start_utc}` : "";
      await apiFetch(`/api/v1/events/${ev.event_id}${q}`, { method: "DELETE" });
      setInspected(null);
      await loadCalendarData();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Delete failed.");
    }
  }

  function toggleCalVisibility(calId: string) {
    setHiddenCalIds((prev) => {
      const next = { ...prev, [calId]: !prev[calId] };
      localStorage.setItem("visical-hidden-cals", JSON.stringify(next));
      return next;
    });
  }

  function togglePinnedTZ(tz: string) {
    setPinnedTZs((prev) => {
      let next: string[];
      if (prev.includes(tz)) {
        next = prev.filter((x) => x !== tz);
      } else {
        next = [...prev.slice(-1), tz]; // keep at most 2 secondary pinned zones
      }
      localStorage.setItem("visical-pinned-tzs", JSON.stringify(next));
      return next;
    });
  }

  // Period header title
  const periodTitle = useMemo(() => {
    const first = visibleDays[0];
    const last = visibleDays[visibleDays.length - 1];
    if (view === "month") {
      return new Intl.DateTimeFormat(undefined, { month: "long", year: "numeric", timeZone: "UTC" }).format(
        new Date(Date.UTC(anchorDate.year, anchorDate.month, 15)),
      );
    }
    if (view === "day") {
      return new Intl.DateTimeFormat(undefined, {
        weekday: "long",
        month: "long",
        day: "numeric",
        year: "numeric",
        timeZone: "UTC",
      }).format(new Date(Date.UTC(first.year, first.month, first.day, 12)));
    }
    const fStr = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric", timeZone: "UTC" }).format(
      new Date(Date.UTC(first.year, first.month, first.day, 12)),
    );
    const lStr = new Intl.DateTimeFormat(undefined, {
      month: first.month === last.month ? undefined : "short",
      day: "numeric",
      year: "numeric",
      timeZone: "UTC",
    }).format(new Date(Date.UTC(last.year, last.month, last.day, 12)));
    return `${fStr} – ${lStr}`;
  }, [visibleDays, view, anchorDate]);

  // Command palette entries
  const cmdItems = useMemo(() => {
    const all = [
      { id: "new", label: "New event (natural language)", kbd: "C", run: () => openQuickCreate() },
      { id: "use-template", label: "Use event template (or Event Type)", kbd: `${keyLabel("Mod")};`, run: () => openTemplatePicker() },
      { id: "create-template", label: "Create event template", kbd: "", run: () => openTemplateCreator() },
      { id: "travel", label: travelTZ ? `Local Time (currently ${travelTZ})` : "View in another Local Time", kbd: "Z", run: () => openTimeTravel() },
      ...(travelTZ
        ? [{ id: "travel-home", label: `Return to home timezone (${homeTZ})`, kbd: "'", run: () => selectTravelTZ(null) }]
        : []),
      { id: "search", label: "Search events (Main Calendars first)", kbd: "/", run: () => openSearch() },
      { id: "join", label: "Join next Main Calendar video meeting", kbd: "V", run: () => joinNextMeeting() },
      { id: "slots", label: slotsMode ? "Exit Openings drag mode" : "Enter Openings drag mode (offer times)", kbd: "A", run: () => { setSlotsMode((v) => !v); setShowRail(true); } },
      { id: "focus", label: "Toggle Focus Mode (hide sidebars)", kbd: "0", run: () => toggleFocusMode() },
      { id: "shortcuts", label: "Keyboard Shortcuts cheat sheet", kbd: "?", run: () => openShortcutsDrawer() },
      { id: "today", label: "Jump to Today", kbd: "T", run: () => jumpToday() },
      { id: "day", label: "Switch to Day view", kbd: "D", run: () => setView("day") },
      { id: "4day", label: "Switch to 4-day view", kbd: "4", run: () => setView("4day") },
      { id: "week", label: "Switch to Week (7-day) view", kbd: "W", run: () => setView("week") },
      { id: "month", label: "Switch to Month view", kbd: "M", run: () => setView("month") },
      { id: "agenda", label: "Switch to Agenda view", kbd: "", run: () => setView("agenda") },
      {
        id: "sync",
        label: "Sync connected Google / Outlook calendars now",
        kbd: "",
        run: async () => {
          for (const c of connections) {
            await apiFetch(`/api/v1/connections/${c.id}/sync`, { method: "POST" }).catch(() => {});
          }
          await loadCalendarData();
          await onRefreshWorkspace();
        },
      },
      { id: "nav-et", label: "Go to Event Types / Booking Links", kbd: "⇧Y", run: () => onSwitchTab("event-types") },
      { id: "nav-bk", label: "Go to Bookings", kbd: "", run: () => onSwitchTab("bookings") },
      { id: "nav-cal", label: "Go to Calendar Connections", kbd: "5", run: () => onSwitchTab("calendars") },
      { id: "nav-set", label: "Go to Settings & Branding", kbd: "⌘,", run: () => onSwitchTab("settings") },
    ];
    const q = cmdQuery.trim().toLowerCase();
    if (!q) return all;
    return all.filter((item) => item.label.toLowerCase().includes(q));
  }, [
    cmdQuery,
    slotsMode,
    travelTZ,
    homeTZ,
    connections,
    openQuickCreate,
    openTemplatePicker,
    openTemplateCreator,
    openTimeTravel,
    selectTravelTZ,
    openSearch,
    joinNextMeeting,
    toggleFocusMode,
    openShortcutsDrawer,
    jumpToday,
    loadCalendarData,
    onRefreshWorkspace,
    onSwitchTab,
  ]);

  // When Time Traveling, automatically map homeTZ side-by-side next to travelTZ in the gutter!
  const gutterZones = useMemo(() => {
    const extras: string[] = [];
    if (travelTZ && homeTZ !== travelTZ) {
      extras.push(homeTZ);
    }
    for (const z of pinnedTZs) {
      if (z !== primaryTZ && !extras.includes(z)) extras.push(z);
    }
    return [...extras, primaryTZ];
  }, [pinnedTZs, primaryTZ, travelTZ, homeTZ]);

  // Reference UTC midnight for first visible day (used to compute relative hour labels across pinned timezones)
  const gutterWidth = gutterZones.length === 1 ? 68 : gutterZones.length * 56 + 18;

  const gutterRefDayUTC = useMemo(() => {
    const d = visibleDays[0];
    return zonedWallTimeToUTC(d.year, d.month, d.day, 0, 0, primaryTZ);
  }, [visibleDays, primaryTZ]);

  // Current time line offset in px
  const nowMinutesToday = todayParts.hour * 60 + todayParts.minute;
  const nowLineTopPx = (nowMinutesToday / 60) * hourHeight;
  const activeWeekNum = useMemo(() => {
    const first = visibleDays[0] || anchorDate;
    return getISOWeekNumber(first.year, first.month, first.day);
  }, [visibleDays, anchorDate]);

  return (
    <div className="vcal-shell" data-vc-theme={theme}>
      {internalError && !propOnError && (
        <div className="vcal-travel-banner" style={{ borderColor: "rgba(248,113,113,0.4)", color: "#f87171" }}>
          <span>{internalError}</span>
          <button type="button" className="btn btn-sm" onClick={() => setInternalError(null)}>
            Dismiss
          </button>
        </div>
      )}
      {/* Top Vimcal toolbar */}
      <div className="vcal-toolbar">
        <div className="vcal-tb-left">
          {sidebarCollapsed && onSetSidebarCollapsed && (
            <button
              type="button"
              className="vcal-icon-btn"
              onClick={() => onSetSidebarCollapsed(false)}
              title="Show sidebar ([)"
              aria-label="Show sidebar"
            >
              <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
                <rect x="2" y="2.5" width="12" height="11" rx="2" />
                <path d="M6 2.5v11" />
              </svg>
            </button>
          )}
          <button type="button" className="btn btn-sm" onClick={jumpToday} title="Jump to Today (T)">
            Today
          </button>
          <div className="vcal-steppers">
            <button type="button" className="vcal-icon-btn" onClick={() => stepPeriod(-1)} title="Previous (K)">
              ‹
            </button>
            <button type="button" className="vcal-icon-btn" onClick={() => stepPeriod(1)} title="Next (J)">
              ›
            </button>
          </div>
          <h2 className="vcal-period-title">{periodTitle}</h2>
          {loading && <span className="muted mono" style={{ fontSize: 11 }}>syncing…</span>}
        </div>

        {/* Live Up Next HUD (Main Calendars), Chord prompt, or transient toast */}
        <div className="vcal-tb-center">
          {pendingChord ? (
            <div className="vcal-toast-pill mono">
              {pendingChord === "g"
                ? "G → Y (Yes) · M (Maybe) · N (No) · E (Email)"
                : "Y → V (Copy video) · L (Copy location)"}
            </div>
          ) : toastMsg ? (
            <div className="vcal-toast-pill">{toastMsg}</div>
          ) : upNextEvent ? (
            <div className="vcal-upnext">
              <span className="status-dot accent" />
              <span className="vcal-upnext-when">
                {upNextEvent.start_utc <= nowSec
                  ? "Now"
                  : `In ${Math.max(1, Math.round((upNextEvent.start_utc - nowSec) / 60))}m`}
              </span>
              <button
                type="button"
                className="vcal-upnext-title"
                onClick={() => {
                  setDraft(null);
                  setInspected(upNextEvent);
                }}
              >
                {upNextEvent.title}
              </button>
              {upNextEvent.meeting_url && (
                <a
                  href={upNextEvent.meeting_url}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="vcal-join-pill"
                  title="Join next Main Calendar meeting (V)"
                >
                  Join <kbd className="vcal-join-kbd">V</kbd>
                </a>
              )}
            </div>
          ) : null}
        </div>

        <div className="vcal-tb-right">
          <button
            type="button"
            className={`btn btn-sm ${travelTZ ? "btn-primary" : ""}`}
            onClick={openTimeTravel}
            title="View calendar & format Openings in another city's Local Time (Z)"
          >
            {travelTZ ? shortTZLabel(travelTZ) : "Local Time"} <kbd className="kbd" style={{ marginLeft: 4 }}>Z</kbd>
          </button>

          <button
            type="button"
            className="btn btn-sm"
            onClick={openSearch}
            title="Search events across Main & all calendars (/)"
          >
            Search <kbd className="kbd" style={{ marginLeft: 4 }}>/</kbd>
          </button>

          <button
            type="button"
            className={`btn btn-sm ${slotsMode ? "btn-primary" : ""}`}
            onClick={() => {
              setSlotsMode((v) => !v);
              setShowRail(true);
            }}
            title="Drag open times right on your calendar to copy booking links (S or A)"
          >
            {slotsMode ? "Openings ON" : "Openings"} <kbd className="kbd" style={{ marginLeft: 4 }}>A</kbd>
          </button>

          <div className="segmented">
            {(
              [
                ["day", "Day"],
                ["4day", "4d"],
                ["week", "Week"],
                ["month", "Month"],
                ["agenda", "Agenda"],
              ] as Array<[ViewMode, string]>
            ).map(([m, label]) => (
              <button
                key={m}
                type="button"
                className={`seg-btn ${view === m ? "active" : ""}`}
                onClick={() => setView(m)}
              >
                {label}
              </button>
            ))}
          </div>

          <button type="button" className="btn btn-sm btn-primary" onClick={openQuickCreate} title="Quick create (C)">
            + New
          </button>
          <button
            type="button"
            className="btn btn-sm"
            onClick={openShortcutsDrawer}
            title="Keyboard shortcuts (?)"
          >
            ?
          </button>
          <button
            type="button"
            className="btn btn-sm"
            onClick={() => {
              setCmdQuery("");
              setCmdOpen(true);
              window.setTimeout(() => cmdInputRef.current?.focus(), 0);
            }}
            title="Command palette (Cmd+K)"
          >
            ⌘K
          </button>
          <button
            type="button"
            className="btn btn-sm"
            onClick={() => setShowRail((v) => !v)}
            title="Toggle right panel (])"
          >
            {showRail ? "Hide rail" : "Calendars"}
          </button>
        </div>
      </div>

      {/* Main split: Calendar Canvas + Collapsible Right Rail */}
      <div className="vcal-body">
        <div className="vcal-canvas">
          {travelTZ && (
            <div className="vcal-travel-banner">
              <span>
                <strong>Local Time:</strong> {travelTZ} ({shortTZLabel(travelTZ)},{" "}
                {formatHourDelta(travelTZ, homeTZ, nowSec)}) — mapped alongside your home{" "}
                <strong>{shortTZLabel(homeTZ)}</strong>
                {slotsMode ? " · Openings are formatted in their local time" : ""}
              </span>
              <div style={{ display: "flex", gap: 6 }}>
                <button type="button" className="btn btn-sm" onClick={openTimeTravel}>
                  Change (Z)
                </button>
                <button type="button" className="btn btn-sm" onClick={() => selectTravelTZ(null)}>
                  Return home (&apos;)
                </button>
              </div>
            </div>
          )}

          {slotsMode && (
            <div className="vcal-slots-banner">
              <span>
                <strong>Openings mode ({shortTZLabel(primaryTZ)}):</strong> Drag across open times below to offer one-click booking links
                {travelTZ ? ` in ${travelTZ} local time` : ""}.
              </span>
              <div style={{ display: "flex", gap: 6 }}>
                {!travelTZ && (
                  <button type="button" className="btn btn-sm" onClick={openTimeTravel}>
                    Offer in their Local Time (Z)
                  </button>
                )}
                <button type="button" className="btn btn-sm" onClick={() => setSlotsMode(false)}>
                  Done (S)
                </button>
              </div>
            </div>
          )}

          {view === "agenda" ? (
            <div className="vcal-agenda-wrap">
              {visibleDays.every((d) => {
                const dStart = zonedWallTimeToUTC(d.year, d.month, d.day, 0, 0, primaryTZ);
                const dEnd = zonedWallTimeToUTC(d.year, d.month, d.day + 1, 0, 0, primaryTZ);
                return visibleEvents.filter((ev) => ev.start_utc < dEnd && ev.end_utc > dStart).length === 0;
              }) ? (
                <div className="vcal-agenda-empty muted">No events scheduled in this 14-day window.</div>
              ) : (
                visibleDays.map((d) => {
                  const ymd = formatDayYMD(d.year, d.month, d.day);
                  const isToday = ymd === todayYMD;
                  const dStart = zonedWallTimeToUTC(d.year, d.month, d.day, 0, 0, primaryTZ);
                  const dEnd = zonedWallTimeToUTC(d.year, d.month, d.day + 1, 0, 0, primaryTZ);
                  const dayEvs = visibleEvents.filter((ev) => ev.start_utc < dEnd && ev.end_utc > dStart);
                  if (dayEvs.length === 0) return null;
                  const dayLabel = new Intl.DateTimeFormat(undefined, {
                    timeZone: primaryTZ,
                    weekday: "short",
                    month: "short",
                    day: "numeric",
                  }).format(new Date((dStart + 43200) * 1000));
                  return (
                    <div key={ymd} className="vcal-agenda-day">
                      <div className={`vcal-agenda-day-head${isToday ? " today" : ""}`}>
                        <span>{dayLabel}</span>
                        {isToday && <span className="badge badge-accent">Today</span>}
                      </div>
                      <div className="vcal-agenda-list">
                        {dayEvs.map((ev) => {
                          const color = ev.calendar_color || calById.get(ev.calendar_id)?.color || "#14b8a6";
                          const stateCls = eventStateClass(ev);
                          const isPast = calPrefs.dimPastEvents && ev.end_utc <= nowSec;
                          return (
                            <button
                              key={`${ymd}-${ev.id}`}
                              type="button"
                              className={`vcal-agenda-row${stateCls ? ` ${stateCls}` : ""}${isPast ? " past" : ""}`}
                              style={{ "--ev-color": color } as React.CSSProperties}
                              onClick={() => {
                                setDraft(null);
                                setInspected(ev);
                              }}
                            >
                              <span className="vcal-agenda-time mono">
                                {ev.all_day
                                  ? "All day"
                                  : `${formatClock(ev.start_utc, primaryTZ, hour12)} – ${formatClock(ev.end_utc, primaryTZ, hour12)}`}
                              </span>
                              <span className="vcal-agenda-main">
                                <span className="vcal-agenda-title">{ev.title}</span>
                                {ev.location && <span className="vcal-agenda-loc muted">{ev.location}</span>}
                              </span>
                              <span className="vcal-agenda-badges">
                                {stateCls === "cancelled" && <span className="badge">Cancelled</span>}
                                {stateCls === "pending" && <span className="badge badge-accent">Pending</span>}
                                {stateCls === "tentative" && <span className="badge">Maybe</span>}
                                {stateCls === "declined" && <span className="badge">Declined</span>}
                              </span>
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  );
                })
              )}
            </div>
          ) : view === "month" ? (
            <div className="vcal-month-wrap">
              <div
                className="vcal-month-weekdays"
                style={calPrefs.hideWeekends ? { gridTemplateColumns: "repeat(5, minmax(0, 1fr))" } : undefined}
              >
                {(calPrefs.hideWeekends ? WORKWEEK_SHORT : WEEKDAY_SHORT).map((wd) => (
                  <div key={wd} className="vcal-month-wd">{wd}</div>
                ))}
              </div>
              <div
                className="vcal-month-grid"
                style={calPrefs.hideWeekends ? { gridTemplateColumns: "repeat(5, minmax(0, 1fr))" } : undefined}
              >
                {visibleDays.map((d) => {
                  const ymd = formatDayYMD(d.year, d.month, d.day);
                  const isToday = ymd === todayYMD;
                  const isCurrentMonth = d.month === anchorDate.month;
                  const dStart = zonedWallTimeToUTC(d.year, d.month, d.day, 0, 0, primaryTZ);
                  const dEnd = zonedWallTimeToUTC(d.year, d.month, d.day + 1, 0, 0, primaryTZ);
                  const dayEvs = visibleEvents.filter((ev) => ev.start_utc < dEnd && ev.end_utc > dStart);

                  return (
                    <div
                      key={ymd}
                      className={`vcal-month-cell ${isCurrentMonth ? "" : "outside"} ${isToday ? "today" : ""}`}
                      onClick={() => {
                        setAnchorDate({ year: d.year, month: d.month, day: d.day });
                        setView("day");
                      }}
                    >
                      <div className="vcal-month-daynum">
                        <span>{d.day}</span>
                      </div>
                      <div className="vcal-month-pills">
                        {dayEvs.slice(0, 3).map((ev) => {
                          const color = ev.calendar_color || calById.get(ev.calendar_id)?.color || "#14b8a6";
                          const isPast = calPrefs.dimPastEvents && ev.end_utc <= nowSec;
                          const stateCls = eventStateClass(ev);
                          return (
                            <button
                              key={ev.id}
                              type="button"
                              className={`vcal-month-pill${isPast ? " past" : ""}${stateCls ? ` ${stateCls}` : ""}`}
                              style={{ "--ev-color": color, borderLeftColor: color } as React.CSSProperties}
                              onClick={(e) => {
                                e.stopPropagation();
                                setInspected(ev);
                              }}
                            >
                              {!ev.all_day && (
                                <span className="mono" style={{ opacity: 0.72, marginRight: 4 }}>
                                  {formatClock(ev.start_utc, primaryTZ, hour12)}
                                </span>
                              )}
                              <span>{ev.title}</span>
                            </button>
                          );
                        })}
                        {dayEvs.length > 3 && (
                          <div className="vcal-month-more">+{dayEvs.length - 3} more</div>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>
          ) : (
            <div className={`vcal-timegrid-shell vcal-zoom-${calPrefs.zoom}`}>
              {/* Day headers + Multi-timezone gutter header */}
              <div className="vcal-head-row">
                <div
                  className="vcal-gutter-head"
                  style={{ width: gutterWidth }}
                >
                  {calPrefs.showWeekNumbers && (
                    <span className="vcal-week-num" title={`ISO Week ${activeWeekNum}`}>
                      W{activeWeekNum}
                    </span>
                  )}
                  <div className="vcal-tz-cols">
                    {gutterZones.map((tz) => (
                      <div key={tz} className="vcal-tz-col-head" title={tz}>
                        {shortTZLabel(tz)}
                      </div>
                    ))}
                  </div>
                  <div className="vcal-tz-add-wrap">
                    <button
                      type="button"
                      className="vcal-tz-add-btn"
                      title="Pin secondary timezones"
                      aria-label="Pin secondary timezones"
                      onClick={() => setTzMenuOpen((o) => !o)}
                    >
                      +
                    </button>
                    {tzMenuOpen && (
                      <div className="vcal-tz-menu">
                        <div className="vcal-tz-menu-title">Pin up to 2 extra timezones</div>
                        {QUICK_PIN_ZONES.filter((z) => z.tz !== primaryTZ).map((z) => {
                          const active = pinnedTZs.includes(z.tz);
                          return (
                            <button
                              key={z.tz}
                              type="button"
                              className={`vcal-tz-menu-item ${active ? "active" : ""}`}
                              onClick={() => togglePinnedTZ(z.tz)}
                            >
                              <span>{z.label}</span>
                              {active && <span>✓</span>}
                            </button>
                          );
                        })}
                      </div>
                    )}
                  </div>
                </div>

                <div
                  className="vcal-day-headers"
                  style={{ gridTemplateColumns: `repeat(${visibleDays.length}, minmax(0, 1fr))` }}
                >
                  {visibleDays.map((d) => {
                    const ymd = formatDayYMD(d.year, d.month, d.day);
                    const isToday = ymd === todayYMD;
                    const wd = new Date(Date.UTC(d.year, d.month, d.day, 12)).getUTCDay();
                    return (
                      <div key={ymd} className={`vcal-day-head ${isToday ? "today" : ""}`}>
                        <span className="vcal-day-wd">{WEEKDAY_SHORT[wd]}</span>
                        <span className="vcal-day-num">{d.day}</span>
                      </div>
                    );
                  })}
                </div>
              </div>

              {/* All-day events strip */}
              <div className="vcal-allday-row">
                <div
                  className="vcal-allday-gutter"
                  style={{ width: gutterWidth }}
                >
                  all-day
                </div>
                <div
                  className="vcal-allday-cols"
                  style={{ gridTemplateColumns: `repeat(${visibleDays.length}, minmax(0, 1fr))` }}
                >
                  {visibleDays.map((d) => {
                    const ymd = formatDayYMD(d.year, d.month, d.day);
                    const dStart = Date.UTC(d.year, d.month, d.day, 0, 0, 0) / 1000;
                    const dEnd = Date.UTC(d.year, d.month, d.day + 1, 0, 0, 0) / 1000;
                    const allDayEvs = visibleEvents.filter(
                      (ev) => ev.all_day && ev.start_utc < dEnd && ev.end_utc > dStart,
                    );
                    const hasAllDayGhost = Boolean(draft && draft.allDay && draft.dateStr === ymd);
                    return (
                      <div key={ymd} className="vcal-allday-cell">
                        {hasAllDayGhost && draft && (
                          <div className="vcal-allday-chip ghost">
                            {draft.title.trim() || "(No title)"}
                          </div>
                        )}
                        {allDayEvs.map((ev) => {
                          const color = ev.calendar_color || calById.get(ev.calendar_id)?.color || "#14b8a6";
                          const stateCls = eventStateClass(ev);
                          return (
                            <button
                              key={ev.id}
                              type="button"
                              className={`vcal-allday-chip${stateCls ? ` ${stateCls}` : ""}`}
                              style={{ "--ev-color": color, borderLeftColor: color } as React.CSSProperties}
                              onClick={() => {
                                setDraft(null);
                                setInspected(ev);
                              }}
                            >
                              {ev.title}
                            </button>
                          );
                        })}
                      </div>
                    );
                  })}
                </div>
              </div>

              {/* Scrollable 24-hour time grid */}
              <div className="vcal-scroll-body" ref={scrollBodyRef}>
                <div className="vcal-grid-inner" style={{ height: 24 * hourHeight }}>
                  {/* Multi-timezone hour labels */}
                  <div className="vcal-gutter" style={{ width: gutterWidth }}>
                    {HOURS.map((h) => (
                      <div key={h} className="vcal-gutter-row" style={{ height: hourHeight }}>
                        {gutterZones.map((tz) => (
                          <span key={tz} className={`vcal-gutter-lbl ${tz === primaryTZ ? "primary" : ""}`}>
                            {h === 0 ? "" : formatHourInTZ(gutterRefDayUTC + h * 3600, tz, hour12)}
                          </span>
                        ))}
                      </div>
                    ))}
                  </div>

                  {/* Interactive day columns */}
                  <div
                    ref={gridColsRef}
                    className="vcal-cols"
                    style={{ gridTemplateColumns: `repeat(${visibleDays.length}, minmax(0, 1fr))` }}
                  >
                    {visibleDays.map((d, dayIdx) => {
                      const ymd = formatDayYMD(d.year, d.month, d.day);
                      const isToday = ymd === todayYMD;
                      const dayStartUTC = zonedWallTimeToUTC(d.year, d.month, d.day, 0, 0, primaryTZ);
                      const dayEndUTC = zonedWallTimeToUTC(d.year, d.month, d.day + 1, 0, 0, primaryTZ);
                      const timedEvents = visibleEvents.filter(
                        (ev) => !ev.all_day && ev.start_utc < dayEndUTC && ev.end_utc > dayStartUTC,
                      );
                      const positioned = layoutDayEvents(timedEvents, dayStartUTC, dayEndUTC, hourHeight, calPrefs.eventLayout);
                      const dayPickedSlots = slotsMode
                        ? pickedSlots.filter((s) => s.start_utc < dayEndUTC && s.end_utc > dayStartUTC)
                        : [];

                      const isPastDay = dayEndUTC <= nowSec;

                      return (
                        <div
                          key={ymd}
                          className={`vcal-col ${isToday ? "today" : ""}${slotsMode && isPastDay ? " vcal-col-past" : ""}`}
                          onPointerDown={(e) => {
                            if (e.button !== 0) return;
                            if ((e.target as HTMLElement).closest(".vcal-event")) return;
                            const rect = e.currentTarget.getBoundingClientRect();
                            const startMin = snap15(((e.clientY - rect.top) / hourHeight) * 60);
                            if (slotsMode) {
                              const nowUnix = Math.floor(Date.now() / 1000);
                              const clickedUTC = zonedWallTimeToUTC(
                                d.year,
                                d.month,
                                d.day,
                                Math.floor(startMin / 60),
                                startMin % 60,
                                primaryTZ,
                              );
                              if (dayEndUTC <= nowUnix || clickedUTC < nowUnix) {
                                flashToast("Can't offer openings in the past.");
                                return;
                              }
                            }
                            setDrag({
                              kind: "create",
                              dayIndex: dayIdx,
                              startMin,
                              currentMin: startMin + 30,
                              originClientX: e.clientX,
                              originClientY: e.clientY,
                              moved: false,
                            });
                          }}
                        >
                          {/* Hour grid lines */}
                          {HOURS.map((h) => (
                            <div key={h} className="vcal-hour-cell" style={{ height: hourHeight }} />
                          ))}

                          {/* Past-time veil in Openings mode so non-selectable past hours are unmistakable */}
                          {slotsMode && (isPastDay || isToday) && (
                            <div
                              className="vcal-past-veil"
                              style={{ height: isPastDay ? "100%" : Math.max(0, nowLineTopPx) }}
                              aria-hidden="true"
                            />
                          )}

                          {/* Live current-time red/teal bar */}
                          {isToday && (
                            <div className="vcal-now-line" style={{ top: nowLineTopPx }}>
                              <span className="vcal-now-dot" />
                            </div>
                          )}

                          {/* Picked Slots overlay blocks */}
                          {dayPickedSlots.map((sl) => {
                            const sMin = Math.max(0, (sl.start_utc - dayStartUTC) / 60);
                            const durMin = Math.max(15, (sl.end_utc - sl.start_utc) / 60);
                            return (
                              <div
                                key={`${sl.start_utc}-${sl.end_utc}`}
                                className="vcal-slot-overlay"
                                style={{
                                  top: (sMin / 60) * hourHeight,
                                  height: (durMin / 60) * hourHeight - 2,
                                }}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  setPickedSlots((prev) => prev.filter((x) => x.start_utc !== sl.start_utc));
                                }}
                                title="Click to remove offered slot"
                              >
                                <span>
                                  {formatClock(sl.start_utc, primaryTZ, hour12)} –{" "}
                                  {formatClock(sl.end_utc, primaryTZ, hour12)}
                                </span>
                                <span>&times;</span>
                              </div>
                            );
                          })}

                          {/* Drag-to-create preview */}
                          {drag?.kind === "create" && drag.dayIndex === dayIdx && (
                            <div
                              className={`vcal-drag-preview ${slotsMode ? "slots" : ""}`}
                              style={{
                                top: (Math.min(drag.startMin, drag.currentMin) / 60) * hourHeight,
                                height:
                                  (Math.max(15, Math.abs(drag.currentMin - drag.startMin)) / 60) *
                                  hourHeight,
                              }}
                            >
                              {minToHHMM(Math.min(drag.startMin, drag.currentMin))} –{" "}
                              {minToHHMM(
                                Math.max(
                                  Math.min(drag.startMin, drag.currentMin) + 15,
                                  Math.max(drag.startMin, drag.currentMin),
                                ),
                              )}
                            </div>
                          )}

                          {/* Live ghost block synced to docked NLP Event Composer */}
                          {draft && draftPreview && !draft.allDay && draft.dateStr === ymd && (() => {
                            const ghostHeight = Math.max(
                              24,
                              ((draftPreview.endMin - draftPreview.startMin) / 60) * hourHeight - 2,
                            );
                            const timeLabel = `${formatClock(draftPreview.startUTC, primaryTZ, hour12)} – ${formatClock(draftPreview.endUTC, primaryTZ, hour12)}${draftPreview.conflicts.length > 0 ? " · Conflict" : ""}`;
                            // Same rule as saved events: below 34px there is room for one line only.
                            const compact = ghostHeight < 34;
                            return (
                              <div
                                className={`vcal-ghost-event ${compact ? "compact" : ""} ${draftPreview.conflicts.length > 0 ? "conflict" : ""}`}
                                title={timeLabel}
                                style={{
                                  top: (draftPreview.startMin / 60) * hourHeight,
                                  height: ghostHeight,
                                  borderLeftColor: calById.get(draft.calendarId)?.color || "var(--accent)",
                                }}
                              >
                                <div className="vcal-ghost-title">
                                  {draft.title.trim() || "(No title)"}
                                </div>
                                <div className="vcal-ghost-time">{timeLabel}</div>
                              </div>
                            );
                          })()}

                          {/* Drag-to-move ghost */}
                          {drag?.kind === "move" && drag.moved && drag.dayIndex === dayIdx && drag.event && (
                            <div
                              className="vcal-drag-preview"
                              style={{
                                top: (drag.currentMin / 60) * hourHeight,
                                height: ((drag.durationMin || 30) / 60) * hourHeight,
                              }}
                            >
                              {drag.event.title}
                            </div>
                          )}

                          {/* Rendered calendar event cards */}
                          {positioned.map(({ event: ev, topPx, heightPx, leftPct, widthPct, zIndex, overlapping }) => {
                            const color = ev.calendar_color || calById.get(ev.calendar_id)?.color || "#14b8a6";
                            const isResizing = drag?.kind === "resize" && drag.event?.id === ev.id && drag.moved;
                            let displayHeight = heightPx;
                            if (isResizing && drag) {
                              const sp = getZonedParts(ev.start_utc, primaryTZ);
                              const sMin = sp.hour * 60 + sp.minute;
                              displayHeight = Math.max(20, ((Math.max(15, drag.currentMin - sMin)) / 60) * hourHeight - 2);
                            }
                            const stateCls = eventStateClass(ev);
                            const isPast = calPrefs.dimPastEvents && ev.end_utc <= nowSec;
                            const merged = mergedMetaByEventId.get(ev.id);
                            return (
                              <div
                                key={ev.id}
                                className={`vcal-event ${stateCls} ${ev.busy === "free" && stateCls === "" ? "free" : ""} ${isPast ? "past" : ""} ${overlapping ? "overlapping" : ""}`}
                                title={merged ? `${ev.title} (${merged.names.join(" · ")})` : undefined}
                                style={{
                                  "--ev-color": color,
                                  top: topPx,
                                  height: displayHeight,
                                  left: `calc(${leftPct}% + 2px)`,
                                  width: `calc(${widthPct}% - 4px)`,
                                  zIndex,
                                  borderLeftColor: color,
                                } as React.CSSProperties}
                                onPointerDown={(e) => {
                                  if (e.button !== 0) return;
                                  if ((e.target as HTMLElement).classList.contains("vcal-resize-handle")) return;
                                  e.stopPropagation();
                                  const sp = getZonedParts(ev.start_utc, primaryTZ);
                                  const sMin = sp.hour * 60 + sp.minute;
                                  const rect = gridColsRef.current?.getBoundingClientRect();
                                  const cursorMin = rect ? snap15(((e.clientY - rect.top) / hourHeight) * 60) : sMin;
                                  setDrag({
                                    kind: "move",
                                    dayIndex: dayIdx,
                                    startMin: sMin,
                                    currentMin: sMin,
                                    originClientX: e.clientX,
                                    originClientY: e.clientY,
                                    moved: false,
                                    event: ev,
                                    durationMin: Math.max(15, Math.round((ev.end_utc - ev.start_utc) / 60)),
                                    offsetMin: Math.max(0, cursorMin - sMin),
                                  });
                                }}
                              >
                                <div className="vcal-event-head-row">
                                  <div className="vcal-event-title">{ev.title}</div>
                                  {merged && merged.colors.length > 0 && (
                                    <span className="vcal-merged-dots" aria-label="Merged across calendars">
                                      {merged.colors.map((mc, idx) => (
                                        <span key={idx} className="vcal-merged-dot" style={{ background: mc }} />
                                      ))}
                                    </span>
                                  )}
                                </div>
                                {displayHeight >= 34 && (
                                  <div className="vcal-event-meta">
                                    <span>
                                      {formatClock(ev.start_utc, primaryTZ, hour12)}
                                      {ev.location ? ` · ${ev.location}` : ""}
                                    </span>
                                    {ev.meeting_url && <span className="vcal-event-video">Video</span>}
                                  </div>
                                )}
                                <div
                                  className="vcal-resize-handle"
                                  onPointerDown={(e) => {
                                    if (e.button !== 0) return;
                                    e.stopPropagation();
                                    const ep = getZonedParts(ev.end_utc, primaryTZ);
                                    const eMin = ep.hour * 60 + ep.minute;
                                    setDrag({
                                      kind: "resize",
                                      dayIndex: dayIdx,
                                      startMin: eMin,
                                      currentMin: eMin,
                                      originClientX: e.clientX,
                                      originClientY: e.clientY,
                                      moved: false,
                                      event: ev,
                                    });
                                  }}
                                />
                              </div>
                            );
                          })}
                        </div>
                      );
                    })}
                  </div>
                </div>
              </div>
            </div>
          )}
        </div>

        {/* Docked Right-Hand Panel: Live NLP Composer / Event Inspector / Calendars & Slots Rail */}
        {draft ? (
          <aside className="vcal-inspector">
            <form className="vcal-inspector-form" onSubmit={submitDraftModal}>
              {/* Top Vimcal NLP command bar */}
              <div className="vcal-nlp-bar-wrap">
                <div className="vcal-nlp-bar">
                  <input
                    ref={nlpInputRef}
                    type="text"
                    className="vcal-nlp-input"
                    placeholder={
                      draft.mode === "create"
                        ? 'Try "Coffee with Alex tomorrow 2pm 45m at Blue Bottle zoom"'
                        : 'Type to reschedule (e.g. "Fri 3pm 1h EST")'
                    }
                    value={draft.nlpText}
                    onChange={(e) => applyNLPToDraft(e.target.value, draft.ignoredTokenIds)}
                    onKeyDown={(e) => {
                      if (e.key === "Escape") {
                        e.preventDefault();
                        setDraft(null);
                      }
                    }}
                  />
                  <button
                    type="button"
                    className="vcal-inspector-close"
                    title="Close (Esc)"
                    onClick={() => setDraft(null)}
                  >
                    &times;
                  </button>
                </div>

                {/* Interactive parsed token pills — click × to keep literal text in title */}
                {draft.tokens.length > 0 && (
                  <div className="vcal-nlp-tokens">
                    {draft.tokens.map((tok) => (
                      <span key={tok.id} className={`vcal-nlp-chip kind-${tok.kind}`}>
                        <span>{tok.label}</span>
                        <button
                          type="button"
                          className="vcal-nlp-chip-x"
                          title={`Keep "${tok.raw}" as plain title text`}
                          onClick={() => dismissNLPToken(tok.id)}
                        >
                          &times;
                        </button>
                      </span>
                    ))}
                  </div>
                )}
              </div>

              <div className="vcal-inspector-scroll">
                {/* Live Title field */}
                <div className="vcal-insp-title-row">
                  <span
                    className="vcal-insp-color-bar"
                    style={{ background: calById.get(draft.calendarId)?.color || "#14b8a6" }}
                  />
                  <input
                    className="vcal-insp-title-input"
                    placeholder="Event Title"
                    value={draft.title}
                    onChange={(e) =>
                      setDraft({
                        ...draft,
                        title: e.target.value,
                        locked: { ...draft.locked, title: true },
                      })
                    }
                  />
                </div>

                {/* Live conflict / availability check against the grid */}
                {draftPreview && (
                  <div className={`vcal-insp-conflict ${draftPreview.conflicts.length > 0 ? "warn" : "ok"}`}>
                    {draftPreview.conflicts.length > 0 ? (
                      <>
                        Conflicts with <strong>{draftPreview.conflicts[0].title}</strong>
                        {draftPreview.conflicts.length > 1
                          ? ` (+${draftPreview.conflicts.length - 1} more)`
                          : ""}
                      </>
                    ) : (
                      <>Free during this time</>
                    )}
                  </div>
                )}

                {/* Date & Time section */}
                <div className="vcal-insp-section">
                  <div className="vcal-insp-section-head">
                    <span>Date &amp; Time</span>
                    <label className="vcal-insp-toggle">
                      <span>All day?</span>
                      <input
                        type="checkbox"
                        checked={draft.allDay}
                        onChange={(e) =>
                          setDraft({
                            ...draft,
                            allDay: e.target.checked,
                            locked: { ...draft.locked, allDay: true },
                          })
                        }
                      />
                    </label>
                  </div>

                  <div className="vcal-insp-dt-row">
                    <input
                      className="input mono vcal-insp-date"
                      type="date"
                      required
                      value={draft.dateStr}
                      onChange={(e) => {
                        const val = e.target.value;
                        setDraft({
                          ...draft,
                          dateStr: val,
                          locked: { ...draft.locked, date: true },
                        });
                        const parts = val.split("-").map(Number);
                        if (parts.length === 3 && !parts.some(Number.isNaN)) {
                          const alreadyVisible = visibleDays.some(
                            (d) => formatDayYMD(d.year, d.month, d.day) === val,
                          );
                          if (!alreadyVisible) {
                            setAnchorDate({ year: parts[0], month: parts[1] - 1, day: parts[2] });
                          }
                        }
                      }}
                    />
                    {!draft.allDay && (
                      <div className="vcal-insp-time-pair">
                        <input
                          className="input mono"
                          type="time"
                          value={draft.startTime}
                          onChange={(e) =>
                            setDraft({
                              ...draft,
                              startTime: e.target.value,
                              locked: { ...draft.locked, time: true },
                            })
                          }
                        />
                        <span className="muted">–</span>
                        <input
                          className="input mono"
                          type="time"
                          value={draft.endTime}
                          onChange={(e) =>
                            setDraft({
                              ...draft,
                              endTime: e.target.value,
                              locked: { ...draft.locked, time: true },
                            })
                          }
                        />
                      </div>
                    )}
                  </div>

                  <div className="vcal-insp-meta-rows">
                    <div className="vcal-insp-meta-line">
                      <span className="vcal-insp-meta-lbl">Repeat</span>
                      <select
                        className="vcal-insp-inline-select"
                        value={draft.rrule}
                        onChange={(e) =>
                          setDraft({
                            ...draft,
                            rrule: e.target.value,
                            locked: { ...draft.locked, rrule: true },
                          })
                        }
                      >
                        <option value="">Does not repeat</option>
                        <option value="FREQ=DAILY">Daily</option>
                        <option value="FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR">Every weekday (Mon–Fri)</option>
                        <option value="FREQ=WEEKLY">Weekly</option>
                        <option value="FREQ=WEEKLY;INTERVAL=2">Every 2 weeks</option>
                        <option value="FREQ=MONTHLY">Monthly</option>
                        <option value="FREQ=YEARLY">Yearly</option>
                        {draft.rrule &&
                          ![
                            "",
                            "FREQ=DAILY",
                            "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR",
                            "FREQ=WEEKLY",
                            "FREQ=WEEKLY;INTERVAL=2",
                            "FREQ=MONTHLY",
                            "FREQ=YEARLY",
                          ].includes(draft.rrule) && <option value={draft.rrule}>{draft.rrule}</option>}
                      </select>
                    </div>
                    <div className="vcal-insp-meta-line">
                      <span className="vcal-insp-meta-lbl">Timezone</span>
                      <span className="vcal-insp-tz-val mono">
                        {draft.timezone !== primaryTZ
                          ? `${shortTZLabel(draft.timezone)} → ${shortTZLabel(primaryTZ)} (${primaryTZ})`
                          : `(${shortTZLabel(primaryTZ)}) ${primaryTZ}`}
                      </span>
                    </div>
                  </div>
                </div>

                {/* Location & Conferencing section */}
                <div className="vcal-insp-section">
                  <div className="vcal-insp-section-head">
                    <span>Location &amp; Conferencing</span>
                  </div>
                  <input
                    className="input"
                    placeholder="Add location (or type @Place in bar)"
                    value={draft.location}
                    onChange={(e) =>
                      setDraft({
                        ...draft,
                        location: e.target.value,
                        locked: { ...draft.locked, location: true },
                      })
                    }
                  />
                  <select
                    className="input"
                    value={draft.conferencing}
                    onChange={(e) =>
                      setDraft({
                        ...draft,
                        conferencing: e.target.value as DraftInspectorState["conferencing"],
                        locked: { ...draft.locked, conferencing: true },
                      })
                    }
                  >
                    <option value="">No conferencing</option>
                    <option value="google_meet">Google Meet</option>
                    <option value="zoom">Zoom</option>
                    <option value="teams">Microsoft Teams</option>
                    <option value="custom">Custom video URL</option>
                  </select>
                  {draft.conferencing !== "" && (
                    <input
                      className="input mono"
                      type="url"
                      placeholder={
                        draft.conferencing === "google_meet"
                          ? "https://meet.google.com/..."
                          : draft.conferencing === "zoom"
                            ? "https://zoom.us/j/..."
                            : draft.conferencing === "teams"
                              ? "https://teams.microsoft.com/l/meetup-join/..."
                              : "https://..."
                      }
                      value={draft.meetingUrl}
                      onChange={(e) => setDraft({ ...draft, meetingUrl: e.target.value })}
                    />
                  )}
                </div>

                {/* Attendees section with recent-contact autocomplete */}
                <div className="vcal-insp-section">
                  <div className="vcal-insp-section-head">
                    <span>Attendees</span>
                    <span className="muted" style={{ fontSize: 11 }}>
                      {draft.attendees.length} {draft.attendees.length === 1 ? "guest" : "guests"}
                    </span>
                  </div>
                  {draft.attendees.length > 0 && (
                    <div className="vcal-insp-attendee-chips">
                      {draft.attendees.map((a) => (
                        <span key={a.email} className="vcal-insp-att-chip">
                          <span>{a.name ? `${a.name} (${a.email})` : a.email}</span>
                          <button
                            type="button"
                            className="vcal-nlp-chip-x"
                            onClick={() => removeDraftAttendee(a.email)}
                          >
                            &times;
                          </button>
                        </span>
                      ))}
                    </div>
                  )}
                  <div className="vcal-insp-att-input-wrap">
                    <input
                      className="input"
                      placeholder="Add attendees (email or name)"
                      value={attendeeInput}
                      onChange={(e) => setAttendeeInput(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === "Enter" || e.key === ",") {
                          if (attendeeInput.trim()) {
                            e.preventDefault();
                            const q = attendeeInput.trim().toLowerCase();
                            const suggestion = knownContacts.find(
                              (c) =>
                                !draft.attendees.some((a) => a.email === c.email) &&
                                (c.email.includes(q) || (c.name || "").toLowerCase().includes(q)),
                            );
                            if (!q.includes("@") && suggestion) {
                              addDraftAttendee(suggestion.email, suggestion.name);
                            } else {
                              addDraftAttendee(attendeeInput);
                            }
                          }
                        }
                      }}
                    />
                    {attendeeInput.trim().length > 0 && (() => {
                      const q = attendeeInput.trim().toLowerCase();
                      const matches = knownContacts
                        .filter(
                          (c) =>
                            !draft.attendees.some((a) => a.email === c.email) &&
                            (c.email.includes(q) || (c.name || "").toLowerCase().includes(q)),
                        )
                        .slice(0, 5);
                      if (matches.length === 0) return null;
                      return (
                        <div className="vcal-insp-att-suggest">
                          {matches.map((c) => (
                            <button
                              key={c.email}
                              type="button"
                              className="vcal-insp-att-opt"
                              onClick={() => addDraftAttendee(c.email, c.name)}
                            >
                              <strong>{c.name || c.email}</strong>
                              {c.name && <span className="muted">{c.email}</span>}
                            </button>
                          ))}
                        </div>
                      );
                    })()}
                  </div>
                </div>

                {/* Calendar, Busy/Free & Notes */}
                <div className="vcal-insp-section">
                  <div className="vcal-insp-section-head">
                    <span>Calendar &amp; Notes</span>
                  </div>
                  <div className="grid-2" style={{ gap: 8 }}>
                    <select
                      className="input"
                      disabled={draft.mode === "edit"}
                      value={draft.calendarId}
                      onChange={(e) => setDraft({ ...draft, calendarId: e.target.value })}
                    >
                      {allCalendars.map((c) => (
                        <option key={c.id} value={c.id}>
                          {c.name} ({c.source})
                        </option>
                      ))}
                    </select>
                    <select
                      className="input"
                      value={draft.busy}
                      onChange={(e) =>
                        setDraft({ ...draft, busy: e.target.value === "free" ? "free" : "busy" })
                      }
                    >
                      <option value="busy">Busy (blocks slots)</option>
                      <option value="free">Free</option>
                    </select>
                  </div>
                  <textarea
                    className="input"
                    rows={2}
                    placeholder="Description or agenda notes"
                    value={draft.description}
                    onChange={(e) => setDraft({ ...draft, description: e.target.value })}
                  />
                </div>
              </div>

              <div className="vcal-inspector-foot" style={{ justifyContent: "space-between" }}>
                <div style={{ display: "flex", gap: 6 }}>
                  {draft.mode === "create" && (
                    <button
                      type="button"
                      className="btn btn-sm"
                      title={`Apply event template (${keyLabel("Mod")};)`}
                      onClick={openTemplatePicker}
                    >
                      Templates
                    </button>
                  )}
                  <button
                    type="button"
                    className="btn btn-sm"
                    title="Save these details as a reusable template"
                    onClick={() => {
                      const dur = Math.max(15, hhmmToMin(draft.endTime) - hhmmToMin(draft.startTime));
                      openTemplateCreator({
                        name: draft.title.trim() || "New template",
                        title: draft.title.trim(),
                        durationMin: dur,
                        location: draft.location,
                        conferencing: draft.conferencing,
                        meetingUrl: draft.meetingUrl,
                        attendees: draft.attendees,
                        description: draft.description,
                        rrule: draft.rrule,
                        busy: draft.busy,
                        allDay: draft.allDay,
                      });
                    }}
                  >
                    Save template
                  </button>
                </div>
                <div style={{ display: "flex", gap: 6 }}>
                  <button className="btn btn-sm" type="button" onClick={() => setDraft(null)}>
                    Cancel
                  </button>
                  <button className="btn btn-sm btn-primary" type="submit" disabled={savingDraft}>
                    {savingDraft
                      ? "Saving…"
                      : draft.mode === "create"
                        ? "Create event ↵"
                        : "Save changes ↵"}
                  </button>
                </div>
              </div>
            </form>
          </aside>
        ) : inspected ? (
          <aside className="vcal-inspector">
            <div className="vcal-inspector-view">
              <div className="vcal-insp-view-head">
                <div style={{ display: "flex", alignItems: "center", gap: 8, minWidth: 0 }}>
                  <span
                    className="vcal-cal-swatch"
                    style={{ background: calById.get(inspected.calendar_id)?.color || "#14b8a6" }}
                  />
                  <strong
                    style={{
                      fontSize: 15,
                      overflow: "hidden",
                      textOverflow: "ellipsis",
                      textDecoration: inspected.status === "cancelled" ? "line-through" : undefined,
                    }}
                  >
                    {inspected.title}
                  </strong>
                </div>
                <button
                  type="button"
                  className="vcal-inspector-close"
                  title="Close (Esc)"
                  onClick={() => setInspected(null)}
                >
                  &times;
                </button>
              </div>

              <div className="vcal-inspector-scroll">
                <div className="mono muted" style={{ fontSize: 12 }}>
                  {inspected.all_day
                    ? `All day · ${new Date(inspected.start_utc * 1000).toISOString().slice(0, 10)}`
                    : `${new Date(inspected.start_utc * 1000).toLocaleString(undefined, {
                        timeZone: primaryTZ,
                        weekday: "short",
                        month: "short",
                        day: "numeric",
                        hour: "numeric",
                        minute: "2-digit",
                        hour12,
                      })} – ${formatClock(inspected.end_utc, primaryTZ, hour12)} (${shortTZLabel(primaryTZ)})`}
                </div>
                <div style={{ display: "flex", gap: 6, flexWrap: "wrap" }}>
                  <span className="badge">
                    {calById.get(inspected.calendar_id)?.name || inspected.calendar_source}
                  </span>
                  {inspected.recurring && <span className="badge">Recurring</span>}
                  {inspected.status === "cancelled" && <span className="badge">Cancelled</span>}
                  {inspected.status !== "cancelled" && inspected.rsvp_status === "needs_action" && (
                    <span className="badge badge-accent">Pending</span>
                  )}
                  {inspected.status !== "cancelled" && inspected.rsvp_status === "tentative" && (
                    <span className="badge">Maybe</span>
                  )}
                  {inspected.status !== "cancelled" && inspected.rsvp_status === "declined" && (
                    <span className="badge">Declined</span>
                  )}
                  {inspected.busy === "free" && <span className="badge">Free</span>}
                </div>
                {inspected.meeting_url && (
                  <div>
                    <a
                      href={inspected.meeting_url}
                      target="_blank"
                      rel="noopener noreferrer"
                      className="btn btn-sm btn-primary"
                      style={{ textDecoration: "none", display: "inline-flex" }}
                    >
                      Join video meeting &rarr;
                    </a>
                  </div>
                )}
                {inspected.location && (
                  <div style={{ fontSize: 13 }}>
                    <span className="muted">Location:</span> {inspected.location}
                  </div>
                )}
                {inspected.description && (
                  <p style={{ margin: 0, fontSize: 13, color: "var(--text-secondary)", whiteSpace: "pre-wrap" }}>
                    {inspected.description}
                  </p>
                )}
                {inspected.attendees && inspected.attendees.length > 0 && (
                  <div>
                    <div className="field-label">Attendees ({inspected.attendees.length})</div>
                    <div style={{ display: "flex", flexWrap: "wrap", gap: 6 }}>
                      {inspected.attendees.map((a) => (
                        <span key={a.email} className="badge">
                          {a.name || a.email} {a.rsvp ? `(${a.rsvp})` : ""}
                        </span>
                      ))}
                    </div>
                  </div>
                )}

                {/* RSVP only makes sense on someone else's invite, not on an event you organized. */}
                {inspected.status !== "cancelled" &&
                  !!inspected.organizer_email &&
                  !selfEmails.has(inspected.organizer_email.toLowerCase()) && (
                  <div
                    style={{
                      display: "flex",
                      flexDirection: "column",
                      gap: 8,
                      paddingTop: 10,
                      borderTop: "1px solid var(--border)",
                    }}
                  >
                    <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                      <span className="muted" style={{ fontSize: 12 }}>Going?</span>
                      {(["accepted", "tentative", "declined"] as const).map((st) => (
                        <button
                          key={st}
                          type="button"
                          className={`btn btn-sm ${inspected.rsvp_status === st ? "btn-primary" : ""}`}
                          onClick={() => handleRSVP(inspected, st)}
                        >
                          {st === "accepted" ? "Yes" : st === "tentative" ? "Maybe" : "No"}
                        </button>
                      ))}
                    </div>
                    {rsvpNotice && (
                      <div className="muted" style={{ fontSize: 12, lineHeight: 1.4 }}>
                        {rsvpNotice}
                      </div>
                    )}
                  </div>
                )}
              </div>

              <div className="vcal-inspector-foot" style={{ justifyContent: "space-between", flexWrap: "wrap" }}>
                <div style={{ display: "flex", gap: 6 }}>
                  {inspected.recurring && inspected.calendar_source === "native" && (
                    <button type="button" className="btn btn-sm btn-danger" onClick={() => handleDelete(inspected, true)}>
                      Delete occurrence
                    </button>
                  )}
                  <button type="button" className="btn btn-sm btn-danger" onClick={() => handleDelete(inspected, false)}>
                    {inspected.recurring ? "Delete series" : "Delete"}
                  </button>
                </div>
                <button type="button" className="btn btn-sm btn-primary" onClick={() => openEditDraft(inspected)}>
                  Edit event
                </button>
              </div>
            </div>
          </aside>
        ) : slotsMode ? (
          <SlotsRailPanel
            account={account}
            primaryTZ={primaryTZ}
            pickedSlots={pickedSlots}
            allCalendars={allCalendars}
            eventTypes={eventTypes}
            apiFetch={apiFetch}
            onClearSlots={() => setPickedSlots([])}
            onExitSlotsMode={() => setSlotsMode(false)}
            onRefreshEvents={loadCalendarData}
            onToast={flashToast}
            onError={onError}
          />
        ) : showRail ? (
          <aside className="vcal-rail">
            {/* Compact Mini-Month Calendar Picker */}
            <div className="vcal-rail-section vcal-minical">
              <div className="vcal-minical-head">
                <button
                  type="button"
                  className="vcal-minical-nav"
                  aria-label="Previous month"
                  onClick={() =>
                    setMiniMonth((m) => {
                      const d = new Date(Date.UTC(m.year, m.month - 1, 1));
                      return { year: d.getUTCFullYear(), month: d.getUTCMonth() };
                    })
                  }
                >
                  ‹
                </button>
                <strong>
                  {new Intl.DateTimeFormat(undefined, {
                    month: "short",
                    year: "numeric",
                    timeZone: "UTC",
                  }).format(new Date(Date.UTC(miniMonth.year, miniMonth.month, 15)))}
                </strong>
                <button
                  type="button"
                  className="vcal-minical-nav"
                  aria-label="Next month"
                  onClick={() =>
                    setMiniMonth((m) => {
                      const d = new Date(Date.UTC(m.year, m.month + 1, 1));
                      return { year: d.getUTCFullYear(), month: d.getUTCMonth() };
                    })
                  }
                >
                  ›
                </button>
              </div>
              <div className="vcal-minical-grid vcal-minical-dows">
                {["S", "M", "T", "W", "T", "F", "S"].map((lbl, idx) => (
                  <span key={idx}>{lbl}</span>
                ))}
              </div>
              <div className="vcal-minical-grid">
                {miniMonthDays.map((d) => {
                  const ymd = formatDayYMD(d.year, d.month, d.day);
                  const isToday = ymd === todayYMD;
                  const isOther = d.month !== miniMonth.month;
                  const inView = activeVisibleYMDSet.has(ymd);
                  const hasBusy = busyDayYMDs.has(ymd);
                  return (
                    <button
                      key={ymd}
                      type="button"
                      className={`vcal-minical-day${isOther ? " outside" : ""}${inView ? " in-view" : ""}${isToday ? " today" : ""}`}
                      onClick={() => setAnchorDate({ year: d.year, month: d.month, day: d.day })}
                    >
                      <span>{d.day}</span>
                      {hasBusy && <span className="vcal-minical-dot" />}
                    </button>
                  );
                })}
              </div>
            </div>

            {/* Upcoming / Up Next Card (Main Calendars only) */}
            {upNextEvent && !slotsMode && (
              <div className="vcal-rail-section vcal-rail-upcoming">
                <div className="vcal-rail-head">
                  <strong>Upcoming</strong>
                  <span className="vcal-upcoming-pill">
                    {upNextEvent.start_utc <= nowSec
                      ? "Now"
                      : `in ${Math.max(1, Math.round((upNextEvent.start_utc - nowSec) / 60))}m`}
                  </span>
                </div>
                <button
                  type="button"
                  className="vcal-upcoming-card"
                  onClick={() => {
                    setDraft(null);
                    setInspected(upNextEvent);
                  }}
                >
                  <div className="vcal-upcoming-title">{upNextEvent.title}</div>
                  <div className="vcal-upcoming-time mono">
                    {formatClock(upNextEvent.start_utc, primaryTZ, hour12)} –{" "}
                    {formatClock(upNextEvent.end_utc, primaryTZ, hour12)}
                  </div>
                </button>
                {upNextEvent.meeting_url && (
                  <button
                    type="button"
                    className="btn btn-primary btn-sm"
                    onClick={joinNextMeeting}
                  >
                    Join meeting <kbd className="vcal-join-kbd">V</kbd>
                  </button>
                )}
              </div>
            )}

            {/* Main Calendars (cross-account priority calendars) */}
            <div className="vcal-rail-section">
              <div className="vcal-rail-head">
                <strong title="Main Calendars block booking slots, feed Up Next & V join, and rank first in / search">
                  Main Calendars
                </strong>
                <button
                  type="button"
                  className="vcal-rail-link"
                  onClick={() => onSwitchTab("calendars")}
                >
                  Manage
                </button>
              </div>
              {mainCalendars.length === 0 ? (
                <div className="muted" style={{ fontSize: 11.5 }}>
                  Star a calendar below to make it a Main Calendar.
                </div>
              ) : (
                <div className="vcal-cal-list">
                  {mainCalendars.map((c) => {
                    const visible = !hiddenCalIds[c.id];
                    return (
                      <div key={c.id} className="vcal-cal-row">
                        <label className="vcal-cal-toggle">
                          <input
                            type="checkbox"
                            checked={visible}
                            onChange={() => toggleCalVisibility(c.id)}
                          />
                          <span className="vcal-cal-swatch" style={{ background: c.color }} />
                          <span className="vcal-cal-name" title={`${c.name} (${c.accountLabel || c.source})`}>
                            {c.name}
                          </span>
                        </label>
                        <button
                          type="button"
                          className="vcal-cal-star active"
                          disabled={togglingMainId === c.id}
                          title="Main Calendar (blocks booking slots, powers Up Next & V join). Click to remove."
                          onClick={() => toggleMainCalendar(c)}
                        >
                          ★
                        </button>
                      </div>
                    );
                  })}
                </div>
              )}

              {otherCalendars.length > 0 && (
                <>
                  <div className="vcal-rail-subhead">Other Calendars</div>
                  <div className="vcal-cal-list">
                    {otherCalendars.map((c) => {
                      const visible = !hiddenCalIds[c.id];
                      return (
                        <div key={c.id} className="vcal-cal-row">
                          <label className="vcal-cal-toggle">
                            <input
                              type="checkbox"
                              checked={visible}
                              onChange={() => toggleCalVisibility(c.id)}
                            />
                            <span className="vcal-cal-swatch" style={{ background: c.color }} />
                            <span className="vcal-cal-name" title={`${c.name} (${c.accountLabel || c.source})`}>
                              {c.name}
                            </span>
                          </label>
                          <button
                            type="button"
                            className="vcal-cal-star"
                            disabled={togglingMainId === c.id}
                            title="Promote to Main Calendar (blocks booking slots & prioritizes in Up Next, V, and / search)"
                            onClick={() => toggleMainCalendar(c)}
                          >
                            ☆
                          </button>
                        </div>
                      );
                    })}
                  </div>
                </>
              )}
              <div style={{ marginTop: 10, paddingTop: 8, borderTop: "1px solid var(--border)" }}>
                <label className="vcal-cal-toggle" style={{ fontSize: 12 }}>
                  <input
                    type="checkbox"
                    checked={calPrefs.showDeclinedEvents}
                    disabled={savingDeclinedPref}
                    onChange={(e) => void toggleShowDeclined(e.target.checked)}
                  />
                  <span>Show declined events</span>
                </label>
              </div>
            </div>

            <div className="vcal-rail-section vcal-shortcuts-box">
              <div className="vcal-rail-head">
                <strong>Shortcuts</strong>
                <button type="button" className="vcal-rail-link" onClick={openShortcutsDrawer}>
                  All (?)
                </button>
              </div>
              <div className="vcal-kbd-list">
                <div><span>New event (NLP)</span><kbd className="kbd">C</kbd></div>
                <div><span>Local Time</span><kbd className="kbd">Z</kbd></div>
                <div><span>Join next meeting</span><kbd className="kbd">V</kbd></div>
                <div><span>Search events</span><kbd className="kbd">/</kbd></div>
                <div><span>Slots overlay</span><kbd className="kbd">S</kbd></div>
                <div><span>Focus Mode</span><kbd className="kbd">0</kbd></div>
                <div><span>All shortcuts</span><kbd className="kbd">?</kbd></div>
              </div>
            </div>
          </aside>
        ) : null}
      </div>

      {/* Instant Event Search Modal ("/") — Main Calendars ranked first */}
      {searchOpen && (
        <div className="vcal-modal-backdrop" onClick={() => setSearchOpen(false)}>
          <div className="vcal-modal vcal-cmd-modal" onClick={(e) => e.stopPropagation()}>
            <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
              <input
                ref={searchInputRef}
                className="input vcal-quick-input"
                style={{ flex: 1 }}
                placeholder="Search events, attendees, locations…"
                value={searchQuery}
                onChange={(e) => {
                  setSearchQuery(e.target.value);
                  setSearchIdx(0);
                }}
                onKeyDown={(e) => {
                  if (e.key === "ArrowDown") {
                    e.preventDefault();
                    setSearchIdx((i) => Math.min(Math.max(0, searchResults.length - 1), i + 1));
                  } else if (e.key === "ArrowUp") {
                    e.preventDefault();
                    setSearchIdx((i) => Math.max(0, i - 1));
                  } else if (e.key === "Enter" && searchResults[searchIdx]) {
                    e.preventDefault();
                    jumpToEvent(searchResults[searchIdx].ev);
                  }
                }}
              />
              <button
                type="button"
                className={`btn btn-sm ${searchMainOnly ? "btn-primary" : ""}`}
                onClick={() => setSearchMainOnly((v) => !v)}
                title="Show only Main Calendars"
              >
                ★ Main only
              </button>
            </div>
            <div className="vcal-cmd-list">
              {searchResults.length === 0 ? (
                <div className="muted" style={{ padding: "12px 10px", fontSize: 12.5 }}>
                  {searchLoading ? "Searching calendars…" : "No matching events in the next 5 months."}
                </div>
              ) : (
                searchResults.map(({ ev, isMain }, idx) => {
                  const cal = calById.get(ev.calendar_id);
                  return (
                    <button
                      key={`${ev.id}-${idx}`}
                      type="button"
                      className={`vcal-search-item ${idx === searchIdx ? "active" : ""}`}
                      onMouseEnter={() => setSearchIdx(idx)}
                      onClick={() => jumpToEvent(ev)}
                    >
                      <span
                        className="vcal-cal-swatch"
                        style={{ background: cal?.color || "#14b8a6", marginTop: 3 }}
                      />
                      <div className="vcal-search-main">
                        <div className="vcal-search-title">
                          <span>{ev.title}</span>
                          {isMain && <span className="vcal-search-main-tag">★ Main</span>}
                        </div>
                        <div className="vcal-search-meta mono">
                          {ev.all_day
                            ? new Date(ev.start_utc * 1000).toISOString().slice(0, 10)
                            : new Date(ev.start_utc * 1000).toLocaleString(undefined, {
                                timeZone: primaryTZ,
                                weekday: "short",
                                month: "short",
                                day: "numeric",
                                hour: "numeric",
                                minute: "2-digit",
                                hour12,
                              })}
                          {cal ? ` · ${cal.name}` : ""}
                          {ev.location ? ` · ${ev.location}` : ""}
                        </div>
                      </div>
                    </button>
                  );
                })
              )}
            </div>
          </div>
        </div>
      )}

      {/* Local Time Picker Modal ("Z") */}
      {travelOpen && (
        <div className="vcal-modal-backdrop" onClick={() => setTravelOpen(false)}>
          <div className="vcal-modal vcal-cmd-modal" onClick={(e) => e.stopPropagation()}>
            <div className="vcal-modal-head">
              <strong>Local Time</strong>
              <span className="muted" style={{ fontSize: 11.5 }}>
                View your calendar &amp; offer Slots in another timezone
              </span>
            </div>
            <input
              ref={travelInputRef}
              className="input vcal-quick-input"
              placeholder='Search city or timezone (e.g. "London", "Tokyo", "EST", "Berlin")…'
              value={travelQuery}
              onChange={(e) => {
                setTravelQuery(e.target.value);
                setTravelIdx(0);
              }}
              onKeyDown={(e) => {
                if (e.key === "ArrowDown") {
                  e.preventDefault();
                  setTravelIdx((i) => Math.min(Math.max(0, filteredTravelZones.length - 1), i + 1));
                } else if (e.key === "ArrowUp") {
                  e.preventDefault();
                  setTravelIdx((i) => Math.max(0, i - 1));
                } else if (e.key === "Enter" && filteredTravelZones[travelIdx]) {
                  e.preventDefault();
                  selectTravelTZ(filteredTravelZones[travelIdx].tz);
                }
              }}
            />
            {travelTZ && (
              <button
                type="button"
                className="btn btn-sm"
                style={{ alignSelf: "flex-start" }}
                onClick={() => selectTravelTZ(null)}
              >
                ← Return to home ({homeTZ})
              </button>
            )}
            <div className="vcal-cmd-list">
              {filteredTravelZones.map((z, idx) => {
                const isActive = (travelTZ || homeTZ) === z.tz;
                const isHome = z.tz === homeTZ;
                return (
                  <button
                    key={z.tz}
                    type="button"
                    className={`vcal-travel-item ${idx === travelIdx ? "active" : ""}`}
                    onMouseEnter={() => setTravelIdx(idx)}
                    onClick={() => selectTravelTZ(z.tz)}
                  >
                    <div className="vcal-travel-left">
                      <strong>
                        {z.city} {isHome ? "(Home)" : ""} {isActive ? "✓" : ""}
                      </strong>
                      <span className="muted mono" style={{ fontSize: 11 }}>
                        {z.tz}
                      </span>
                    </div>
                    <div className="vcal-travel-right mono">
                      <span>{formatZoneLiveClock(z.tz, nowSec, hour12)}</span>
                      <span className="muted" style={{ fontSize: 10.5 }}>
                        {formatHourDelta(z.tz, homeTZ, nowSec)}
                      </span>
                    </div>
                  </button>
                );
              })}
            </div>
          </div>
        </div>
      )}

      {/* Searchable Keyboard Shortcuts Dialog ("?") — matches Visi Mail's multi-column Help modal */}
      {shortcutsOpen && (
        <div className="vcal-modal-backdrop vcal-help-backdrop" onClick={() => setShortcutsOpen(false)}>
          <div
            role="dialog"
            aria-modal="true"
            aria-label="Keyboard shortcuts"
            className="vcal-help"
            onClick={(e) => e.stopPropagation()}
          >
            <header className="vcal-help-head">
              <h2>Keyboard shortcuts</h2>
              <div className="vcal-help-actions">
                <input
                  ref={shortcutsInputRef}
                  className="input vcal-help-search"
                  placeholder="Filter shortcuts…"
                  value={shortcutsQuery}
                  onChange={(e) => setShortcutsQuery(e.target.value)}
                />
                <button type="button" className="btn btn-sm" onClick={() => setShortcutsOpen(false)}>
                  Close <kbd className="kbd" style={{ marginLeft: 4 }}>Esc</kbd>
                </button>
              </div>
            </header>
            <p className="muted vcal-help-intro">
              Shared with Visi Mail’s shortcut system. Dimmed entries marked “soon” are planned for upcoming releases.
            </p>
            <div className="vcal-help-grid">
              {calendarShortcutSections.map((section) => {
                const q = shortcutsQuery.trim().toLowerCase();
                const items = section.items.filter(
                  (item) =>
                    !q ||
                    item.name.toLowerCase().includes(q) ||
                    section.title.toLowerCase().includes(q) ||
                    item.keys.flat().map(keyLabel).join(" ").toLowerCase().includes(q),
                );
                if (items.length === 0) return null;
                return (
                  <section key={section.title}>
                    <h3>{section.title}</h3>
                    <ul>
                      {items.map((item) => (
                        <li key={item.name} data-state={item.state}>
                          <span>
                            {item.name}
                            {item.state !== "on" && <span className="vcal-help-tag">{item.state}</span>}
                          </span>
                          <span className="vcal-help-alts">
                            {item.keys.map((seq, i) => (
                              <span key={i} className="vcal-help-keys">
                                {seq.map((k, j) => (
                                  <kbd key={j} className="kbd">
                                    {keyLabel(k)}
                                  </kbd>
                                ))}
                              </span>
                            ))}
                          </span>
                        </li>
                      ))}
                    </ul>
                  </section>
                );
              })}
            </div>
          </div>
        </div>
      )}

      {/* Event Templates Picker & Creator Modal ("Mod+;") */}
      {templateOpen && (
        <div className="vcal-modal-backdrop" onClick={() => setTemplateOpen(false)}>
          <div className="vcal-modal vcal-cmd-modal" onClick={(e) => e.stopPropagation()}>
            {templateMode === "pick" ? (
              <>
                <div className="vcal-modal-head">
                  <strong>Event Templates</strong>
                  <div style={{ display: "flex", gap: 6 }}>
                    <button
                      type="button"
                      className="btn btn-sm btn-primary"
                      onClick={() => openTemplateCreator()}
                    >
                      + New template
                    </button>
                    <button
                      type="button"
                      className="vcal-inspector-close"
                      title="Close (Esc)"
                      onClick={() => setTemplateOpen(false)}
                    >
                      &times;
                    </button>
                  </div>
                </div>
                <input
                  ref={templateInputRef}
                  className="input vcal-quick-input"
                  placeholder="Search templates & Event Types…"
                  value={templateQuery}
                  onChange={(e) => {
                    setTemplateQuery(e.target.value);
                    setTemplateIdx(0);
                  }}
                  onKeyDown={(e) => {
                    if (e.key === "ArrowDown") {
                      e.preventDefault();
                      setTemplateIdx((i) => Math.min(Math.max(0, filteredTemplates.length - 1), i + 1));
                    } else if (e.key === "ArrowUp") {
                      e.preventDefault();
                      setTemplateIdx((i) => Math.max(0, i - 1));
                    } else if (e.key === "Enter" && filteredTemplates[templateIdx]) {
                      e.preventDefault();
                      applyTemplateToDraft(filteredTemplates[templateIdx]);
                    }
                  }}
                />
                {draft && (
                  <div className="muted" style={{ fontSize: 11.5 }}>
                    Applying a template will only fill fields you haven&apos;t modified yet.
                  </div>
                )}
                <div className="vcal-cmd-list">
                  {filteredTemplates.length === 0 ? (
                    <div className="muted" style={{ padding: "12px 10px", fontSize: 12.5 }}>
                      No templates yet. Click <strong>+ New template</strong> to save recurring event details like Coffee Chat, Workout, or Interview.
                    </div>
                  ) : (
                    filteredTemplates.map((tpl, idx) => (
                      <div
                        key={tpl.id}
                        className={`vcal-tpl-row ${idx === templateIdx ? "active" : ""}`}
                        onMouseEnter={() => setTemplateIdx(idx)}
                      >
                        <button
                          type="button"
                          className="vcal-tpl-main"
                          onClick={() => applyTemplateToDraft(tpl)}
                        >
                          <div className="vcal-tpl-title">
                            <strong>{tpl.name}</strong>
                            <span className="vcal-tpl-dur mono">{tpl.allDay ? "All day" : `${tpl.durationMin}m`}</span>
                            {tpl.fromEventType && <span className="vcal-tpl-badge">Event Type</span>}
                          </div>
                          <div className="vcal-tpl-meta">
                            {[
                              tpl.location,
                              tpl.conferencing === "google_meet"
                                ? "Google Meet"
                                : tpl.conferencing === "zoom"
                                  ? "Zoom"
                                  : tpl.conferencing === "teams"
                                    ? "Teams"
                                    : "",
                              tpl.attendees && tpl.attendees.length > 0
                                ? `${tpl.attendees.length} guest${tpl.attendees.length === 1 ? "" : "s"}`
                                : "",
                              tpl.busy === "free" ? "Free" : "",
                            ]
                              .filter(Boolean)
                              .join(" · ") || tpl.title}
                          </div>
                        </button>
                        {!tpl.fromEventType && (
                          <div className="vcal-tpl-actions">
                            <button
                              type="button"
                              className="btn btn-sm"
                              title="Edit template"
                              onClick={() => openTemplateCreator(tpl)}
                            >
                              Edit
                            </button>
                            <button
                              type="button"
                              className="vcal-inspector-close"
                              title="Delete template"
                              onClick={() => {
                                setSavedTemplates((cur) => deleteEventTemplate(cur, tpl.id));
                                flashToast(`Deleted template "${tpl.name}"`);
                              }}
                            >
                              &times;
                            </button>
                          </div>
                        )}
                      </div>
                    ))
                  )}
                </div>
              </>
            ) : (
              <form className="stack" style={{ gap: 10 }} onSubmit={saveTemplateForm}>
                <div className="vcal-modal-head">
                  <strong>{tplDraft.id ? "Edit event template" : "Create event template"}</strong>
                  <button
                    type="button"
                    className="btn btn-sm"
                    onClick={() => setTemplateMode("pick")}
                  >
                    ← Back
                  </button>
                </div>
                <div className="grid-2" style={{ gap: 8 }}>
                  <div>
                    <label className="field-label">Template name</label>
                    <input
                      className="input"
                      required
                      autoFocus
                      placeholder="e.g. Coffee Chat"
                      value={tplDraft.name}
                      onChange={(e) => setTplDraft({ ...tplDraft, name: e.target.value })}
                    />
                  </div>
                  <div>
                    <label className="field-label">Default event title</label>
                    <input
                      className="input"
                      placeholder="Same as template name"
                      value={tplDraft.title}
                      onChange={(e) => setTplDraft({ ...tplDraft, title: e.target.value })}
                    />
                  </div>
                </div>
                <div className="grid-2" style={{ gap: 8 }}>
                  <div>
                    <label className="field-label">Duration (minutes)</label>
                    <input
                      className="input mono"
                      type="number"
                      min={15}
                      max={720}
                      step={5}
                      value={tplDraft.durationMin}
                      onChange={(e) => setTplDraft({ ...tplDraft, durationMin: Number(e.target.value) || 30 })}
                    />
                  </div>
                  <div>
                    <label className="field-label">Show as</label>
                    <select
                      className="input"
                      value={tplDraft.busy}
                      onChange={(e) =>
                        setTplDraft({ ...tplDraft, busy: e.target.value === "free" ? "free" : "busy" })
                      }
                    >
                      <option value="busy">Busy (blocks slots)</option>
                      <option value="free">Free</option>
                    </select>
                  </div>
                </div>
                <div className="grid-2" style={{ gap: 8 }}>
                  <div>
                    <label className="field-label">Location</label>
                    <input
                      className="input"
                      placeholder="e.g. Blue Bottle Coffee"
                      value={tplDraft.location}
                      onChange={(e) => setTplDraft({ ...tplDraft, location: e.target.value })}
                    />
                  </div>
                  <div>
                    <label className="field-label">Conferencing</label>
                    <select
                      className="input"
                      value={tplDraft.conferencing}
                      onChange={(e) =>
                        setTplDraft({
                          ...tplDraft,
                          conferencing: e.target.value as EventTemplate["conferencing"] & string,
                        })
                      }
                    >
                      <option value="">No conferencing</option>
                      <option value="google_meet">Google Meet</option>
                      <option value="zoom">Zoom</option>
                      <option value="teams">Microsoft Teams</option>
                      <option value="custom">Custom video URL</option>
                    </select>
                  </div>
                </div>
                {tplDraft.conferencing !== "" && (
                  <div>
                    <label className="field-label">Default video link (optional)</label>
                    <input
                      className="input mono"
                      type="url"
                      placeholder="https://..."
                      value={tplDraft.meetingUrl}
                      onChange={(e) => setTplDraft({ ...tplDraft, meetingUrl: e.target.value })}
                    />
                  </div>
                )}
                <div>
                  <label className="field-label">Default attendees (comma-separated emails)</label>
                  <input
                    className="input"
                    placeholder="alex@acme.com, sarah@partner.io"
                    value={tplDraft.attendeesText}
                    onChange={(e) => setTplDraft({ ...tplDraft, attendeesText: e.target.value })}
                  />
                </div>
                <div>
                  <label className="field-label">Description / agenda</label>
                  <textarea
                    className="input"
                    rows={2}
                    placeholder="Notes or agenda pre-filled every time you use this template"
                    value={tplDraft.description}
                    onChange={(e) => setTplDraft({ ...tplDraft, description: e.target.value })}
                  />
                </div>
                <div style={{ display: "flex", justifyContent: "flex-end", gap: 8, paddingTop: 4 }}>
                  <button className="btn btn-sm" type="button" onClick={() => setTemplateMode("pick")}>
                    Cancel
                  </button>
                  <button className="btn btn-sm btn-primary" type="submit">
                    Save template
                  </button>
                </div>
              </form>
            )}
          </div>
        </div>
      )}

      {/* Command Palette Modal (Cmd+K) */}
      {cmdOpen && (
        <div className="vcal-modal-backdrop" onClick={() => setCmdOpen(false)}>
          <div className="vcal-modal vcal-cmd-modal" onClick={(e) => e.stopPropagation()}>
            <input
              ref={cmdInputRef}
              className="input vcal-quick-input"
              placeholder="Type a command…"
              value={cmdQuery}
              onChange={(e) => setCmdQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && cmdItems[0]) {
                  e.preventDefault();
                  setCmdOpen(false);
                  cmdItems[0].run();
                }
              }}
            />
            <div className="vcal-cmd-list">
              {cmdItems.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  className="vcal-cmd-item"
                  onClick={() => {
                    setCmdOpen(false);
                    item.run();
                  }}
                >
                  <span>{item.label}</span>
                  {item.kbd && <kbd className="kbd">{item.kbd}</kbd>}
                </button>
              ))}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
