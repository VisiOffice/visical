import React, { useEffect, useMemo, useRef, useState } from "react";
import { Button } from "@ui-sdk/react/button";
import type { SlotInterval } from "@visical/booking";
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
  const [use24h, setUse24h] = useState(false);
  const [slots, setSlots] = useState<SlotInterval[]>([]);
  const [selected, setSelected] = useState<Set<number>>(new Set());
  const [plainText, setPlainText] = useState("");
  const [markdownText, setMarkdownText] = useState("");
  const [copiedMode, setCopiedMode] = useState<"plain" | "md" | null>(null);

  // Drag-selection state: dragging paints either add or remove across open slots.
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

  // Auto-format email text whenever selection changes.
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
    const map = new Map<string, { label: string; items: SlotInterval[] }>();
    for (const s of slots) {
      const k = dayKey(s.start_utc, account.timezone);
      let entry = map.get(k);
      if (!entry) {
        entry = {
          label: new Intl.DateTimeFormat(undefined, {
            timeZone: account.timezone,
            weekday: "short",
            month: "short",
            day: "numeric",
          }).format(new Date(s.start_utc * 1000)),
          items: [],
        };
        map.set(k, entry);
      }
      entry.items.push(s);
    }
    return Array.from(map.entries());
  }, [slots, account.timezone]);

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

  async function copy(mode: "plain" | "md") {
    const text = mode === "plain" ? plainText : markdownText;
    if (!text) return;
    await navigator.clipboard.writeText(text);
    setCopiedMode(mode);
    setTimeout(() => setCopiedMode(null), 1800);
  }

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
      <div className="card">
        <div className="section-header" style={{ marginBottom: 12 }}>
          <div>
            <h2 style={{ margin: 0 }}>Slots — Offer Specific Times</h2>
            <p className="muted" style={{ margin: "4px 0 0" }}>
              Click or drag across open times below to paste one-click bookable slots straight into an email.
            </p>
          </div>
          <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}>
            <select
              className="input"
              style={{ width: 210 }}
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
            <Button className="btn" onClick={() => setWeekOffset((w) => Math.max(0, w - 1))} disabled={weekOffset === 0}>
              ← Prev week
            </Button>
            <Button className="btn" onClick={() => setWeekOffset((w) => w + 1)}>
              Next week →
            </Button>
            <label style={{ display: "flex", alignItems: "center", gap: 6, fontSize: "0.85rem" }}>
              <input type="checkbox" checked={use24h} onChange={(e) => setUse24h(e.target.checked)} />
              24h
            </label>
            {selected.size > 0 && (
              <Button className="btn" onClick={() => setSelected(new Set())}>
                Clear ({selected.size})
              </Button>
            )}
          </div>
        </div>

        {columns.length === 0 ? (
          <p className="muted">No open slots in this 7-day window.</p>
        ) : (
          <div className="week-grid" style={{ userSelect: "none" }}>
            {columns.map(([k, col]) => (
              <div className="week-col" key={k}>
                <div className="week-col-header">{col.label}</div>
                <div className="week-col-slots">
                  {col.items.map((s) => {
                    const isSelected = selected.has(s.start_utc);
                    const timeLabel = new Intl.DateTimeFormat(undefined, {
                      timeZone: account.timezone,
                      hour: "numeric",
                      minute: "2-digit",
                      hour12: !use24h,
                    }).format(new Date(s.start_utc * 1000));
                    return (
                      <button
                        key={s.start_utc}
                        type="button"
                        className={`week-slot ${isSelected ? "selected" : ""}`}
                        onPointerDown={() => handlePointerDown(s.start_utc)}
                        onPointerEnter={() => handlePointerEnter(s.start_utc)}
                      >
                        {timeLabel}
                      </button>
                    );
                  })}
                </div>
              </div>
            ))}
          </div>
        )}
      </div>

      {plainText && (
        <div className="card">
          <div className="section-header" style={{ marginBottom: 10 }}>
            <strong>Ready to paste ({selected.size} times · {account.timezone})</strong>
            <div style={{ display: "flex", gap: 8 }}>
              <Button className="btn btn-primary" onClick={() => copy("plain")}>
                {copiedMode === "plain" ? "Copied!" : "Copy plain text"}
              </Button>
              <Button className="btn" onClick={() => copy("md")}>
                {copiedMode === "md" ? "Copied!" : "Copy Markdown"}
              </Button>
            </div>
          </div>
          <pre className="code-box">{plainText}</pre>
        </div>
      )}
    </div>
  );
}
