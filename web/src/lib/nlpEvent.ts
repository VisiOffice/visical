export interface ParsedQuickEvent {
  title: string;
  startUTC: number;
  endUTC: number;
  allDay: boolean;
  rrule: string;
}

const WEEKDAY_TOKENS: Record<string, number> = {
  sun: 0,
  sunday: 0,
  mon: 1,
  monday: 1,
  tue: 2,
  tues: 2,
  tuesday: 2,
  wed: 3,
  wednesday: 3,
  thu: 4,
  thur: 4,
  thurs: 4,
  thursday: 4,
  fri: 5,
  friday: 5,
  sat: 6,
  saturday: 6,
};

const MONTH_TOKENS: Record<string, number> = {
  jan: 0,
  january: 0,
  feb: 1,
  february: 1,
  mar: 2,
  march: 2,
  apr: 3,
  april: 3,
  may: 4,
  jun: 5,
  june: 5,
  jul: 6,
  july: 6,
  aug: 7,
  august: 7,
  sep: 8,
  sept: 8,
  september: 8,
  oct: 9,
  october: 9,
  nov: 10,
  november: 10,
  dec: 11,
  december: 11,
};

function parseClockToken(raw: string): { hour: number; min: number } | null {
  const m = /^(\d{1,2})(?::(\d{2}))?\s*(am|pm)?$/i.exec(raw.trim());
  if (!m) return null;
  let hour = Number(m[1]);
  const min = m[2] ? Number(m[2]) : 0;
  const ap = (m[3] || "").toLowerCase();
  if (min < 0 || min > 59 || hour < 0 || hour > 23) return null;
  if (ap === "pm" && hour < 12) hour += 12;
  if (ap === "am" && hour === 12) hour = 0;
  if (!ap && !m[2] && hour >= 1 && hour <= 7) {
    // Natural heuristic: "at 2" usually means 2 PM rather than 2 AM.
    hour += 12;
  }
  return { hour, min };
}

/**
 * Converts a local wall-clock date+time in `tz` into a UTC unix timestamp (seconds).
 * Uses Intl.DateTimeFormat offset probing so DST transitions match the target IANA zone.
 */
export function zonedWallTimeToUTC(
  year: number,
  month: number, // 0-11
  day: number,
  hour: number,
  minute: number,
  tz: string,
): number {
  const guessMs = Date.UTC(year, month, day, hour, minute, 0);
  try {
    const fmt = new Intl.DateTimeFormat("en-US", {
      timeZone: tz,
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
      hour12: false,
    });
    const toParts = (ms: number) => {
      const parts = fmt.formatToParts(new Date(ms));
      const get = (t: string) => Number(parts.find((p) => p.type === t)?.value || 0);
      const h = get("hour") === 24 ? 0 : get("hour");
      return Date.UTC(get("year"), get("month") - 1, get("day"), h, get("minute"), get("second"));
    };
    const offset1 = toParts(guessMs) - guessMs;
    const refined = guessMs - offset1;
    const offset2 = toParts(refined) - refined;
    return Math.floor((guessMs - offset2) / 1000);
  } catch {
    return Math.floor(guessMs / 1000);
  }
}

export function getZonedParts(utcSec: number, tz: string): {
  year: number;
  month: number; // 0-11
  day: number;
  hour: number;
  minute: number;
  weekday: number; // 0=Sun..6=Sat
} {
  try {
    const fmt = new Intl.DateTimeFormat("en-US", {
      timeZone: tz,
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      weekday: "short",
      hour12: false,
    });
    const parts = fmt.formatToParts(new Date(utcSec * 1000));
    const get = (t: string) => parts.find((p) => p.type === t)?.value || "";
    const h = Number(get("hour")) === 24 ? 0 : Number(get("hour"));
    const wdMap: Record<string, number> = { Sun: 0, Mon: 1, Tue: 2, Wed: 3, Thu: 4, Fri: 5, Sat: 6 };
    return {
      year: Number(get("year")),
      month: Number(get("month")) - 1,
      day: Number(get("day")),
      hour: h,
      minute: Number(get("minute")),
      weekday: wdMap[get("weekday")] ?? 0,
    };
  } catch {
    const d = new Date(utcSec * 1000);
    return {
      year: d.getUTCFullYear(),
      month: d.getUTCMonth(),
      day: d.getUTCDate(),
      hour: d.getUTCHours(),
      minute: d.getUTCMinutes(),
      weekday: d.getUTCDay(),
    };
  }
}

/**
 * Parses Vimcal-style quick-create strings such as:
 * - "Coffee with Alex tomorrow 2pm 45m"
 * - "Standup Thu 9:30am-10am weekly"
 * - "Dentist Dec 18 10:30am 1h"
 * - "All hands daily 9am 30m"
 */
