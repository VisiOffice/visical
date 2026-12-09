import React, { useState } from "react";
import { Button } from "@ui-sdk/react/button";
import { apiFetch, type CalendarItem, type ConnectionItem } from "../api";

interface CalendarsTabProps {
  connections: ConnectionItem[];
  onRefresh: () => Promise<void>;
  onError: (msg: string | null) => void;
}

export function CalendarsTab({ connections, onRefresh, onError }: CalendarsTabProps) {
  const [statusMsg, setStatusMsg] = useState<string | null>(null);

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
      const res = await apiFetch<{ checked: number; moved: number; cancelled: number }>(
        `/api/v1/connections/${connId}/sync`,
        { method: "POST" },
      );
      setStatusMsg(
        `Synced: checked ${res.checked} bookings (${res.moved} moved, ${res.cancelled} cancelled).`,
      );
      await onRefresh();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Sync failed");
    }
  }

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
      <div className="card">
        <div className="section-header">
          <div>
            <h2 style={{ margin: 0 }}>Connected Calendars</h2>
            <p className="muted" style={{ margin: "4px 0 0" }}>
              Check any number of calendars for conflicts and choose one calendar to receive booked events.
            </p>
          </div>
          <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
            <Button className="btn btn-primary" onClick={() => startConnect("google")}>
              + Connect Google Calendar
            </Button>
            <Button className="btn btn-primary" onClick={() => startConnect("microsoft")}>
              + Connect Microsoft 365 / Outlook
            </Button>
          </div>
        </div>

        {statusMsg && (
          <div className="banner-ok" style={{ marginTop: 12 }}>
            {statusMsg}
          </div>
        )}
      </div>

      {connections.length === 0 ? (
        <div className="card">
          <p className="muted" style={{ margin: 0 }}>
            No calendars connected yet. VisiCal still prevents double bookings against its own booking
            records, and connecting Google or Microsoft 365 adds live conflict checking and calendar write-back.
          </p>
        </div>
      ) : (
        connections.map((conn) => (
          <div className="card" key={conn.id}>
            <div className="section-header" style={{ marginBottom: 12 }}>
              <div>
                <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                  <strong style={{ textTransform: "capitalize" }}>{conn.provider}</strong>
                  <span>{conn.provider_email}</span>
                  <span className={`badge ${conn.status === "active" ? "badge-ok" : "badge-warn"}`}>
                    {conn.status}
                  </span>
                </div>
              </div>
              <div style={{ display: "flex", gap: 8 }}>
                <Button className="btn" onClick={() => syncConnection(conn.id)}>
                  Sync now
                </Button>
                <Button
                  className="btn btn-danger"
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
              <p className="muted" style={{ margin: 0 }}>No calendars discovered for this account.</p>
            ) : (
              (conn.calendars || []).map((cal) => (
                <div className="row" key={cal.id}>
                  <div>
                    <strong>{cal.name || cal.external_id}</strong>
                    {cal.write_bookings && (
                      <span className="badge badge-ok" style={{ marginLeft: 8 }}>
                        Receives bookings
                      </span>
                    )}
                    <div className="muted" style={{ fontSize: "0.8rem" }}>
                      {cal.external_id}
                    </div>
                  </div>
                  <div style={{ display: "flex", alignItems: "center", gap: 12, flexWrap: "wrap" }}>
                    <label style={{ display: "flex", alignItems: "center", gap: 6, fontSize: "0.85rem", cursor: "pointer" }}>
                      <input
                        type="checkbox"
                        checked={cal.check_conflicts}
                        onChange={() => toggleConflict(cal)}
                      />
                      Check conflicts
                    </label>
                    {!cal.write_bookings && (
                      <Button className="btn" onClick={() => setWriteTarget(cal)}>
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
