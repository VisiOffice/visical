import React, { useEffect, useMemo, useRef, useState } from "react";
import { Button } from "@ui-sdk/react/button";
import type { SlotInterval } from "@visioffice/booking";
import { apiFetch, type Account, type EventType } from "../api";

interface SlotsTabProps {
  account: Account;
  eventTypes: EventType[];
  onError: (msg: string | null) => void;
}

function dayKey(utcSec: number, tz: string): string {
  return new Intl.DateTimeFormat("en-CA", {
    timeZone: tz,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).format(new Date(utcSec * 1000));
}

export function SlotsTab({ account, eventTypes, onError }: SlotsTabProps) {
  const [eventTypeId, setEventTypeId] = useState(eventTypes[0]?.id || "");
  const [weekOffset, setWeekOffset] = useState(0);
  const [use24h, setUse24h] = useState(account.time_format === "24h");
  const [slots, setSlots] = useState<SlotInterval[]>([]);
  const [selected, setSelected] = useState<Set<number>>(new Set());
  const [plainText, setPlainText] = useState("");
  const [markdownText, setMarkdownText] = useState("");
  const [copiedMode, setCopiedMode] = useState<"plain" | "md" | null>(null);

  const draggingRef = useRef(false);
  const dragModeRef = useRef<"add" | "remove">("add");

  const activeET = eventTypes.find((e) => e.id === eventTypeId) || eventTypes[0];

  useEffect(() => {
    const onPointerUp = () => {
      draggingRef.current = false;
    };
    window.addEventListener("pointerup", onPointerUp);
    return () => window.removeEventListener("pointerup", onPointerUp);
  }, []);

  useEffect(() => {
    if (!activeET) return;
    setEventTypeId(activeET.id);
    const start = new Date();
    start.setUTCMinutes(0, 0, 0);
    start.setUTCDate(start.getUTCDate() + weekOffset * 7);
    const end = new Date(start.getTime() + 7 * 86400 * 1000);
    apiFetch<{ slots: SlotInterval[] }>(
      `/api/v1/public/events/${encodeURIComponent(account.slug)}/${encodeURIComponent(activeET.slug)}/slots?start=${encodeURIComponent(start.toISOString())}&end=${encodeURIComponent(end.toISOString())}`,
    )
      .then((d) => setSlots(d.slots || []))
      .catch((err) => onError(err instanceof Error ? err.message : "Failed to load open slots"));
  }, [account.slug, activeET?.id, weekOffset]);

  useEffect(() => {
    if (!activeET || selected.size === 0) {
      setPlainText("");
      setMarkdownText("");
      return;
    }
    const chosen = slots.filter((s) => selected.has(s.start_utc));
    if (chosen.length === 0) return;
    apiFetch<{ text: string; markdown: string }>("/api/v1/slots/format", {
      method: "POST",
      body: JSON.stringify({
        event_type_id: activeET.id,
        timezone: account.timezone,
        use_24h: use24h,
        grouped: true,
        link_style: "plaintext_url",
        date_format: use24h ? "24h" : "default",
        slots: chosen,
      }),
    })
      .then((res) => {
        setPlainText(res.text);
        setMarkdownText(res.markdown);
      })
      .catch(() => {});
  }, [selected, slots, activeET?.id, account.timezone, use24h]);

  const columns = useMemo(() => {
    const map = new Map<string, { dow: string; date: string; items: SlotInterval[] }>();
    for (const s of slots) {
      const k = dayKey(s.start_utc, account.timezone);
      let entry = map.get(k);
      if (!entry) {
        const dt = new Date(s.start_utc * 1000);
        entry = {
          dow: new Intl.DateTimeFormat(undefined, { timeZone: account.timezone, weekday: "short" }).format(dt),
          date: new Intl.DateTimeFormat(undefined, { timeZone: account.timezone, month: "short", day: "numeric" }).format(dt),
          items: [],
        };
        map.set(k, entry);
      }
      entry.items.push(s);
    }
    return Array.from(map.entries());
  }, [slots, account.timezone]);

  const sortedSelected = useMemo(() => Array.from(selected).sort((a, b) => a - b), [selected]);

  function applyDrag(startUTC: number) {
    setSelected((prev) => {
      const next = new Set(prev);
      if (dragModeRef.current === "add") next.add(startUTC);
      else next.delete(startUTC);
      return next;
    });
  }

  function handlePointerDown(startUTC: number) {
    draggingRef.current = true;
    dragModeRef.current = selected.has(startUTC) ? "remove" : "add";
    applyDrag(startUTC);
  }

  function handlePointerEnter(startUTC: number) {
    if (!draggingRef.current) return;
    applyDrag(startUTC);
  }

  function fmtTime(utcSec: number) {
    return new Intl.DateTimeFormat(undefined, {
      timeZone: account.timezone,
      hour: "numeric",
      minute: "2-digit",
      hour12: !use24h,
    }).format(new Date(utcSec * 1000));
  }

  function fmtChip(utcSec: number) {
    const dt = new Date(utcSec * 1000);
    const d = new Intl.DateTimeFormat(undefined, { timeZone: account.timezone, weekday: "short", day: "numeric" }).format(dt);
    return `${d} · ${fmtTime(utcSec)}`;
  }

  async function copy(mode: "plain" | "md") {
    const text = mode === "plain" ? plainText : markdownText;
    if (!text) return;
    await navigator.clipboard.writeText(text);
    setCopiedMode(mode);
    setTimeout(() => setCopiedMode(null), 1800);
  }

  return (
    <div className="slots-workspace">
      {/* Left main canvas: unified week grid with a SINGLE smooth scroll (zero per-column scrollbars) */}
      <div className="slots-main">
        <div className="slots-toolbar">
          <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
            <select
              className="input"
              style={{ width: 210, padding: "5px 9px", fontSize: 12.5 }}
              value={activeET?.id || ""}
              onChange={(e) => {
                setEventTypeId(e.target.value);
                setSelected(new Set());
              }}
            >
              {eventTypes.map((et) => (
                <option key={et.id} value={et.id}>
                  {et.name} ({et.duration_min}m)
                </option>
              ))}
            </select>

            <div className="segmented">
              <button
                type="button"
                className="seg-btn"
                onClick={() => setWeekOffset((w) => Math.max(0, w - 1))}
                disabled={weekOffset === 0}
                style={{ opacity: weekOffset === 0 ? 0.4 : 1 }}
              >
                ← Prev
              </button>
              <button
                type="button"
                className={`seg-btn ${weekOffset === 0 ? "active" : ""}`}
                onClick={() => setWeekOffset(0)}
              >
                This week
              </button>
              <button type="button" className="seg-btn" onClick={() => setWeekOffset((w) => w + 1)}>
                Next →
              </button>
            </div>
          </div>

          <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
            <div className="segmented" aria-label="Time format">
              <button type="button" className={`seg-btn ${!use24h ? "active" : ""}`} onClick={() => setUse24h(false)}>
                12h
              </button>
              <button type="button" className={`seg-btn ${use24h ? "active" : ""}`} onClick={() => setUse24h(true)}>
                24h
              </button>
            </div>
            {selected.size > 0 && (
              <Button className="btn btn-sm" onClick={() => setSelected(new Set())}>
                Clear ({selected.size})
              </Button>
            )}
          </div>
        </div>

        <div className="slots-board-scroll">
          {columns.length === 0 ? (
            <div className="panel">
              <div className="empty-state">No open slots in this 7-day window.</div>
            </div>
          ) : (
            <div className="slots-week-grid">
              {columns.map(([k, col]) => (
                <div className="slots-day-col" key={k}>
                  <div className="slots-day-head">
                    <span className="slots-day-dow">{col.dow}</span>
                    <span className="slots-day-date">{col.date}</span>
                  </div>
                  <div className="slots-day-list">
                    {col.items.map((s) => {
                      const isSelected = selected.has(s.start_utc);
                      const label = fmtTime(s.start_utc);
                      const isOnHour = label.includes(":00");
                      return (
                        <button
                          key={s.start_utc}
                          type="button"
                          className={`slot-cell ${isOnHour ? "on-hour" : "half-hour"} ${isSelected ? "selected" : ""}`}
                          onPointerDown={() => handlePointerDown(s.start_utc)}
                          onPointerEnter={() => handlePointerEnter(s.start_utc)}
                        >
                          {label}
                        </button>
                      );
                    })}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>

      {/* Sticky right inspector rail: always ready to paste into email */}
      <aside className="slots-rail" aria-label="Selected email times">
        <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 8 }}>
          <span className="panel-title">Email snippet</span>
          <span className={`badge ${selected.size > 0 ? "badge-accent" : ""}`}>
            {selected.size} selected
          </span>
        </div>

        {sortedSelected.length === 0 ? (
          <div className="muted" style={{ fontSize: 12.5, lineHeight: 1.55 }}>
            Click or drag across any open times on the left to generate clean, one-click bookable links ready to paste into an email.
          </div>
        ) : (
          <>
            <div className="chip-wrap">
              {sortedSelected.map((u) => (
                <span className="selected-chip" key={u}>
                  <span>{fmtChip(u)}</span>
                  <button
                    type="button"
                    aria-label="Remove slot"
                    onClick={() =>
                      setSelected((prev) => {
                        const next = new Set(prev);
                        next.delete(u);
                        return next;
                      })
                    }
                  >
                    ×
                  </button>
                </span>
              ))}
            </div>

            <pre className="code-box" style={{ whiteSpace: "pre-wrap", minHeight: 170 }}>
              {plainText || "Formatting…"}
            </pre>

            <div style={{ display: "flex", gap: 8 }}>
              <Button className="btn btn-primary" style={{ flex: 1 }} onClick={() => copy("plain")} disabled={!plainText}>
                {copiedMode === "plain" ? "Copied!" : "Copy plain text"}
              </Button>
              <Button className="btn" onClick={() => copy("md")} disabled={!markdownText}>
                {copiedMode === "md" ? "Copied!" : "Markdown"}
              </Button>
            </div>
          </>
        )}

        <div className="muted mono" style={{ fontSize: 11, marginTop: "auto", paddingTop: 12, borderTop: "1px solid var(--border)" }}>
          Timezone: {account.timezone}
        </div>
      </aside>
    </div>
  );
}
