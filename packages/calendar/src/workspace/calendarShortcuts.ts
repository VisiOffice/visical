// Calendar keyboard map — mirrors Visi Mail's shortcuts.ts schema (on / soon / browser,
// Mod -> ⌘ on Mac / Ctrl elsewhere) so VisiCal and Visi Mail share one unified sheet.

export type ShortcutState = "on" | "soon" | "browser";

export interface Shortcut {
  name: string;
  /** Alternatives, each a sequence of keys. "Mod" is ⌘ on a Mac and Ctrl elsewhere. */
  keys: string[][];
  state: ShortcutState;
}

const on = (name: string, ...keys: string[][]): Shortcut => ({ name, keys, state: "on" });
const soon = (name: string, ...keys: string[][]): Shortcut => ({ name, keys, state: "soon" });

export const calendarShortcutSections: { title: string; items: Shortcut[] }[] = [
  {
    title: "Actions",
    items: [
      on("Command palette", ["Mod", "K"]),
      on("Search events (Main first)", ["/"]),
      on("Keyboard shortcuts", ["?"]),
      on("Create event (live NLP)", ["C"]),
      on("Open next Main Calendar event", ["N"]),
      on("Join video conferencing", ["V"]),
      on("Copy video conferencing link", ["Y", "V"]),
      on("Open event location", ["L"]),
      on("Copy event location", ["Y", "L"]),
      on("Focus Mode (hide panels)", ["0"]),
      on("Open Booking Links", ["Shift", "Y"]),
      on("Open Settings", ["Mod", ","]),
      on("Event templates (use or create)", ["Mod", ";"]),
      soon("Meet With (team overlay)", ["Mod", "J"]),
      soon("Flash shortcuts", ["F"]),
    ],
  },
  {
    title: "Local Time & Slots",
    items: [
      on("View in another Local Time", ["Z"]),
      on("Toggle Home / Local Time", ["'"]),
      on("Slots / Availability drag mode", ["S"], ["A"]),
    ],
  },
  {
    title: "Navigation",
    items: [
      on("Jump to today", ["T"]),
      on("Next / previous period", ["J"], ["K"]),
      on("Next / previous period (alt)", ["I"], ["U"]),
      on("Step between neighboring events", ["←"], ["↑"], ["→"], ["↓"]),
      on("Day view", ["D"]),
      on("4-day view", ["4"]),
      on("Week (7-day) view", ["W"], ["7"]),
      on("Month view", ["M"]),
      on("Toggle left sidebar", ["["]),
      on("Toggle right panel", ["]"]),
      on("Close panel / modal", ["Esc"]),
    ],
  },
  {
    title: "Events",
    items: [
      on("Edit selected event", ["E"]),
      on("Reschedule event (NLP bar)", ["R"]),
      on("Delete selected event", ["Delete"]),
      on('RSVP "Yes" (Attending)', ["G", "Y"]),
      on('RSVP "Maybe"', ["G", "M"]),
      on('RSVP "No" (Decline)', ["G", "N"]),
      on("Email attendees", ["G", "E"]),
    ],
  },
];

const mac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform);

/** How a key is shown on this computer (matches vmail/web/src/shortcuts.ts). */
export function keyLabel(key: string): string {
  if (key === "Mod") return mac ? "⌘" : "Ctrl";
  return key;
}

export interface TravelZoneOption {
  tz: string;
  city: string;
  searchText: string;
}

