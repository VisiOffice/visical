import React, { useEffect, useState } from "react";
import { Button } from "@ui-sdk/react/button";
import type { SlotInterval } from "@visioffice/booking";
import { apiFetch } from "../api";

interface PublicManageBookingProps {
  mode: "cancel" | "reschedule";
  token: string;
}

interface TokenBookingSummary {
  id: string;
  status: string;
  start_utc: number;
  end_utc: number;
  invitee_timezone: string;
  owner_slug: string;
  owner_name: string;
  event_slug: string;
  event_name: string;
  duration_min: number;
  location_value: string;
}

export function PublicManageBooking({ mode, token }: PublicManageBookingProps) {
  const [info, setInfo] = useState<TokenBookingSummary | null>(null);
  const [slots, setSlots] = useState<SlotInterval[]>([]);
  const [selectedStart, setSelectedStart] = useState<number | null>(null);
  const [doneMsg, setDoneMsg] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    async function load() {
      setLoading(true);
      setError(null);
      try {
        const data = await apiFetch<TokenBookingSummary>(`/api/v1/public/bookings/token/${encodeURIComponent(token)}`);
        setInfo(data);
        if (mode === "reschedule" && data.status !== "cancelled") {
          const now = new Date();
          const end = new Date(now.getTime() + 14 * 86400 * 1000);
          const s = await apiFetch<{ slots: SlotInterval[] }>(
            `/api/v1/public/events/${encodeURIComponent(data.owner_slug)}/${encodeURIComponent(data.event_slug)}/slots?start=${encodeURIComponent(now.toISOString())}&end=${encodeURIComponent(end.toISOString())}`,
          );
          setSlots(s.slots || []);
        }
      } catch (e) {
        setError(e instanceof Error ? e.message : "Booking link is invalid or expired.");
      } finally {
        setLoading(false);
      }
    }
    load();
  }, [mode, token]);

  async function confirmCancel() {
    setError(null);
    try {
      await apiFetch(`/api/v1/public/bookings/cancel/${encodeURIComponent(token)}`, { method: "POST" });
      setDoneMsg("Your booking has been cancelled and the host has been notified.");
    } catch (e) {
      setError(e instanceof Error ? e.message : "Cancellation failed.");
    }
  }

  async function confirmReschedule() {
    if (!selectedStart) return;
    setError(null);
    try {
      await apiFetch(`/api/v1/public/bookings/reschedule/${encodeURIComponent(token)}`, {
        method: "POST",
        body: JSON.stringify({ start_utc: selectedStart }),
      });
      setDoneMsg("Your booking has been rescheduled. Updated calendar details are on the way.");
    } catch (e) {
      setError(e instanceof Error ? e.message : "Reschedule failed (that slot may have just been taken).");
    }
  }

  if (loading) {
    return <div className="app-shell" style={{ maxWidth: 560, paddingTop: 48 }}>Loading booking…</div>;
  }

  return (
    <div className="app-shell" style={{ maxWidth: 580, paddingTop: 48 }}>
      <div className="card">
        <div className="brand" style={{ marginBottom: 12 }}>VisiCal</div>
        {error && <div className="vc-error" style={{ marginBottom: 12 }}>{error}</div>}
        {doneMsg ? (
          <div className="banner-ok">{doneMsg}</div>
        ) : !info ? (
          <p className="muted">This booking link could not be found.</p>
        ) : (
          <>
            <h2 style={{ marginTop: 0 }}>
              {mode === "cancel" ? "Cancel booking" : "Reschedule booking"}
            </h2>
            <p style={{ margin: "0 0 16px" }}>
              <strong>{info.event_name}</strong> with {info.owner_name} ({info.duration_min} min)
              <br />
              <span className="muted">
                Currently scheduled:{" "}
                {new Date(info.start_utc * 1000).toLocaleString(undefined, {
                  timeZone: info.invitee_timezone || undefined,
                  weekday: "short",
                  month: "short",
                  day: "numeric",
                  hour: "numeric",
                  minute: "2-digit",
                })}{" "}
                ({info.invitee_timezone})
              </span>
            </p>

            {info.status === "cancelled" ? (
              <p className="muted">This booking is already cancelled.</p>
            ) : mode === "cancel" ? (
              <Button className="btn btn-danger" onClick={confirmCancel}>
                Confirm cancellation
              </Button>
            ) : (
              <div>
                <h3 style={{ margin: "0 0 8px", fontSize: "0.95rem" }}>Pick a new time</h3>
                <div style={{ display: "flex", flexWrap: "wrap", gap: 8, marginBottom: 16, maxHeight: 280, overflowY: "auto" }}>
                  {slots.slice(0, 60).map((s) => (
                    <button
                      key={s.start_utc}
                      type="button"
                      className={`slot-chip ${selectedStart === s.start_utc ? "selected" : ""}`}
                      onClick={() => setSelectedStart(s.start_utc)}
                    >
                      {new Date(s.start_utc * 1000).toLocaleString(undefined, {
                        timeZone: info.invitee_timezone || undefined,
                        weekday: "short",
                        month: "short",
                        day: "numeric",
                        hour: "numeric",
                        minute: "2-digit",
                      })}
                    </button>
                  ))}
                </div>
                <Button className="btn btn-primary" disabled={!selectedStart} onClick={confirmReschedule}>
                  Confirm new time
                </Button>
              </div>
            )}
          </>
        )}
      </div>
    </div>
  );
}
