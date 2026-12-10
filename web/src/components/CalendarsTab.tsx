import React, { useEffect, useState } from "react";
import { Button } from "@ui-sdk/react/button";
import { apiFetch, type CalendarItem, type ConnectionItem, type NativeCalendarItem } from "../api";

interface CalendarsTabProps {
  connections: ConnectionItem[];
  onRefresh: () => Promise<void>;
  onError: (msg: string | null) => void;
}

export function CalendarsTab({ connections, onRefresh, onError }: CalendarsTabProps) {
  const [statusMsg, setStatusMsg] = useState<string | null>(null);
  const [nativeCals, setNativeCals] = useState<NativeCalendarItem[]>([]);
  const [newCalName, setNewCalName] = useState("");
  const [copiedFeedId, setCopiedFeedId] = useState<string | null>(null);

  async function loadNativeCalendars() {
    try {
      const res = await apiFetch<{ native_calendars: NativeCalendarItem[] }>("/api/v1/native-calendars");
      setNativeCals(res.native_calendars || []);
    } catch {
      // ignore initial load error; shown via main error handler on mutation
    }
  }

  useEffect(() => {
    loadNativeCalendars();
  }, []);

  async function createNativeCalendar(e: React.FormEvent) {
    e.preventDefault();
    if (!newCalName.trim()) return;
    onError(null);
    try {
      await apiFetch("/api/v1/native-calendars", {
        method: "POST",
        body: JSON.stringify({ name: newCalName.trim() }),
      });
      setNewCalName("");
      await loadNativeCalendars();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not create calendar");
    }
  }

  async function toggleNativeConflict(cal: NativeCalendarItem) {
    onError(null);
    try {
      await apiFetch(`/api/v1/native-calendars/${cal.id}`, {
        method: "PATCH",
        body: JSON.stringify({ check_conflicts: !cal.check_conflicts }),
      });
      await loadNativeCalendars();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not update calendar");
    }
  }

  async function rotateFeed(cal: NativeCalendarItem) {
    onError(null);
    try {
      await apiFetch(`/api/v1/native-calendars/${cal.id}`, {
        method: "PATCH",
        body: JSON.stringify({ rotate_feed_token: true }),
      });
      setStatusMsg(`Rotated secret .ics feed URL for "${cal.name}". Previous link is now revoked.`);
      await loadNativeCalendars();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not rotate feed URL");
    }
  }

  function copyFeedURL(cal: NativeCalendarItem) {
    navigator.clipboard?.writeText(cal.feed_url).catch(() => {});
    setCopiedFeedId(cal.id);
    window.setTimeout(() => setCopiedFeedId((cur) => (cur === cal.id ? null : cur)), 1800);
  }

  async function startConnect(provider: "google" | "microsoft") {
    onError(null);
    setStatusMsg(null);
    try {
      const res = await apiFetch<{ authorize_url: string }>(`/api/v1/connections/${provider}/start`, {
        method: "POST",
      });
      window.location.href = res.authorize_url;
    } catch (err) {
      onError(err instanceof Error ? err.message : `Could not connect ${provider}`);
    }
  }

  async function toggleConflict(cal: CalendarItem) {
    onError(null);
    try {
      await apiFetch(`/api/v1/calendars/${cal.id}`, {
        method: "PATCH",
        body: JSON.stringify({ check_conflicts: !cal.check_conflicts }),
      });
      await onRefresh();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Failed to update calendar");
    }
  }

  async function setWriteTarget(cal: CalendarItem) {
    onError(null);
    try {
      await apiFetch(`/api/v1/calendars/${cal.id}`, {
        method: "PATCH",
        body: JSON.stringify({ write_bookings: true, check_conflicts: true }),
      });
      await onRefresh();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Failed to set booking calendar");
    }
  }

  async function syncConnection(connId: string) {
    onError(null);
    setStatusMsg(null);
    try {
      const res = await apiFetch<{ checked: number; moved: number; cancelled: number; events_synced?: number }>(
        `/api/v1/connections/${connId}/sync`,
        { method: "POST" },
      );
      setStatusMsg(
        `Synced ${res.events_synced ?? 0} calendar events and checked ${res.checked} bookings (${res.moved} moved, ${res.cancelled} cancelled).`,
      );
      await onRefresh();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Sync failed");
    }
  }

  return (
    <div className="stack">
      <div className="panel">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">Native VisiCal Calendars</h2>
            <div className="muted" style={{ fontSize: 12, marginTop: 2 }}>
              Built-in private calendars stored in VisiCal — automatically block booking conflicts and export a secret .ics feed for Apple Calendar, iOS, or Thunderbird.
            </div>
          </div>
          <form onSubmit={createNativeCalendar} style={{ display: "flex", gap: 6 }}>
            <input
              className="input"
              style={{ width: 170 }}
              placeholder="New calendar name"
              value={newCalName}
              onChange={(e) => setNewCalName(e.target.value)}
            />
            <Button className="btn btn-sm" type="submit">
              + Add
            </Button>
          </form>
        </div>
        {nativeCals.length === 0 ? (
          <div className="empty-state">Loading native calendars…</div>
        ) : (
          nativeCals.map((cal) => (
            <div className="list-row" key={cal.id}>
              <div className="row-main">
                <span
                  className="status-dot"
                  style={{ background: cal.color || "var(--accent)", boxShadow: "none" }}
                />
                <div style={{ minWidth: 0 }}>
                  <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                    <span className="row-title">{cal.name}</span>
                    {cal.is_default && <span className="badge badge-accent">Default</span>}
                    <span className="badge">{cal.timezone}</span>
                  </div>
                  <div className="row-sub mono" style={{ fontSize: 11.5, overflow: "hidden", textOverflow: "ellipsis" }}>
                    {cal.feed_url}
                  </div>
                </div>
              </div>
              <div style={{ display: "flex", alignItems: "center", gap: 10, flexWrap: "wrap" }}>
                <label
                  style={{ display: "flex", alignItems: "center", gap: 6, fontSize: 12.5, color: "var(--text-secondary)", cursor: "pointer" }}
                  title="Main Calendars block booking slots, feed Up Next & V join, and rank first in / search"
                >
                  <input
                    type="checkbox"
                    checked={cal.check_conflicts}
                    onChange={() => toggleNativeConflict(cal)}
                  />
                  ★ Main calendar
                </label>
                <Button className="btn btn-sm" onClick={() => copyFeedURL(cal)}>
                  {copiedFeedId === cal.id ? "Copied .ics URL" : "Copy .ics feed"}
                </Button>
                <Button className="btn btn-sm" onClick={() => rotateFeed(cal)}>
                  Rotate URL
                </Button>
              </div>
            </div>
          ))
        )}
      </div>

      <div className="panel">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">Connect a calendar provider</h2>
            <div className="muted" style={{ fontSize: 12, marginTop: 2 }}>
              Check primary &amp; secondary calendars for conflicts, write confirmed bookings, and sync host moves automatically.
            </div>
          </div>
          <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
            <Button className="btn btn-primary" onClick={() => startConnect("google")}>
              + Google Calendar
            </Button>
            <Button className="btn" onClick={() => startConnect("microsoft")}>
              + Microsoft 365 / Outlook
            </Button>
          </div>
        </div>
        {statusMsg && (
          <div className="panel-pad">
            <div className="banner-ok">{statusMsg}</div>
          </div>
        )}
      </div>

      {connections.length === 0 ? (
        <div className="panel">
          <div className="empty-state">
            No external calendars connected yet. VisiCal still prevents double-booking against its own bookings, and connecting Google or Outlook adds live conflict checks and calendar write-back.
          </div>
        </div>
      ) : (
        connections.map((conn) => (
          <div className="panel" key={conn.id}>
            <div className="panel-head">
              <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                <span className={`status-dot ${conn.status === "active" ? "ok" : "warn"}`} />
                <strong style={{ textTransform: "capitalize", fontSize: 13 }}>{conn.provider}</strong>
                <span className="muted mono" style={{ fontSize: 12 }}>{conn.provider_email}</span>
                <span className={`badge ${conn.status === "active" ? "badge-ok" : "badge-warn"}`}>
                  {conn.status}
                </span>
              </div>
              <div style={{ display: "flex", gap: 6 }}>
                <Button className="btn btn-sm" onClick={() => syncConnection(conn.id)}>
                  Sync now
                </Button>
                <Button
                  className="btn btn-sm btn-danger"
                  onClick={async () => {
                    await apiFetch(`/api/v1/connections/${conn.id}`, { method: "DELETE" });
                    await onRefresh();
                  }}
                >
                  Disconnect
                </Button>
              </div>
            </div>

            {(conn.calendars || []).length === 0 ? (
              <div className="empty-state">No calendars discovered for this account.</div>
            ) : (
              (conn.calendars || []).map((cal) => (
                <div className="list-row" key={cal.id}>
                  <div className="row-main">
                    <span className={`status-dot ${cal.write_bookings ? "accent" : cal.check_conflicts ? "ok" : ""}`} />
                    <div style={{ minWidth: 0 }}>
                      <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                        <span className="row-title">{cal.name || cal.external_id}</span>
                        {cal.write_bookings && <span className="badge badge-accent">Receives bookings</span>}
                      </div>
                      <div className="row-sub mono" style={{ fontSize: 11.5 }}>{cal.external_id}</div>
                    </div>
                  </div>
                  <div style={{ display: "flex", alignItems: "center", gap: 12, flexWrap: "wrap" }}>
                    <label
                      style={{ display: "flex", alignItems: "center", gap: 6, fontSize: 12.5, color: "var(--text-secondary)", cursor: "pointer" }}
                      title="Main Calendars block booking slots, feed Up Next & V join, and rank first in / search"
                    >
                      <input
                        type="checkbox"
                        checked={cal.check_conflicts}
                        onChange={() => toggleConflict(cal)}
                      />
                      ★ Main calendar
                    </label>
                    {!cal.write_bookings && (
                      <Button className="btn btn-sm" onClick={() => setWriteTarget(cal)}>
                        Use for bookings
                      </Button>
                    )}
                  </div>
                </div>
              ))
            )}
          </div>
        ))
      )}
    </div>
  );
}
