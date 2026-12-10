export type NLPTokenKind =
  | "date"
  | "time"
  | "duration"
  | "timezone"
  | "recurrence"
  | "location"
  | "conferencing"
  | "attendee"
  | "allday";

export interface NLPToken {
  id: string;
  kind: NLPTokenKind;
  raw: string;
  label: string;
}

export interface NLPContact {
  name?: string;
  email: string;
}

export interface ParseQuickOptions {
  anchorDate?: Date;
  /** Default YYYY-MM-DD when user clicked/dragged a specific day on the calendar grid. */
  baseDateYMD?: string;
  /** Default start time in minutes from midnight (0-1439) when anchored from a grid click/drag. */
  baseStartMin?: number;
  /** Default end time in minutes from midnight (0-1440) when anchored from a grid click/drag. */
  baseEndMin?: number;
  /** Token IDs explicitly dismissed by the user ("keep as text"). */
  ignoredTokenIds?: ReadonlySet<string>;
  /** Known contacts (from recent events) used to resolve "with Alex" -> email. */
  knownContacts?: readonly NLPContact[];
}

export interface ParsedQuickEvent {
  title: string;
  startUTC: number;
  endUTC: number;
  allDay: boolean;
  rrule: string;
  /** Effective IANA timezone used to interpret wall time (inline TZ if given, else defaultTZ). */
  timezone: string;
  location: string;
  conferencing: "" | "google_meet" | "zoom" | "teams";
  attendees: NLPContact[];
  tokens: NLPToken[];
  hasDate: boolean;
  hasTime: boolean;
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

const WEEKDAY_ICS: Record<number, string> = {
  0: "SU",
  1: "MO",
  2: "TU",
  3: "WE",
  4: "TH",
  5: "FR",
  6: "SA",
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

const TZ_ALIASES: Record<string, { iana: string; short: string }> = {
  pt: { iana: "America/Los_Angeles", short: "PT" },
  pst: { iana: "America/Los_Angeles", short: "PST" },
  pdt: { iana: "America/Los_Angeles", short: "PDT" },
  pacific: { iana: "America/Los_Angeles", short: "PT" },
  mt: { iana: "America/Denver", short: "MT" },
  mst: { iana: "America/Denver", short: "MST" },
  mdt: { iana: "America/Denver", short: "MDT" },
  mountain: { iana: "America/Denver", short: "MT" },
  ct: { iana: "America/Chicago", short: "CT" },
  cst: { iana: "America/Chicago", short: "CST" },
  cdt: { iana: "America/Chicago", short: "CDT" },
  central: { iana: "America/Chicago", short: "CT" },
  et: { iana: "America/New_York", short: "ET" },
  est: { iana: "America/New_York", short: "EST" },
  edt: { iana: "America/New_York", short: "EDT" },
  eastern: { iana: "America/New_York", short: "ET" },
  utc: { iana: "UTC", short: "UTC" },
  gmt: { iana: "UTC", short: "GMT" },
  bst: { iana: "Europe/London", short: "BST" },
  london: { iana: "Europe/London", short: "London" },
  cet: { iana: "Europe/Berlin", short: "CET" },
  cest: { iana: "Europe/Berlin", short: "CEST" },
  berlin: { iana: "Europe/Berlin", short: "Berlin" },
  paris: { iana: "Europe/Paris", short: "Paris" },
  ist: { iana: "Asia/Kolkata", short: "IST" },
  dubai: { iana: "Asia/Dubai", short: "Dubai" },
  sgt: { iana: "Asia/Singapore", short: "SGT" },
  singapore: { iana: "Asia/Singapore", short: "SGT" },
  jst: { iana: "Asia/Tokyo", short: "JST" },
  tokyo: { iana: "Asia/Tokyo", short: "Tokyo" },
  aest: { iana: "Australia/Sydney", short: "AEST" },
  aedt: { iana: "Australia/Sydney", short: "AEDT" },
  sydney: { iana: "Australia/Sydney", short: "Sydney" },
};

function parseClockToken(
  raw: string,
  fallbackMeridiem?: "am" | "pm",
): { hour: number; min: number; meridiem?: "am" | "pm" } | null {
  const lower = raw.trim().toLowerCase();
  if (lower === "noon") return { hour: 12, min: 0, meridiem: "pm" };
  if (lower === "midnight") return { hour: 0, min: 0, meridiem: "am" };

  const m = /^(\d{1,2})(?::(\d{2}))?\s*(am|pm)?$/i.exec(lower);
  if (!m) return null;
  let hour = Number(m[1]);
  const min = m[2] ? Number(m[2]) : 0;
  const ap = ((m[3] || fallbackMeridiem || "") as "" | "am" | "pm").toLowerCase() as "" | "am" | "pm";
  if (min < 0 || min > 59 || hour < 0 || hour > 23) return null;
  if (ap === "pm" && hour < 12) hour += 12;
  if (ap === "am" && hour === 12) hour = 0;
  if (!ap && !m[2] && hour >= 1 && hour <= 7) {
    // Natural heuristic: "at 2" usually means 2 PM rather than 2 AM.
    hour += 12;
  }
  return { hour, min, meridiem: ap || undefined };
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

function formatDateChip(year: number, month: number, day: number): string {
  try {
    return new Intl.DateTimeFormat(undefined, {
      weekday: "short",
      month: "short",
      day: "numeric",
      timeZone: "UTC",
    }).format(new Date(Date.UTC(year, month, day, 12)));
  } catch {
    return `${year}-${month + 1}-${day}`;
  }
}

function formatClockLabel(hour: number, min: number): string {
  const h12 = hour % 12 || 12;
  const suffix = hour >= 12 ? "PM" : "AM";
  return min === 0 ? `${h12} ${suffix}` : `${h12}:${String(min).padStart(2, "0")} ${suffix}`;
}

/**
 * Parses Vimcal-style natural language event strings with 0ms client-side latency:
 * - "Coffee with sarah@partner.io tomorrow 2pm 45m at Blue Bottle zoom"
 * - "Standup every weekday 9:30am-10am EST google meet"
 * - "Dentist Dec 18 10:30am 1h @Downtown Dental"
 * - "Design review next fri 2-3pm PT with Alex"
 *
 * Returns structured fields AND matched tokens so the UI can show interactive
 * "keep as text" chips for zero false-positive frustration.
 */
export function parseQuickEventInput(
  raw: string,
  defaultTZ: string,
  options?: ParseQuickOptions | Date,
): ParsedQuickEvent {
  // Backward-compatible support if caller passes a Date as 3rd arg.
  const opts: ParseQuickOptions = options instanceof Date ? { anchorDate: options } : options || {};
  const ignored = opts.ignoredTokenIds || new Set<string>();
  const knownContacts = opts.knownContacts || [];

  const nowSec = Math.floor((opts.anchorDate || new Date()).getTime() / 1000);
  const nowP = getZonedParts(nowSec, defaultTZ);

  let year = nowP.year;
  let month = nowP.month;
  let day = nowP.day;
  if (opts.baseDateYMD) {
    const parts = opts.baseDateYMD.split("-").map(Number);
    if (parts.length === 3 && !parts.some(Number.isNaN)) {
      year = parts[0];
      month = parts[1] - 1;
      day = parts[2];
    }
  }

  let startHour =
    opts.baseStartMin !== undefined
      ? Math.floor(opts.baseStartMin / 60)
      : nowP.minute < 30
        ? nowP.hour
        : Math.min(23, nowP.hour + 1);
  let startMin =
    opts.baseStartMin !== undefined ? opts.baseStartMin % 60 : nowP.minute < 30 ? 30 : 0;
  let durationMin =
    opts.baseStartMin !== undefined && opts.baseEndMin !== undefined && opts.baseEndMin > opts.baseStartMin
      ? opts.baseEndMin - opts.baseStartMin
      : 30;

  let explicitEnd: { hour: number; min: number } | null = null;
  let allDay = false;
  let rrule = "";
  let effectiveTZ = defaultTZ;
  let location = "";
  let conferencing: "" | "google_meet" | "zoom" | "teams" = "";
  const attendees: NLPContact[] = [];
  const tokens: NLPToken[] = [];
  let hasDate = false;
  let hasTime = false;

  let text = raw.trim();

  const tryConsume = (
    kind: NLPTokenKind,
    matchText: string,
    label: string,
    idSuffix?: string,
  ): boolean => {
    const id = `${kind}:${(idSuffix || matchText).trim().toLowerCase()}`;
    if (ignored.has(id)) return false;
    tokens.push({ id, kind, raw: matchText.trim(), label });
    return true;
  };

  // 1. Explicit attendee emails (e.g. "with sarah@partner.io" or "alex@acme.com")
  const emailRe = /(?:^|\s)(?:(?:with|w\/)\s+)?([a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,})\b/g;
  const emailMatches = Array.from(text.matchAll(emailRe));
  for (const em of emailMatches) {
    const full = em[0];
    const email = em[1].toLowerCase();
    if (tryConsume("attendee", full.trim(), email, email)) {
      if (!attendees.some((a) => a.email.toLowerCase() === email)) {
        const known = knownContacts.find((c) => c.email.toLowerCase() === email);
        attendees.push({ name: known?.name, email });
      }
      text = text.replace(full, " ");
    }
  }

  // 2. Known contact name resolution ("with Alex" / "w/ Sarah Chen" when found in recent contacts)
  if (knownContacts.length > 0) {
    const withNameRe = /\b(?:with|w\/)\s+([A-Z][a-z]+(?:\s+[A-Z][a-z]+)?)\b/g;
    for (const wm of Array.from(text.matchAll(withNameRe))) {
      const candidate = wm[1].trim().toLowerCase();
      const matched = knownContacts.find((c) => {
        const n = (c.name || "").trim().toLowerCase();
        if (!n) return false;
        return n === candidate || n.split(/\s+/)[0] === candidate;
      });
      if (matched && !attendees.some((a) => a.email.toLowerCase() === matched.email.toLowerCase())) {
        if (tryConsume("attendee", wm[0], matched.name || matched.email, matched.email)) {
          attendees.push({ name: matched.name, email: matched.email });
          // Keep "with Name" in title if removing would leave title empty; otherwise keep title natural ("Coffee with Alex")
          // Only strip if the user explicitly wrote "w/ Name" shorthand.
          if (/^w\//i.test(wm[0])) {
            text = text.replace(wm[0], " ");
          }
        }
      }
    }
  }

  // 3. Conferencing keywords ("google meet", "gmeet", "zoom", "ms teams", "on meet", "via teams")
  const confRe =
    /\b(?:(?:on|via)\s+)?(google\s+meet|gmeet|zoom|microsoft\s+teams|ms\s+teams)\b|\b(?:on|via)\s+(meet|teams)\b/i;
  const confMatch = confRe.exec(text);
  if (confMatch) {
    const rawConf = (confMatch[1] || confMatch[2] || "").toLowerCase().replace(/\s+/g, " ");
    let kindVal: "google_meet" | "zoom" | "teams" = "google_meet";
    let lbl = "Google Meet";
    if (rawConf.includes("zoom")) {
      kindVal = "zoom";
      lbl = "Zoom";
    } else if (rawConf.includes("teams")) {
      kindVal = "teams";
      lbl = "Microsoft Teams";
    }
    if (tryConsume("conferencing", confMatch[0], lbl, kindVal)) {
      conferencing = kindVal;
      text = text.replace(confMatch[0], " ");
    }
  }

  // 4. Recurrence keywords ("every 2 weeks", "every tue", "every weekday", "daily", "weekly", "monthly", "yearly")
  const recBiweekly = /\b(every\s+2\s+weeks|bi-?weekly)\b/i.exec(text);
  const recDayOfWeek =
    /\bevery\s+(sun(?:day)?|mon(?:day)?|tue(?:s|sday)?|wed(?:nesday)?|thu(?:r|rs|rsday)?|fri(?:day)?|sat(?:urday)?)\b/i.exec(
      text,
    );
  const recBasic =
    /\b(every\s+day|daily|every\s+weekday|weekdays|every\s+week|weekly|every\s+month|monthly|every\s+year|yearly|annually)\b/i.exec(
      text,
    );

  if (recBiweekly) {
    if (tryConsume("recurrence", recBiweekly[0], "Every 2 weeks", "biweekly")) {
      rrule = "FREQ=WEEKLY;INTERVAL=2";
      text = text.replace(recBiweekly[0], " ");
    }
  } else if (recDayOfWeek) {
    const wdNum = WEEKDAY_TOKENS[recDayOfWeek[1].toLowerCase()];
    if (wdNum !== undefined && tryConsume("recurrence", recDayOfWeek[0], `Weekly (${WEEKDAY_ICS[wdNum]})`, `every-${wdNum}`)) {
      rrule = `FREQ=WEEKLY;BYDAY=${WEEKDAY_ICS[wdNum]}`;
      // Also align the initial occurrence date to that upcoming weekday if no explicit date given later.
      const delta = (wdNum - nowP.weekday + 7) % 7;
      const d = new Date(Date.UTC(nowP.year, nowP.month, nowP.day + delta));
      year = d.getUTCFullYear();
      month = d.getUTCMonth();
      day = d.getUTCDate();
      hasDate = true;
      text = text.replace(recDayOfWeek[0], " ");
    }
  } else if (recBasic) {
    const kw = recBasic[1].toLowerCase().replace(/\s+/g, " ");
    let rule = "";
    let lbl = "";
    if (kw === "daily" || kw === "every day") {
      rule = "FREQ=DAILY";
      lbl = "Daily";
    } else if (kw === "weekdays" || kw === "every weekday") {
      rule = "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR";
      lbl = "Weekdays";
    } else if (kw === "weekly" || kw === "every week") {
      rule = "FREQ=WEEKLY";
      lbl = "Weekly";
    } else if (kw === "monthly" || kw === "every month") {
      rule = "FREQ=MONTHLY";
      lbl = "Monthly";
    } else if (kw === "yearly" || kw === "every year" || kw === "annually") {
      rule = "FREQ=YEARLY";
      lbl = "Yearly";
    }
    if (rule && tryConsume("recurrence", recBasic[0], lbl, rule)) {
      rrule = rule;
      text = text.replace(recBasic[0], " ");
    }
  }

  // 5. All-day keyword
  const allDayMatch = /\ball[\s-]?day\b/i.exec(text);
  if (allDayMatch && tryConsume("allday", allDayMatch[0], "All day", "allday")) {
    allDay = true;
    text = text.replace(allDayMatch[0], " ");
  }

  // 6. Explicit duration token (e.g. "for 45m", "1.5h", "2h", "90min")
  const durMatch = /\b(?:for\s+)?(\d+(?:\.\d+)?)\s*(h|hr|hrs|hour|hours|m|min|mins|minutes)\b/i.exec(text);
  if (durMatch) {
    const val = parseFloat(durMatch[1]);
    const unit = durMatch[2].toLowerCase();
    const mins = Math.max(15, unit.startsWith("h") ? Math.round(val * 60) : Math.round(val));
    const lbl = mins >= 60 && mins % 60 === 0 ? `${mins / 60}h` : `${mins}m`;
    if (tryConsume("duration", durMatch[0], lbl, `${mins}m`)) {
      durationMin = mins;
      text = text.replace(durMatch[0], " ");
    }
  }

  // 7. Time range ("2-3pm", "2pm-3:30pm", "10:00 to 11:00") or single time ("at 2pm", "9:30am", "14:00", "noon")
  const tzKeys = Object.keys(TZ_ALIASES).join("|");
  const rangeRe = new RegExp(
    `(?:\\b(?:at|from)\\s+)?\\b(\\d{1,2}(?::\\d{2})?\\s*(?:am|pm)?|noon|midnight)\\s*(?:[-–]|\\bto\\b)\\s*(\\d{1,2}(?::\\d{2})?\\s*(?:am|pm)?|noon|midnight)(?:\\s+(${tzKeys}))?\\b`,
    "i",
  );
  const singleTimeRe = new RegExp(
    `(?:\\bat\\s+)?\\b((?:\\d{1,2}(?::\\d{2})?\\s*(?:am|pm))|(?:\\d{1,2}:\\d{2})|noon|midnight)(?:\\s+(${tzKeys}))?\\b`,
    "i",
  );

  const rangeMatch = rangeRe.exec(text);
  if (rangeMatch) {
    const endParsed = parseClockToken(rangeMatch[2]);
    // If start omitted am/pm (like "2-3pm"), inherit end's am/pm when sensible.
    const startParsed = parseClockToken(rangeMatch[1], endParsed?.meridiem);
    if (startParsed && endParsed) {
      const label = `${formatClockLabel(startParsed.hour, startParsed.min)} – ${formatClockLabel(endParsed.hour, endParsed.min)}`;
      if (tryConsume("time", rangeMatch[0], label, `${startParsed.hour}:${startParsed.min}-${endParsed.hour}:${endParsed.min}`)) {
        startHour = startParsed.hour;
        startMin = startParsed.min;
        explicitEnd = { hour: endParsed.hour, min: endParsed.min };
        hasTime = true;
        if (rangeMatch[3]) {
          const tzInfo = TZ_ALIASES[rangeMatch[3].toLowerCase()];
          if (tzInfo && tryConsume("timezone", rangeMatch[3], tzInfo.short, tzInfo.iana)) {
            effectiveTZ = tzInfo.iana;
          }
        }
        text = text.replace(rangeMatch[0], " ");
      }
    }
  } else {
    const timeMatch = singleTimeRe.exec(text);
    if (timeMatch) {
      const parsed = parseClockToken(timeMatch[1]);
      if (parsed) {
        const label = formatClockLabel(parsed.hour, parsed.min);
        if (tryConsume("time", timeMatch[0], label, `${parsed.hour}:${parsed.min}`)) {
          startHour = parsed.hour;
          startMin = parsed.min;
          hasTime = true;
          if (timeMatch[2]) {
            const tzInfo = TZ_ALIASES[timeMatch[2].toLowerCase()];
            if (tzInfo && tryConsume("timezone", timeMatch[2], tzInfo.short, tzInfo.iana)) {
              effectiveTZ = tzInfo.iana;
            }
          }
          text = text.replace(timeMatch[0], " ");
        }
      }
    }
  }

  // Standalone uppercase timezone code if not already attached to a time (e.g. "3pm tomorrow EST")
  if (effectiveTZ === defaultTZ && hasTime) {
    const standaloneTZ = /\b(PST|PDT|PT|MST|MDT|MT|CST|CDT|CT|EST|EDT|ET|UTC|GMT|BST|CET|CEST|IST|SGT|JST|AEST|AEDT)\b/.exec(
      text,
    );
    if (standaloneTZ) {
      const tzInfo = TZ_ALIASES[standaloneTZ[1].toLowerCase()];
      if (tzInfo && tryConsume("timezone", standaloneTZ[0], tzInfo.short, tzInfo.iana)) {
        effectiveTZ = tzInfo.iana;
        text = text.replace(standaloneTZ[0], " ");
      }
    }
  }

  // 8. Date tokens: today, tomorrow, "in N days/weeks", "next week", "YYYY-MM-DD", "MM/DD", "Dec 18", or weekday ("Thu", "next fri")
  const inRelMatch = /\bin\s+(\d+)\s+(day|days|week|weeks)\b/i.exec(text);
  const tmrwMatch = /\b(?:tomorrow|tmrw)\b/i.exec(text);
  const todayMatch = /\btoday\b/i.exec(text);
  const nextWeekMatch = /\bnext\s+week\b/i.exec(text);
  const isoDateMatch = /\b(\d{4})-(\d{2})-(\d{2})\b/.exec(text);
  const slashDateMatch = /\b(?:on\s+)?(\d{1,2})\/(\d{1,2})(?:\/(\d{2,4}))?\b/i.exec(text);
  const mdMatch =
    /\b(?:on\s+)?(jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|jun(?:e)?|jul(?:y)?|aug(?:ust)?|sep(?:t|tember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)\s+(\d{1,2})(?:st|nd|rd|th)?\b/i.exec(
      text,
    );
  const wdMatch =
    /\b(?:on\s+)?(next\s+|this\s+)?(sun(?:day)?|mon(?:day)?|tue(?:s|sday)?|wed(?:nesday)?|thu(?:r|rs|rsday)?|fri(?:day)?|sat(?:urday)?)\b/i.exec(
      text,
    );

  if (tmrwMatch) {
    const d = new Date(Date.UTC(nowP.year, nowP.month, nowP.day + 1));
    if (tryConsume("date", tmrwMatch[0], formatDateChip(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()), "tomorrow")) {
      year = d.getUTCFullYear();
      month = d.getUTCMonth();
      day = d.getUTCDate();
      hasDate = true;
      text = text.replace(tmrwMatch[0], " ");
    }
  } else if (todayMatch) {
    if (tryConsume("date", todayMatch[0], formatDateChip(nowP.year, nowP.month, nowP.day), "today")) {
      year = nowP.year;
      month = nowP.month;
      day = nowP.day;
      hasDate = true;
      text = text.replace(todayMatch[0], " ");
    }
  } else if (inRelMatch) {
    const count = Number(inRelMatch[1]);
    const days = inRelMatch[2].toLowerCase().startsWith("w") ? count * 7 : count;
    const d = new Date(Date.UTC(nowP.year, nowP.month, nowP.day + days));
    if (tryConsume("date", inRelMatch[0], formatDateChip(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()), `in-${days}d`)) {
      year = d.getUTCFullYear();
      month = d.getUTCMonth();
      day = d.getUTCDate();
      hasDate = true;
      text = text.replace(inRelMatch[0], " ");
    }
  } else if (nextWeekMatch) {
    const d = new Date(Date.UTC(nowP.year, nowP.month, nowP.day + 7));
    if (tryConsume("date", nextWeekMatch[0], formatDateChip(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()), "next-week")) {
      year = d.getUTCFullYear();
      month = d.getUTCMonth();
      day = d.getUTCDate();
      hasDate = true;
      text = text.replace(nextWeekMatch[0], " ");
    }
  } else if (isoDateMatch) {
    const y = Number(isoDateMatch[1]);
    const m = Number(isoDateMatch[2]) - 1;
    const dNum = Number(isoDateMatch[3]);
    if (m >= 0 && m <= 11 && dNum >= 1 && dNum <= 31) {
      if (tryConsume("date", isoDateMatch[0], formatDateChip(y, m, dNum), isoDateMatch[0])) {
        year = y;
        month = m;
        day = dNum;
        hasDate = true;
        text = text.replace(isoDateMatch[0], " ");
      }
    }
  } else if (slashDateMatch) {
    const m = Number(slashDateMatch[1]) - 1;
    const dNum = Number(slashDateMatch[2]);
    let y = nowP.year;
    if (slashDateMatch[3]) {
      const yr = Number(slashDateMatch[3]);
      y = yr < 100 ? 2000 + yr : yr;
    } else if (m < nowP.month || (m === nowP.month && dNum < nowP.day)) {
      y = nowP.year + 1;
    }
    if (m >= 0 && m <= 11 && dNum >= 1 && dNum <= 31) {
      if (tryConsume("date", slashDateMatch[0], formatDateChip(y, m, dNum), `${y}-${m + 1}-${dNum}`)) {
        year = y;
        month = m;
        day = dNum;
        hasDate = true;
        text = text.replace(slashDateMatch[0], " ");
      }
    }
  } else if (mdMatch) {
    const mIdx = MONTH_TOKENS[mdMatch[1].toLowerCase()];
    const dNum = Number(mdMatch[2]);
    if (mIdx !== undefined && dNum >= 1 && dNum <= 31) {
      let y = nowP.year;
      if (mIdx < nowP.month || (mIdx === nowP.month && dNum < nowP.day)) {
        y = nowP.year + 1;
      }
      if (tryConsume("date", mdMatch[0], formatDateChip(y, mIdx, dNum), `${y}-${mIdx + 1}-${dNum}`)) {
        year = y;
        month = mIdx;
        day = dNum;
        hasDate = true;
        text = text.replace(mdMatch[0], " ");
      }
    }
  } else if (wdMatch) {
    const targetWd = WEEKDAY_TOKENS[wdMatch[2].toLowerCase()];
    if (targetWd !== undefined) {
      let delta = (targetWd - nowP.weekday + 7) % 7;
      if (delta === 0 && wdMatch[1]?.trim().toLowerCase() === "next") delta = 7;
      const d = new Date(Date.UTC(nowP.year, nowP.month, nowP.day + delta));
      if (
        tryConsume(
          "date",
          wdMatch[0],
          formatDateChip(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()),
          `${d.getUTCFullYear()}-${d.getUTCMonth() + 1}-${d.getUTCDate()}`,
        )
      ) {
        year = d.getUTCFullYear();
        month = d.getUTCMonth();
        day = d.getUTCDate();
        hasDate = true;
        text = text.replace(wdMatch[0], " ");
      }
    }
  }

  // 9. Location ("@Blue Bottle", "at Blue Bottle", "in Room 4B") — run AFTER dates/times/emails are stripped
  // Require either explicit `@Place` OR `at`/`in` followed by a capitalized place/room name so phrases like "look at roadmap" stay in title.
  const atExplicit = /(?:^|\s)@([A-Za-z0-9][A-Za-z0-9 .,'&-]{1,48})$/.exec(text);
  const atCapitalized = /(?:^|\s)(?:at|in)\s+([A-Z0-9][A-Za-z0-9 .,'&-]{1,48})$/.exec(text);
  const locMatch = atExplicit || atCapitalized;
  if (locMatch) {
    const place = locMatch[1].trim();
    if (place.length >= 2 && tryConsume("location", locMatch[0].trim(), place, place)) {
      location = place;
      text = text.replace(locMatch[0], " ");
    }
  }

  const title = text
    .replace(/\s+/g, " ")
    .replace(/^[-–,:;]+\s*|\s*[-–,:;]+$/g, "")
    .replace(/\s+(?:at|on|in|for|from|with)$/i, "")
    .trim();

  if (allDay) {
    const startUTC = Date.UTC(year, month, day, 0, 0, 0) / 1000;
    const endUTC = Date.UTC(year, month, day + 1, 0, 0, 0) / 1000;
    return {
      title,
      startUTC,
      endUTC,
      allDay: true,
      rrule,
      timezone: effectiveTZ,
      location,
      conferencing,
      attendees,
      tokens,
      hasDate,
      hasTime,
    };
  }

  const startUTC = zonedWallTimeToUTC(year, month, day, startHour, startMin, effectiveTZ);
  let endUTC = startUTC + durationMin * 60;
  if (explicitEnd) {
    const candidate = zonedWallTimeToUTC(year, month, day, explicitEnd.hour, explicitEnd.min, effectiveTZ);
    if (candidate > startUTC) {
      endUTC = candidate;
    }
  }

  return {
    title,
    startUTC,
    endUTC,
    allDay: false,
    rrule,
    timezone: effectiveTZ,
    location,
    conferencing,
    attendees,
    tokens,
    hasDate,
    hasTime,
  };
}
