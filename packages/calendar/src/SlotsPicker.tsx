import React, { useEffect, useMemo, useState } from "react";
import {
  detectLocalTZ,
  formatShortDate,
  formatShortTime,
  vcFetch,
  type VisiCalClientOptions,
} from "./client";

interface AccountSummary {
  slug: string;
  timezone?: string;
  time_format?: "12h" | "24h";
}

interface EventTypeSummary {
  id: string;
  slug: string;
  title: string;
  duration_min: number;
}

interface SlotInterval {
  start_utc: number;
  end_utc: number;
}

export interface SlotsPickerProps extends VisiCalClientOptions {
  /** Display timezone (IANA). Defaults to account timezone or browser local timezone. */
  timezone?: string;
  /** Theme mode: "auto" follows OS preference, or pin "light" / "dark". */
  theme?: "auto" | "light" | "dark";
  /** Called when the user clicks "Insert into email" with the formatted text & markdown snippet. */
  onInsert?: (text: string, markdown: string) => void;
  className?: string;
}

function dayKey(utcSec: number, tz: string): string {
  return new Intl.DateTimeFormat("en-CA", {
    timeZone: tz,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).format(new Date(utcSec * 1000));
}

export function SlotsPicker({
  apiBaseUrl,
  authToken,
  timezone,
  theme = "auto",
  onInsert,
  className,
}: SlotsPickerProps) {
  const [account, setAccount] = useState<AccountSummary | null>(null);
  const [eventTypes, setEventTypes] = useState<EventTypeSummary[]>([]);
  const [eventTypeId, setEventTypeId] = useState("");
  const [weekOffset, setWeekOffset] = useState(0);
  const [slots, setSlots] = useState<SlotInterval[]>([]);
  const [selected, setSelected] = useState<Set<number>>(new Set());
  const [plainText, setPlainText] = useState("");
  const [markdownText, setMarkdownText] = useState("");
  const [loading, setLoading] = useState(true);
  const [copied, setCopied] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const tz = timezone || account?.timezone || detectLocalTZ();
  const use24h = account?.time_format === "24h";

  useEffect(() => {
    let active = true;
    setLoading(true);
    setError(null);
    Promise.all([
      vcFetch<{ account: AccountSummary }>({ apiBaseUrl, authToken }, "/api/v1/me"),
      vcFetch<{ event_types: EventTypeSummary[] }>({ apiBaseUrl, authToken }, "/api/v1/event-types"),
    ])
      .then(([meRes, etRes]) => {
        if (!active) return;
        setAccount(meRes.account);
        const list = etRes.event_types || [];
        setEventTypes(list);
        if (list.length > 0) setEventTypeId(list[0].id);
      })
      .catch((err) => {
        if (!active) return;
        setError(err instanceof Error ? err.message : "Failed to load VisiCal event types");
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [apiBaseUrl, authToken]);

  const activeET = useMemo(
    () => eventTypes.find((e) => e.id === eventTypeId) || eventTypes[0] || null,
    [eventTypes, eventTypeId],
  );

  useEffect(() => {
    if (!account || !activeET) return;
    let active = true;
    const start = new Date();
    start.setUTCMinutes(0, 0, 0);
    start.setUTCDate(start.getUTCDate() + weekOffset * 7);
    const end = new Date(start.getTime() + 7 * 86400 * 1000);

    vcFetch<{ slots: SlotInterval[] }>(
      { apiBaseUrl, authToken },
      `/api/v1/public/events/${encodeURIComponent(account.slug)}/${encodeURIComponent(activeET.slug)}/slots?start=${encodeURIComponent(start.toISOString())}&end=${encodeURIComponent(end.toISOString())}`,
    )
      .then((res) => {
        if (!active) return;
        setSlots(res.slots || []);
      })
      .catch((err) => {
        if (!active) return;
        setError(err instanceof Error ? err.message : "Failed to load open slots");
      });

    return () => {
      active = false;
    };
  }, [account, activeET, weekOffset, apiBaseUrl, authToken]);

  useEffect(() => {
    if (!activeET || selected.size === 0) {
      setPlainText("");
      setMarkdownText("");
      return;
    }
    const chosen = slots.filter((s) => selected.has(s.start_utc));
    if (chosen.length === 0) return;

    let active = true;
    vcFetch<{ text: string; markdown: string }>(
      { apiBaseUrl, authToken },
      "/api/v1/slots/format",
      {
        method: "POST",
        body: JSON.stringify({
          event_type_id: activeET.id,
          timezone: tz,
          use_24h: use24h,
          slots: chosen,
        }),
      },
    )
      .then((res) => {
        if (!active) return;
        setPlainText(res.text || "");
        setMarkdownText(res.markdown || "");
      })
      .catch(() => {});

    return () => {
      active = false;
    };
  }, [selected, slots, activeET, tz, use24h, apiBaseUrl, authToken]);

  const groupedDays = useMemo(() => {
    const map = new Map<string, { label: string; items: SlotInterval[] }>();
    for (const s of slots) {
      const k = dayKey(s.start_utc, tz);
      let entry = map.get(k);
      if (!entry) {
        entry = { label: formatShortDate(s.start_utc, tz), items: [] };
        map.set(k, entry);
      }
      entry.items.push(s);
    }
    return Array.from(map.entries()).slice(0, 5);
  }, [slots, tz]);

  function toggleSlot(startUTC: number) {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(startUTC)) next.delete(startUTC);
      else next.add(startUTC);
      return next;
    });
  }

  async function handleCopy() {
    if (!plainText) return;
    try {
      await navigator.clipboard.writeText(plainText);
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    } catch {
      // Clipboard may be unavailable in non-secure contexts.
    }
  }

  const rootClass = className ? `vc-embed ${className}` : "vc-embed";

  return (
    <div className={rootClass} data-vc-theme={theme}>
      <div className="vc-em-pad">
        <div className="vc-em-head">
          <h4 className="vc-em-title">Offer open times</h4>
          <div className="vc-em-row">
            <button
              type="button"
              className="vc-em-btn"
              disabled={weekOffset <= 0}
              onClick={() => setWeekOffset((w) => Math.max(0, w - 1))}
            >
              ‹ Prev
            </button>
            <button type="button" className="vc-em-btn" onClick={() => setWeekOffset((w) => w + 1)}>
              Next ›
            </button>
          </div>
        </div>

        {eventTypes.length > 0 && (
          <select
            className="vc-em-input"
            aria-label="Event type"
            value={eventTypeId}
            onChange={(e) => {
              setEventTypeId(e.target.value);
              setSelected(new Set());
            }}
          >
            {eventTypes.map((et) => (
              <option key={et.id} value={et.id}>
                {et.title} ({et.duration_min} min)
              </option>
            ))}
          </select>
        )}

        {error && <div className="vc-em-error">{error}</div>}

        {loading ? (
          <div className="vc-em-muted">Loading open times...</div>
        ) : groupedDays.length === 0 ? (
          <div className="vc-em-muted">No open slots in this window.</div>
        ) : (
          <div style={{ display: "flex", flexDirection: "column", gap: 10 }}>
            {groupedDays.map(([key, day]) => (
              <div key={key} style={{ display: "flex", flexDirection: "column", gap: 5 }}>
                <div className="vc-em-muted" style={{ fontWeight: 600 }}>
                  {day.label}
                </div>
                <div className="vc-em-slot-grid">
                  {day.items.map((slot) => {
                    const isSelected = selected.has(slot.start_utc);
                    return (
                      <button
                        key={slot.start_utc}
                        type="button"
                        className={`vc-em-slot-chip${isSelected ? " selected" : ""}`}
                        onClick={() => toggleSlot(slot.start_utc)}
                      >
                        {formatShortTime(slot.start_utc, tz, !use24h)}
                      </button>
                    );
                  })}
                </div>
              </div>
            ))}
          </div>
        )}

        {plainText && (
          <>
            <pre className="vc-em-snippet">{plainText}</pre>
            <div className="vc-em-row">
              {onInsert && (
                <button
                  type="button"
                  className="vc-em-btn primary"
                  onClick={() => onInsert(plainText, markdownText)}
                >
                  Insert into email
                </button>
              )}
              <button type="button" className="vc-em-btn" onClick={handleCopy}>
                {copied ? "Copied!" : "Copy"}
              </button>
              <button type="button" className="vc-em-btn" onClick={() => setSelected(new Set())}>
                Clear ({selected.size})
              </button>
            </div>
          </>
        )}
      </div>
    </div>
  );
}