const POPULAR_CITIES: Array<{ tz: string; city: string; aliases: string }> = [
  { tz: "America/Los_Angeles", city: "San Francisco / Los Angeles", aliases: "pt pst pdt pacific sf la seattle" },
  { tz: "America/Denver", city: "Denver / Salt Lake City", aliases: "mt mst mdt mountain" },
  { tz: "America/Chicago", city: "Chicago / Austin / Dallas", aliases: "ct cst cdt central" },
  { tz: "America/New_York", city: "New York / Miami / Toronto", aliases: "et est edt eastern nyc boston" },
  { tz: "America/Sao_Paulo", city: "São Paulo", aliases: "brt brazil" },
  { tz: "UTC", city: "UTC / Universal Time", aliases: "gmt zulu" },
  { tz: "Europe/London", city: "London / Dublin", aliases: "gmt bst uk england" },
  { tz: "Europe/Paris", city: "Paris / Madrid / Amsterdam", aliases: "cet cest europe" },
  { tz: "Europe/Berlin", city: "Berlin / Zurich / Munich", aliases: "cet cest germany" },
  { tz: "Asia/Dubai", city: "Dubai / Abu Dhabi", aliases: "gst uae" },
  { tz: "Asia/Kolkata", city: "Mumbai / Bengaluru / Delhi", aliases: "ist india" },
  { tz: "Asia/Singapore", city: "Singapore / Hong Kong", aliases: "sgt hkt" },
  { tz: "Asia/Tokyo", city: "Tokyo / Seoul", aliases: "jst kst japan" },
  { tz: "Australia/Sydney", city: "Sydney / Melbourne", aliases: "aest aedt australia" },
  { tz: "Pacific/Auckland", city: "Auckland", aliases: "nzst nzdt new zealand" },
];

let cachedZones: TravelZoneOption[] | null = null;

export function getAllTravelZones(): TravelZoneOption[] {
  if (cachedZones) return cachedZones;
  const out: TravelZoneOption[] = [];
  const seen = new Set<string>();

  for (const p of POPULAR_CITIES) {
    seen.add(p.tz);
    out.push({
      tz: p.tz,
      city: p.city,
      searchText: `${p.city} ${p.tz} ${p.aliases}`.toLowerCase(),
    });
  }

  try {
    const intl = Intl as unknown as { supportedValuesOf?: (key: string) => string[] };
    const supported = intl.supportedValuesOf ? intl.supportedValuesOf("timeZone") : [];
    for (const tz of supported) {
      if (seen.has(tz)) continue;
      seen.add(tz);
      const city = tz.split("/").slice(1).join(" · ").replace(/_/g, " ") || tz;
      out.push({
        tz,
        city,
        searchText: `${city} ${tz}`.toLowerCase(),
      });
    }
  } catch {
    // Fallback to popular list only.
  }

  cachedZones = out;
  return out;
}

export function formatZoneLiveClock(tz: string, nowSec: number, hour12: boolean): string {
  try {
    return new Intl.DateTimeFormat(undefined, {
      timeZone: tz,
      hour: "numeric",
      minute: "2-digit",
      hour12,
      timeZoneName: "short",
    }).format(new Date(nowSec * 1000));
  } catch {
    return tz;
  }
}

export function formatHourDelta(targetTZ: string, homeTZ: string, nowSec: number): string {
  try {
    const offsetOf = (tz: string) => {
      const parts = new Intl.DateTimeFormat("en-US", {
        timeZone: tz,
        year: "numeric",
        month: "2-digit",
        day: "2-digit",
        hour: "2-digit",
        minute: "2-digit",
        hour12: false,
      }).formatToParts(new Date(nowSec * 1000));
      const g = (t: string) => Number(parts.find((p) => p.type === t)?.value || 0);
      const h = g("hour") === 24 ? 0 : g("hour");
      return Date.UTC(g("year"), g("month") - 1, g("day"), h, g("minute"));
    };
    const diffMin = Math.round((offsetOf(targetTZ) - offsetOf(homeTZ)) / 60000);
    if (diffMin === 0) return "Same as home";
    const sign = diffMin > 0 ? "+" : "-";
    const abs = Math.abs(diffMin);
    const hrs = Math.floor(abs / 60);
    const mins = abs % 60;
    return mins > 0 ? `${sign}${hrs}h ${mins}m` : `${sign}${hrs}h`;
  } catch {
    return "";
  }
}
