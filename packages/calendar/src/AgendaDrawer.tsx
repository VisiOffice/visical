import React, { useCallback, useEffect, useMemo, useState } from "react";
import {
  detectLocalTZ,
  formatShortDate,
  formatShortTime,
  vcFetch,
  type VisiCalClientOptions,
} from "./client";

export interface AgendaEvent {
  id: string;
  calendar_source: string;
  calendar_id: string;
  title: string;
  description?: string;
  location?: string;
  meeting_url?: string;
  start_utc: number;
  end_utc: number;
  all_day: boolean;
  timezone: string;
  status: string;
  busy: string;
  rsvp_status?: string;
}

export interface AgendaDrawerProps extends VisiCalClientOptions {
  /** Display timezone (IANA). Defaults to browser local timezone. */
  timezone?: string;
  /** Theme mode: "auto" follows OS preference, or pin "light" / "dark". */
  theme?: "auto" | "light" | "dark";
  /** URL opened by the "Open VisiCal" pop-out link. */
  appUrl?: string;
  /** Show declined events (default false). */
  showDeclined?: boolean;
  /** Optional handler when a user clicks an agenda event row. */
  onEventClick?: (event: AgendaEvent) => void;
  className?: string;
}

function dayStartUTC(dayOffset: number): number {
  const now = new Date();
  const base = new Date(now.getFullYear(), now.getMonth(), now.getDate() + dayOffset, 0, 0, 0, 0);
  return Math.floor(base.getTime() / 1000);
}

function parseQuickAdd(input: string, dayOffset: number): { title: string; startUTC: number; endUTC: number } {
  const trimmed = input.trim();
  const timeRe = /\b(\d{1,2})(?::(\d{2}))?\s*(am|pm)?\b/i;
  const m = trimmed.match(timeRe);

  const base = new Date();
  base.setHours(0, 0, 0, 0);
  base.setDate(base.getDate() + dayOffset);

  let hours = 9;
  let minutes = 0;
  let title = trimmed;

  if (m && (m[2] !== undefined || m[3] !== undefined)) {
    let h = parseInt(m[1], 10);
    const min = m[2] ? parseInt(m[2], 10) : 0;
    const ampm = m[3]?.toLowerCase();
    if (ampm === "pm" && h < 12) h += 12;
    if (ampm === "am" && h === 12) h = 0;
    if (h >= 0 && h <= 23 && min >= 0 && min <= 59) {
      hours = h;
      minutes = min;
      title = trimmed.replace(m[0], "").replace(/\s{2,}/g, " ").replace(/\s+at$/i, "").trim();
    }
  } else if (dayOffset === 0) {
    const now = new Date();
    const nextHalf = now.getMinutes() < 30 ? 30 : 0;
    hours = now.getMinutes() < 30 ? now.getHours() : now.getHours() + 1;
    minutes = nextHalf;
  }

  base.setHours(hours, minutes, 0, 0);
  const startUTC = Math.floor(base.getTime() / 1000);
  return {
    title: title || trimmed,
    startUTC,
    endUTC: startUTC + 30 * 60,
  };
}

