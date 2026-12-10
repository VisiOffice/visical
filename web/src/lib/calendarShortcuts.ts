export interface ShortcutEntry {
  section: "Most frequently used" | "Navigation" | "Events" | "Time Travel & Slots";
  label: string;
  keys: string[];
  /** Optional separator between keys, e.g. "then" for chords like G then Y, or "or" for alternatives like U or K */
  joiner?: "then" | "or";
}

export const CALENDAR_SHORTCUTS: ShortcutEntry[] = [
  // Most frequently used
  { section: "Most frequently used", label: "Command Center", keys: ["⌘", "K"] },
  { section: "Most frequently used", label: "Create event (live NLP)", keys: ["C"] },
  { section: "Most frequently used", label: "Open next Main Calendar event", keys: ["N"] },
  { section: "Most frequently used", label: "Join video conferencing", keys: ["V"] },
  { section: "Most frequently used", label: "Copy video conferencing link", keys: ["Y", "V"], joiner: "then" },
  { section: "Most frequently used", label: "Open event location", keys: ["L"] },
  { section: "Most frequently used", label: "Copy event location", keys: ["Y", "L"], joiner: "then" },
  { section: "Most frequently used", label: "Reschedule event (NLP bar)", keys: ["R"] },
  { section: "Most frequently used", label: "Search events (Main first)", keys: ["/"] },
  { section: "Most frequently used", label: "Focus Mode (hide panels)", keys: ["0"] },
  { section: "Most frequently used", label: "Open Booking Links", keys: ["Shift", "Y"] },
  { section: "Most frequently used", label: "Open Settings", keys: ["⌘", ","] },
  { section: "Most frequently used", label: "Keyboard Shortcuts", keys: ["?"] },

  // Time Travel & Slots
  { section: "Time Travel & Slots", label: "Time Travel to another timezone", keys: ["Z"] },
  { section: "Time Travel & Slots", label: "Toggle Home / Travel timezone", keys: ["'"] },
  { section: "Time Travel & Slots", label: "Slots / Availability drag mode", keys: ["S", "A"], joiner: "or" },

  // Navigation
  { section: "Navigation", label: "Jump to today", keys: ["T"] },
  { section: "Navigation", label: "Previous period", keys: ["K", "U"], joiner: "or" },
  { section: "Navigation", label: "Next period", keys: ["J", "I"], joiner: "or" },
  { section: "Navigation", label: "Step between neighboring events", keys: ["←", "↑", "→", "↓"] },
  { section: "Navigation", label: "Day view", keys: ["D"] },
  { section: "Navigation", label: "4-day view", keys: ["4"] },
  { section: "Navigation", label: "Week (7-day) view", keys: ["W", "7"], joiner: "or" },
  { section: "Navigation", label: "Month view", keys: ["M"] },
  { section: "Navigation", label: "Toggle left sidebar", keys: ["["] },
  { section: "Navigation", label: "Toggle right panel", keys: ["]"] },

  // Events
  { section: "Events", label: "Edit selected event", keys: ["E"] },
  { section: "Events", label: "Delete selected event", keys: ["Del"] },
  { section: "Events", label: 'RSVP "Yes" (Attending)', keys: ["G", "Y"], joiner: "then" },
  { section: "Events", label: 'RSVP "Maybe"', keys: ["G", "M"], joiner: "then" },
  { section: "Events", label: 'RSVP "No" (Decline)', keys: ["G", "N"], joiner: "then" },
  { section: "Events", label: "Email attendees", keys: ["G", "E"], joiner: "then" },
];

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
