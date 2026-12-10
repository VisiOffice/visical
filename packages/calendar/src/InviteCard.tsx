import React, { useEffect, useState } from "react";
import {
  detectLocalTZ,
  formatShortDate,
  formatShortTime,
  vcFetch,
  type VisiCalClientOptions,
} from "./client";

export interface InviteAttendee {
  name?: string;
  email: string;
  rsvp?: string;
}

export interface ParsedInvite {
  method: string;
  uid: string;
  sequence: number;
  title: string;
  description?: string;
  location?: string;
  meeting_url?: string;
  start_utc: number;
  end_utc: number;
  all_day: boolean;
  timezone: string;
  rrule?: string;
  organizer_name?: string;
  organizer_email?: string;
  attendees: InviteAttendee[];
}

export interface InviteConflict {
  title: string;
  start_utc: number;
  end_utc: number;
  source: string;
}

export interface InviteIngestResult {
  invite: ParsedInvite;
  existing_event_id: string;
  current_rsvp: "needs_action" | "accepted" | "tentative" | "declined" | string;
  has_conflict: boolean;
  conflicts: InviteConflict[];
}

export interface InviteRSVPResult {
  event: Record<string, unknown>;
  rsvp_status: "accepted" | "tentative" | "declined";
  organizer_email: string;
  reply_subject: string;
  reply_ics: string;
}

export interface InviteCardProps extends VisiCalClientOptions {
  /** Raw RFC 5545 .ics calendar invite payload (e.g. from text/calendar email part). */
  ics: string;
  /** Display timezone (IANA). Defaults to browser local timezone. */
  timezone?: string;
  /** Theme mode: "auto" follows OS preference, or pin "light" / "dark". */
  theme?: "auto" | "light" | "dark";
  /** Optional native calendar ID to save the accepted event into. */
  calendarId?: string;
  /** Called after VisiCal saves the RSVP and generates the RFC 5545 METHOD:REPLY payload. */
  onRSVP?: (result: InviteRSVPResult) => void;
  className?: string;
}

const RSVP_LABELS: Record<string, string> = {
  accepted: "Accepted",
  tentative: "Maybe",
  declined: "Declined",
  needs_action: "Not responded",
};

export function InviteCard({
  ics,
  apiBaseUrl,
  authToken,
  timezone,
  theme = "auto",
  calendarId,
  onRSVP,
  className,
}: InviteCardProps) {
  const tz = timezone || detectLocalTZ();
  const [data, setData] = useState<InviteIngestResult | null>(null);
  const [loading, setLoading] = useState(true);
  const [submitting, setSubmitting] = useState<"accepted" | "tentative" | "declined" | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [rsvpState, setRsvpState] = useState<string>("needs_action");

  useEffect(() => {
    let active = true;
    if (!ics.trim()) {
      setLoading(false);
      setError("Empty calendar invite");
      return;
    }
    setLoading(true);
    setError(null);
    vcFetch<InviteIngestResult>(
      { apiBaseUrl, authToken },
      "/api/v1/invites/ingest",
      {
        method: "POST",
        body: JSON.stringify({ ics }),
      },
    )
      .then((res) => {
        if (!active) return;
        setData(res);
        setRsvpState(res.current_rsvp || "needs_action");
      })
      .catch((err) => {
        if (!active) return;
        setError(err instanceof Error ? err.message : "Could not parse calendar invite");
      })
      .finally(() => {
        if (active) setLoading(false);
      });

    return () => {
      active = false;
    };
  }, [ics, apiBaseUrl, authToken]);

  async function handleRSVP(status: "accepted" | "tentative" | "declined") {
    setSubmitting(status);
    setError(null);
    try {
      const res = await vcFetch<InviteRSVPResult>(
        { apiBaseUrl, authToken },
        "/api/v1/invites/rsvp",
        {
          method: "POST",
          body: JSON.stringify({
            ics,
            status,
            calendar_id: calendarId || undefined,
          }),
        },
      );
      setRsvpState(res.rsvp_status);
      onRSVP?.(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to save RSVP");
    } finally {
      setSubmitting(null);
    }
  }

  const rootClass = className ? `vc-embed ${className}` : "vc-embed";

  if (loading) {
    return (
      <div className={rootClass} data-vc-theme={theme}>
        <div className="vc-em-pad">
          <div className="vc-em-muted">Checking calendar invite and availability...</div>
        </div>
      </div>
    );
  }

  if (error && !data) {
    return (
      <div className={rootClass} data-vc-theme={theme}>
        <div className="vc-em-pad">
          <div className="vc-em-error">{error}</div>
        </div>
      </div>
    );
  }

  if (!data) return null;

  const { invite, has_conflict, conflicts } = data;
  const dateLabel = formatShortDate(invite.start_utc, tz);
  const timeLabel = invite.all_day
    ? "All day"
    : `${formatShortTime(invite.start_utc, tz)} - ${formatShortTime(invite.end_utc, tz)}`;
  const organizer = invite.organizer_name
    ? invite.organizer_email
      ? `${invite.organizer_name} (${invite.organizer_email})`
      : invite.organizer_name
    : invite.organizer_email || "";

  return (
    <div className={rootClass} data-vc-theme={theme}>
      <div className="vc-em-pad">
        <div className="vc-em-head">
          <h4 className="vc-em-title">{invite.title || "Calendar invitation"}</h4>
          {has_conflict ? (
            <span className="vc-em-badge warn" title={conflicts.map((c) => c.title).join(", ")}>
              Conflicts with {conflicts[0]?.title || "another event"}
              {conflicts.length > 1 ? ` (+${conflicts.length - 1})` : ""}
            </span>
          ) : (
            <span className="vc-em-badge ok">Free during this time</span>
          )}
        </div>

        <div className="vc-em-row">
          <span className="vc-em-mono">{dateLabel}</span>
          <span className="vc-em-muted">·</span>
          <span className="vc-em-mono">{timeLabel}</span>
          <span className="vc-em-muted">({tz})</span>
        </div>

        {organizer && <div className="vc-em-muted">Organizer: {organizer}</div>}
        {invite.location && <div className="vc-em-muted">Location: {invite.location}</div>}
        {invite.rrule && <div className="vc-em-muted">Repeats: {invite.rrule}</div>}

        {error && <div className="vc-em-error">{error}</div>}

        <div className="vc-em-head" style={{ marginTop: 2 }}>
          <div className="vc-em-row">
            <button
              type="button"
              className={`vc-em-btn${rsvpState === "accepted" ? " primary" : ""}`}
              disabled={submitting !== null}
              onClick={() => handleRSVP("accepted")}
            >
              {submitting === "accepted" ? "Saving..." : "Accept"}
            </button>
            <button
              type="button"
              className={`vc-em-btn${rsvpState === "tentative" ? " primary" : ""}`}
              disabled={submitting !== null}
              onClick={() => handleRSVP("tentative")}
            >
              {submitting === "tentative" ? "Saving..." : "Maybe"}
            </button>
            <button
              type="button"
              className={`vc-em-btn${rsvpState === "declined" ? " primary" : ""}`}
              disabled={submitting !== null}
              onClick={() => handleRSVP("declined")}
            >
              {submitting === "declined" ? "Saving..." : "Decline"}
            </button>
          </div>

          <div className="vc-em-row">
            {invite.meeting_url && (
              <a
                className="vc-em-btn"
                href={invite.meeting_url}
                target="_blank"
                rel="noopener noreferrer"
              >
                Join meeting
              </a>
            )}
            {rsvpState && rsvpState !== "needs_action" && (
              <span className="vc-em-badge">{RSVP_LABELS[rsvpState] || rsvpState}</span>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