export function AgendaDrawer({
  apiBaseUrl,
  authToken,
  timezone,
  theme = "auto",
  appUrl = "https://cal.visioffice.app",
  showDeclined = false,
  onEventClick,
  className,
}: AgendaDrawerProps) {
  const tz = timezone || detectLocalTZ();
  const [dayOffset, setDayOffset] = useState(0);
  const [events, setEvents] = useState<AgendaEvent[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [quickTitle, setQuickTitle] = useState("");
  const [creating, setCreating] = useState(false);

  const rangeStart = useMemo(() => dayStartUTC(dayOffset), [dayOffset]);
  const rangeEnd = rangeStart + 86400;

  const loadEvents = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const res = await vcFetch<{ events: AgendaEvent[] }>(
        { apiBaseUrl, authToken },
        `/api/v1/events?start=${rangeStart}&end=${rangeEnd}`,
      );
      const sorted = (res.events || [])
        .filter((e) => showDeclined || e.rsvp_status !== "declined")
        .sort((a, b) => a.start_utc - b.start_utc);
      setEvents(sorted);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load agenda");
    } finally {
      setLoading(false);
    }
  }, [apiBaseUrl, authToken, rangeStart, rangeEnd, showDeclined]);

  useEffect(() => {
    void loadEvents();
  }, [loadEvents]);

  const upNext = useMemo(() => {
    if (dayOffset !== 0) return null;
    const nowSec = Math.floor(Date.now() / 1000);
    return (
      events.find(
        (e) => !e.all_day && e.end_utc > nowSec && e.status !== "cancelled" && e.rsvp_status !== "declined",
      ) || null
    );
  }, [events, dayOffset]);

  async function handleQuickAdd(e: React.FormEvent) {
    e.preventDefault();
    if (!quickTitle.trim() || creating) return;
    setCreating(true);
    setError(null);
    try {
      const parsed = parseQuickAdd(quickTitle, dayOffset);
      await vcFetch(
        { apiBaseUrl, authToken },
        "/api/v1/events",
        {
          method: "POST",
          body: JSON.stringify({
            title: parsed.title,
            start_utc: parsed.startUTC,
            end_utc: parsed.endUTC,
            timezone: tz,
            busy: "busy",
          }),
        },
      );
      setQuickTitle("");
      await loadEvents();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not create event");
    } finally {
      setCreating(false);
    }
  }

  const dayTitle = formatShortDate(rangeStart + 43200, tz);
  const rootClass = className ? `vc-embed ${className}` : "vc-embed";

  return (
    <div className={rootClass} data-vc-theme={theme}>
      <div className="vc-em-pad">
        <div className="vc-em-head">
          <div>
            <h4 className="vc-em-title">{dayOffset === 0 ? `Today · ${dayTitle}` : dayTitle}</h4>
            <div className="vc-em-muted">{tz}</div>
          </div>
          <div className="vc-em-row">
            <button
              type="button"
              className="vc-em-btn"
              aria-label="Previous day"
              onClick={() => setDayOffset((d) => d - 1)}
            >
              ‹
            </button>
            <button
              type="button"
              className="vc-em-btn"
              onClick={() => setDayOffset(0)}
              disabled={dayOffset === 0}
            >
              Today
            </button>
            <button
              type="button"
              className="vc-em-btn"
              aria-label="Next day"
              onClick={() => setDayOffset((d) => d + 1)}
            >
              ›
            </button>
            <a
              className="vc-em-btn"
              href={appUrl}
              target="_blank"
              rel="noopener noreferrer"
              title="Open full VisiCal calendar"
            >
              Open VisiCal ↗
            </a>
          </div>
        </div>

        {upNext && (
          <div className="vc-em-agenda-item">
            <div>
              <div className="vc-em-badge ok" style={{ marginBottom: 4 }}>
                Up next
              </div>
              <div style={{ fontWeight: 600 }}>{upNext.title}</div>
              <div className="vc-em-muted vc-em-mono">
                {formatShortTime(upNext.start_utc, tz)} - {formatShortTime(upNext.end_utc, tz)}
              </div>
            </div>
            {upNext.meeting_url && (
              <a
                className="vc-em-btn primary"
                href={upNext.meeting_url}
                target="_blank"
                rel="noopener noreferrer"
              >
                Join
              </a>
            )}
          </div>
        )}

        {error && <div className="vc-em-error">{error}</div>}

        {loading ? (
          <div className="vc-em-muted">Loading schedule...</div>
        ) : events.length === 0 ? (
          <div className="vc-em-muted">No events scheduled for this day.</div>
        ) : (
          <div className="vc-em-agenda-list">
            {events.map((ev) => {
              const stateCls =
                ev.status === "cancelled"
                  ? "cancelled"
                  : ev.rsvp_status === "declined"
                    ? "declined"
                    : ev.rsvp_status === "needs_action"
                      ? "pending"
                      : ev.rsvp_status === "tentative" || ev.status === "tentative"
                        ? "tentative"
                        : "";
              return (
                <div
                  key={`${ev.id}-${ev.start_utc}`}
                  className={`vc-em-agenda-item${stateCls ? ` ${stateCls}` : ""}`}
                  style={{ cursor: onEventClick ? "pointer" : "default" }}
                  onClick={onEventClick ? () => onEventClick(ev) : undefined}
                >
                  <div>
                    <div
                      style={{
                        fontWeight: 550,
                        textDecoration: stateCls === "cancelled" || stateCls === "declined" ? "line-through" : undefined,
                      }}
                    >
                      {ev.title}
                    </div>
                    <div className="vc-em-muted vc-em-mono">
                      {ev.all_day
                        ? "All day"
                        : `${formatShortTime(ev.start_utc, tz)} - ${formatShortTime(ev.end_utc, tz)}`}
                      {ev.location ? ` · ${ev.location}` : ""}
                      {stateCls === "cancelled"
                        ? " · Cancelled"
                        : stateCls === "pending"
                          ? " · Pending"
                          : stateCls === "tentative"
                            ? " · Maybe"
                            : stateCls === "declined"
                              ? " · Declined"
                              : ""}
                    </div>
                  </div>
                  {ev.meeting_url && stateCls !== "cancelled" && (
                    <a
                      className="vc-em-btn"
                      href={ev.meeting_url}
                      target="_blank"
                      rel="noopener noreferrer"
                      onClick={(e) => e.stopPropagation()}
                    >
                      Join
                    </a>
                  )}
                </div>
              );
            })}
          </div>
        )}

        <form onSubmit={handleQuickAdd} className="vc-em-row" style={{ flexWrap: "nowrap" }}>
          <input
            type="text"
            className="vc-em-input"
            placeholder="Quick add (e.g. Coffee with Sam 2:30pm)"
            value={quickTitle}
            onChange={(e) => setQuickTitle(e.target.value)}
            disabled={creating}
          />
          <button type="submit" className="vc-em-btn primary" disabled={creating || !quickTitle.trim()}>
            {creating ? "Adding..." : "Add"}
          </button>
        </form>
      </div>
    </div>
  );
}