export function parseQuickEventInput(raw: string, tz: string, anchorDate?: Date): ParsedQuickEvent {
  const nowSec = Math.floor((anchorDate || new Date()).getTime() / 1000);
  const nowP = getZonedParts(nowSec, tz);

  let text = raw.trim();
  let year = nowP.year;
  let month = nowP.month;
  let day = nowP.day;
  let startHour = Math.min(22, nowP.hour + 1);
  let startMin = 0;
  let durationMin = 30;
  let explicitEnd: { hour: number; min: number } | null = null;
  let allDay = false;
  let rrule = "";

  // 1. Recurrence keywords
  const recMatch = /\b(every\s+day|daily|every\s+week|weekly|every\s+weekday|weekdays|monthly)\b/i.exec(text);
  if (recMatch) {
    const kw = recMatch[1].toLowerCase().replace(/\s+/g, " ");
    if (kw === "daily" || kw === "every day") rrule = "FREQ=DAILY";
    else if (kw === "weekly" || kw === "every week") rrule = "FREQ=WEEKLY";
    else if (kw === "weekdays" || kw === "every weekday") rrule = "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR";
    else if (kw === "monthly") rrule = "FREQ=MONTHLY";
    text = text.replace(recMatch[0], " ");
  }

  // 2. All-day keyword
  if (/\ball[\s-]?day\b/i.test(text)) {
    allDay = true;
    text = text.replace(/\ball[\s-]?day\b/i, " ");
  }

  // 3. Explicit duration token (e.g. "45m", "1.5h", "2h", "90min")
  const durMatch = /\b(\d+(?:\.\d+)?)\s*(h|hr|hrs|hour|hours|m|min|mins|minutes)\b/i.exec(text);
  if (durMatch) {
    const val = parseFloat(durMatch[1]);
    const unit = durMatch[2].toLowerCase();
    durationMin = unit.startsWith("h") ? Math.round(val * 60) : Math.round(val);
    if (durationMin < 15) durationMin = 15;
    text = text.replace(durMatch[0], " ");
  }

  // 4. Time range (e.g. "2pm-3:30pm" or "10:00 - 11:00")
  const rangeMatch = /\b(\d{1,2}(?::\d{2})?\s*(?:am|pm)?)\s*[-–]\s*(\d{1,2}(?::\d{2})?\s*(?:am|pm)?)\b/i.exec(text);
  if (rangeMatch) {
    const a = parseClockToken(rangeMatch[1]);
    const b = parseClockToken(rangeMatch[2]);
    if (a && b) {
      startHour = a.hour;
      startMin = a.min;
      explicitEnd = b;
      text = text.replace(rangeMatch[0], " ");
    }
  } else {
    // Single time token (e.g. "at 2pm", "9:30am", "14:00")
    const timeMatch = /(?:\bat\s+)?\b(\d{1,2}(?::\d{2})?\s*(?:am|pm)|\d{1,2}:\d{2})\b/i.exec(text);
    if (timeMatch) {
      const parsed = parseClockToken(timeMatch[1]);
      if (parsed) {
        startHour = parsed.hour;
        startMin = parsed.min;
        text = text.replace(timeMatch[0], " ");
      }
    }
  }

  // 5. Date tokens: today, tomorrow, Month Day ("Dec 18"), or weekday ("Thu", "next fri")
  if (/\btomorrow\b|\btmrw\b/i.test(text)) {
    const d = new Date(Date.UTC(year, month, day + 1));
    year = d.getUTCFullYear();
    month = d.getUTCMonth();
    day = d.getUTCDate();
    text = text.replace(/\b(?:tomorrow|tmrw)\b/i, " ");
  } else if (/\btoday\b/i.test(text)) {
    text = text.replace(/\btoday\b/i, " ");
  } else {
    const mdMatch = /\b(jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|jun(?:e)?|jul(?:y)?|aug(?:ust)?|sep(?:t|tember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)\s+(\d{1,2})(?:st|nd|rd|th)?\b/i.exec(text);
    if (mdMatch) {
      const mIdx = MONTH_TOKENS[mdMatch[1].toLowerCase()];
      const dNum = Number(mdMatch[2]);
      if (mIdx !== undefined && dNum >= 1 && dNum <= 31) {
        month = mIdx;
        day = dNum;
        if (month < nowP.month || (month === nowP.month && day < nowP.day)) {
          year = nowP.year + 1;
        }
        text = text.replace(mdMatch[0], " ");
      }
    } else {
      const wdMatch = /\b(next\s+)?(sun(?:day)?|mon(?:day)?|tue(?:s|sday)?|wed(?:nesday)?|thu(?:r|rs|rsday)?|fri(?:day)?|sat(?:urday)?)\b/i.exec(text);
      if (wdMatch) {
        const targetWd = WEEKDAY_TOKENS[wdMatch[2].toLowerCase()];
        if (targetWd !== undefined) {
          let delta = (targetWd - nowP.weekday + 7) % 7;
          if (delta === 0 && wdMatch[1]) delta = 7;
          const d = new Date(Date.UTC(year, month, day + delta));
          year = d.getUTCFullYear();
          month = d.getUTCMonth();
          day = d.getUTCDate();
          text = text.replace(wdMatch[0], " ");
        }
      }
    }
  }

  const title = text.replace(/\s+/g, " ").replace(/^[-–,:]+\s*|\s*[-–,:]+$/g, "").trim() || "New event";

  if (allDay) {
    const startUTC = Date.UTC(year, month, day, 0, 0, 0) / 1000;
    const endUTC = Date.UTC(year, month, day + 1, 0, 0, 0) / 1000;
    return { title, startUTC, endUTC, allDay: true, rrule };
  }

  const startUTC = zonedWallTimeToUTC(year, month, day, startHour, startMin, tz);
  let endUTC = startUTC + durationMin * 60;
  if (explicitEnd) {
    const candidate = zonedWallTimeToUTC(year, month, day, explicitEnd.hour, explicitEnd.min, tz);
    if (candidate > startUTC) {
      endUTC = candidate;
    }
  }

  return { title, startUTC, endUTC, allDay: false, rrule };
}
