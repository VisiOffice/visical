import type { WorkspaceEventType } from "./types";
import type { NLPContact } from "./nlpEvent";

export interface EventTemplate {
  id: string;
  name: string;
  title: string;
  durationMin: number;
  calendarId?: string;
  location?: string;
  conferencing?: "" | "google_meet" | "zoom" | "teams" | "custom";
  meetingUrl?: string;
  attendees?: NLPContact[];
  description?: string;
  rrule?: string;
  busy?: "busy" | "free";
  allDay?: boolean;
  /** True when derived dynamically from a VisiCal Event Type rather than user-saved template. */
  fromEventType?: boolean;
}

const STORAGE_KEY = "visical-event-templates";

export function loadEventTemplates(): EventTemplate[] {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter(
      (x): x is EventTemplate =>
        Boolean(x && typeof x.id === "string" && typeof x.name === "string" && typeof x.title === "string"),
    );
  } catch {
    return [];
  }
}

export function saveEventTemplate(
  list: EventTemplate[],
  item: Omit<EventTemplate, "id" | "fromEventType"> & { id?: string },
): EventTemplate[] {
  const clean: EventTemplate = {
    id: item.id || `tpl_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 7)}`,
    name: item.name.trim() || item.title.trim() || "Untitled template",
    title: item.title.trim() || item.name.trim() || "New event",
    durationMin: Math.max(15, Math.min(720, Math.round(item.durationMin || 30))),
    calendarId: item.calendarId || undefined,
    location: item.location?.trim() || "",
    conferencing: item.conferencing || "",
    meetingUrl: item.meetingUrl?.trim() || "",
    attendees: (item.attendees || []).filter((a) => a.email && a.email.includes("@")),
    description: item.description?.trim() || "",
    rrule: item.rrule || "",
    busy: item.busy === "free" ? "free" : "busy",
    allDay: Boolean(item.allDay),
  };

  const exists = list.some((t) => t.id === clean.id);
  const next = exists ? list.map((t) => (t.id === clean.id ? clean : t)) : [clean, ...list];
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
  } catch {}
  return next;
}

export function deleteEventTemplate(list: EventTemplate[], id: string): EventTemplate[] {
  const next = list.filter((t) => t.id !== id);
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
  } catch {}
  return next;
}

export function eventTypeToTemplate(et: WorkspaceEventType): EventTemplate {
  let conferencing: EventTemplate["conferencing"] = "";
  let location = "";
  let meetingUrl = "";

  const kind = (et.location_type || "").toLowerCase();
  const val = (et.location_value || "").trim();
  if (kind === "google_meet") {
    conferencing = "google_meet";
    if (/^https?:\/\//i.test(val)) meetingUrl = val;
  } else if (kind === "teams") {
    conferencing = "teams";
    if (/^https?:\/\//i.test(val)) meetingUrl = val;
  } else if (kind === "zoom" || val.toLowerCase().includes("zoom.us")) {
    conferencing = "zoom";
    if (/^https?:\/\//i.test(val)) meetingUrl = val;
  } else if (/^https?:\/\//i.test(val)) {
    conferencing = "custom";
    meetingUrl = val;
  } else if (val) {
    location = val;
  }

  return {
    id: `et:${et.id}`,
    name: et.name,
    title: et.name,
    durationMin: et.duration_min || 30,
    location,
    conferencing,
    meetingUrl,
    description: et.description || "",
    busy: "busy",
    allDay: false,
    fromEventType: true,
  };
}
