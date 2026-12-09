import React, { useEffect, useState } from "react";
import { Button } from "@ui-sdk/react/button";
import { apiFetch, type DateOverride, type ScheduleItem, type WeeklyWindow } from "../api";

interface SchedulesTabProps {
  schedules: ScheduleItem[];
  defaultTimezone: string;
  onRefresh: () => Promise<void>;
  onError: (msg: string | null) => void;
}

const WEEKDAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];

function minToTimeStr(min: number): string {
  const h = Math.floor(min / 60);
  const m = min % 60;
  return `${String(h).padStart(2, "0")}:${String(m).padStart(2, "0")}`;
}

function timeStrToMin(val: string): number {
  const [h, m] = val.split(":").map(Number);
  if (Number.isNaN(h) || Number.isNaN(m)) return 540;
  return Math.max(0, Math.min(1440, h * 60 + m));
}

function formatYMD(ymd: number): string {
  const s = String(ymd);
  if (s.length !== 8) return s;
  return `${s.slice(0, 4)}-${s.slice(4, 6)}-${s.slice(6, 8)}`;
}

export function SchedulesTab({ schedules, defaultTimezone, onRefresh, onError }: SchedulesTabProps) {
  const [selectedId, setSelectedId] = useState<string>(schedules[0]?.id || "");
  const [name, setName] = useState("");
  const [timezone, setTimezone] = useState(defaultTimezone);
  const [weekly, setWeekly] = useState<WeeklyWindow[]>([]);
  const [overrides, setOverrides] = useState<DateOverride[]>([]);
  const [savedNotice, setSavedNotice] = useState(false);

  // New schedule form
  const [newName, setNewName] = useState("");

  // New date override form
  const [ovDate, setOvDate] = useState("");
  const [ovUnavailable, setOvUnavailable] = useState(true);
  const [ovStart, setOvStart] = useState("10:00");
  const [ovEnd, setOvEnd] = useState("14:00");

  const active = schedules.find((s) => s.id === selectedId) || schedules[0];

  useEffect(() => {
    if (!active) return;
    setSelectedId(active.id);
    setName(active.name);
    setTimezone(active.timezone);
    setWeekly(active.weekly || []);
    setOverrides(active.overrides || []);
  }, [active?.id, schedules]);

  function windowsForDay(wd: number): WeeklyWindow[] {
    return weekly.filter((w) => w.weekday === wd);
  }

  function toggleDay(wd: number, enabled: boolean) {
    if (enabled) {
      setWeekly((prev) => [...prev, { weekday: wd, start_min: 9 * 60, end_min: 17 * 60 }]);
    } else {
      setWeekly((prev) => prev.filter((w) => w.weekday !== wd));
    }
  }

  function addInterval(wd: number) {
    setWeekly((prev) => [...prev, { weekday: wd, start_min: 13 * 60, end_min: 17 * 60 }]);
  }

  function updateInterval(wd: number, idxInDay: number, field: "start_min" | "end_min", val: number) {
    let seen = 0;
    setWeekly((prev) =>
      prev.map((w) => {
        if (w.weekday !== wd) return w;
        if (seen++ === idxInDay) {
          return { ...w, [field]: val };
        }
        return w;
      }),
    );
  }

  function removeInterval(wd: number, idxInDay: number) {
    let seen = 0;
    setWeekly((prev) =>
      prev.filter((w) => {
        if (w.weekday !== wd) return true;
        return seen++ !== idxInDay;
      }),
    );
  }

  function addOverride(e: React.FormEvent) {
    e.preventDefault();
    if (!ovDate) return;
    const ymd = Number(ovDate.replaceAll("-", ""));
    if (!ymd) return;
    const entry: DateOverride = ovUnavailable
      ? { date_ymd: ymd, unavailable: true, windows: [] }
      : {
          date_ymd: ymd,
          unavailable: false,
          windows: [{ start_min: timeStrToMin(ovStart), end_min: timeStrToMin(ovEnd) }],
        };
    setOverrides((prev) => [...prev.filter((o) => o.date_ymd !== ymd), entry].sort((a, b) => a.date_ymd - b.date_ymd));
    setOvDate("");
  }

  async function saveSchedule() {
    if (!active) return;
    onError(null);
    setSavedNotice(false);
    try {
      await apiFetch(`/api/v1/schedules/${active.id}`, {
        method: "PATCH",
        body: JSON.stringify({ name, timezone, weekly, overrides }),
      });
      await onRefresh();
      setSavedNotice(true);
      setTimeout(() => setSavedNotice(false), 2500);
    } catch (err) {
      onError(err instanceof Error ? err.message : "Failed to save schedule");
    }
  }

  async function createSchedule(e: React.FormEvent) {
    e.preventDefault();
    if (!newName.trim()) return;
    onError(null);
    try {
      const created = await apiFetch<ScheduleItem>("/api/v1/schedules", {
        method: "POST",
        body: JSON.stringify({
          name: newName.trim(),
          timezone: defaultTimezone,
          weekly: [
            { weekday: 1, start_min: 540, end_min: 1020 },
            { weekday: 2, start_min: 540, end_min: 1020 },
            { weekday: 3, start_min: 540, end_min: 1020 },
            { weekday: 4, start_min: 540, end_min: 1020 },
            { weekday: 5, start_min: 540, end_min: 1020 },
          ],
        }),
      });
      setNewName("");
      setSelectedId(created.id);
      await onRefresh();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Failed to create schedule");
    }
  }

  return (
    <div className="grid-sidebar">
      <div className="card">
        <h3 style={{ marginTop: 0 }}>Schedules</h3>
        {schedules.map((s) => (
          <div className="row" key={s.id}>
            <button
              type="button"
              className={`list-select-btn ${active?.id === s.id ? "active" : ""}`}
              onClick={() => setSelectedId(s.id)}
            >
              <span>{s.name}</span>
              {s.is_default && <span className="badge badge-ok">Default</span>}
            </button>
          </div>
        ))}

        <form onSubmit={createSchedule} style={{ marginTop: 14, display: "flex", gap: 8 }}>
          <input
            className="input"
            placeholder="New schedule name"
            value={newName}
            onChange={(e) => setNewName(e.target.value)}
          />
          <Button className="btn" type="submit">Add</Button>
        </form>
      </div>

      {active && (
        <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
          <div className="card">
            <div className="section-header" style={{ marginBottom: 14 }}>
              <div style={{ display: "flex", gap: 10, flex: 1, flexWrap: "wrap" }}>
                <input
                  className="input"
                  style={{ maxWidth: 220 }}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  aria-label="Schedule name"
                />
                <input
                  className="input"
                  style={{ maxWidth: 220 }}
                  value={timezone}
                  onChange={(e) => setTimezone(e.target.value)}
                  aria-label="Schedule timezone"
                />
              </div>
              <Button className="btn btn-primary" onClick={saveSchedule}>
                {savedNotice ? "Saved" : "Save schedule"}
              </Button>
            </div>

            <h3 style={{ margin: "0 0 8px", fontSize: "0.95rem" }}>Weekly Hours</h3>
            {WEEKDAYS.map((label, wd) => {
              const dayWins = windowsForDay(wd);
              const enabled = dayWins.length > 0;
              return (
                <div className="row" key={label} style={{ alignItems: "flex-start" }}>
                  <label style={{ display: "flex", alignItems: "center", gap: 8, width: 120, paddingTop: 6, fontSize: "0.9rem" }}>
                    <input
                      type="checkbox"
                      checked={enabled}
                      onChange={(e) => toggleDay(wd, e.target.checked)}
                    />
                    <strong>{label.slice(0, 3)}</strong>
                  </label>
                  <div style={{ flex: 1, display: "flex", flexDirection: "column", gap: 6 }}>
                    {!enabled ? (
                      <span className="muted" style={{ paddingTop: 6 }}>Unavailable</span>
                    ) : (
                      dayWins.map((w, idx) => (
                        <div key={idx} style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                          <input
                            type="time"
                            className="input"
                            style={{ width: 120 }}
                            value={minToTimeStr(w.start_min)}
                            onChange={(e) => updateInterval(wd, idx, "start_min", timeStrToMin(e.target.value))}
                          />
                          <span className="muted">–</span>
                          <input
                            type="time"
                            className="input"
                            style={{ width: 120 }}
                            value={minToTimeStr(w.end_min)}
                            onChange={(e) => updateInterval(wd, idx, "end_min", timeStrToMin(e.target.value))}
                          />
                          <button type="button" className="btn" onClick={() => removeInterval(wd, idx)}>
                            ×
                          </button>
                          {idx === dayWins.length - 1 && (
                            <button type="button" className="btn" onClick={() => addInterval(wd)}>
                              + Split
                            </button>
                          )}
                        </div>
                      ))
                    )}
                  </div>
                </div>
              );
            })}
          </div>

          <div className="card">
            <h3 style={{ marginTop: 0, fontSize: "0.95rem" }}>Date Overrides</h3>
            <p className="muted" style={{ marginTop: 0, fontSize: "0.85rem" }}>
              Block a day off or set custom hours for a single date. Remember to click Save schedule above.
            </p>
            <form onSubmit={addOverride} style={{ display: "flex", gap: 8, flexWrap: "wrap", alignItems: "center", marginBottom: 12 }}>
              <input type="date" className="input" style={{ width: 155 }} required value={ovDate} onChange={(e) => setOvDate(e.target.value)} />
              <label style={{ display: "flex", alignItems: "center", gap: 6, fontSize: "0.85rem" }}>
                <input type="checkbox" checked={ovUnavailable} onChange={(e) => setOvUnavailable(e.target.checked)} />
                Day off
              </label>
              {!ovUnavailable && (
                <>
                  <input type="time" className="input" style={{ width: 115 }} value={ovStart} onChange={(e) => setOvStart(e.target.value)} />
                  <span className="muted">–</span>
                  <input type="time" className="input" style={{ width: 115 }} value={ovEnd} onChange={(e) => setOvEnd(e.target.value)} />
                </>
              )}
              <Button className="btn" type="submit">Add override</Button>
            </form>

            {overrides.length === 0 ? (
              <p className="muted" style={{ margin: 0, fontSize: "0.85rem" }}>No date overrides.</p>
            ) : (
              overrides.map((ov) => (
                <div className="row" key={ov.date_ymd}>
                  <div>
                    <strong>{formatYMD(ov.date_ymd)}</strong>{" "}
                    {ov.unavailable ? (
                      <span className="badge badge-warn">Unavailable</span>
                    ) : (
                      <span className="badge">
                        {(ov.windows || []).map((w) => `${minToTimeStr(w.start_min)}–${minToTimeStr(w.end_min)}`).join(", ")}
                      </span>
                    )}
                  </div>
                  <button
                    type="button"
                    className="btn btn-danger"
                    onClick={() => setOverrides((prev) => prev.filter((x) => x.date_ymd !== ov.date_ymd))}
                  >
                    Remove
                  </button>
                </div>
              ))
            )}
          </div>
        </div>
      )}
    </div>
  );
}
