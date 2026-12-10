import React, { useState } from "react";
import { Button } from "@ui-sdk/react/button";
import { apiFetch, type EventQuestion, type EventType, type ScheduleItem } from "../api";

interface EventTypeEditorProps {
  eventType: EventType;
  ownerSlug: string;
  bookingOrigin: string;
  schedules: ScheduleItem[];
  onSaved: (updated: EventType) => Promise<void>;
  onDeleted: () => Promise<void>;
  onCancel: () => void;
  onError: (msg: string | null) => void;
}

const LOCATION_TYPES: Array<{ value: string; label: string; placeholder: string }> = [
  { value: "google_meet", label: "Google Meet", placeholder: "Google Meet" },
  { value: "teams", label: "Microsoft Teams", placeholder: "Microsoft Teams" },
  { value: "custom", label: "Video call / Custom URL", placeholder: "Zoom link, Video call, or meeting URL" },
  { value: "phone", label: "Phone call", placeholder: "Host will call invitee, or dial-in number" },
  { value: "in_person", label: "In person", placeholder: "123 Main St, Suite 400" },
];

function makeQuestionId(): string {
  return "q_" + Math.random().toString(36).slice(2, 10);
}

export function EventTypeEditor({
  eventType,
  ownerSlug,
  bookingOrigin,
  schedules,
  onSaved,
  onDeleted,
  onCancel,
  onError,
}: EventTypeEditorProps) {
  const [name, setName] = useState(eventType.name);
  const [slug, setSlug] = useState(eventType.slug);
  const [description, setDescription] = useState(eventType.description || "");
  const [active, setActive] = useState(eventType.active);

  const [scheduleId, setScheduleId] = useState(eventType.schedule_id || schedules[0]?.id || "");
  const [durationMin, setDurationMin] = useState(eventType.duration_min || 30);
  const [stepMin, setStepMin] = useState(eventType.step_min || eventType.duration_min || 30);
  const [bufferBeforeMin, setBufferBeforeMin] = useState(eventType.buffer_before_min || 0);
  const [bufferAfterMin, setBufferAfterMin] = useState(eventType.buffer_after_min || 0);
  const [minNoticeMin, setMinNoticeMin] = useState(eventType.min_notice_min || 0);
  const [maxAdvanceDays, setMaxAdvanceDays] = useState(eventType.max_advance_days || 60);
  const [maxBookingsPerDay, setMaxBookingsPerDay] = useState(eventType.max_bookings_per_day || 0);

  const [locationType, setLocationType] = useState(eventType.location_type || "custom");
  const [locationValue, setLocationValue] = useState(eventType.location_value || "");

  const [requiresApproval, setRequiresApproval] = useState(eventType.requires_approval);
  const [holdExpiryMin, setHoldExpiryMin] = useState(eventType.hold_expiry_min || 1440);
  const [reminderOffsets, setReminderOffsets] = useState<number[]>(() =>
    eventType.reminder_offsets_min !== undefined ? [...eventType.reminder_offsets_min] : [1440, 60],
  );
  const [followupOffsetMin, setFollowupOffsetMin] = useState<number>(eventType.followup_offset_min || 0);
  const [redirectUrl, setRedirectUrl] = useState<string>(eventType.redirect_url || "");

  const [questions, setQuestions] = useState<EventQuestion[]>(() =>
    (eventType.questions || []).map((q) => ({
      id: q.id || makeQuestionId(),
      label: q.label || "",
      type: q.type === "textarea" || q.type === "select" ? q.type : "text",
      required: Boolean(q.required),
      options: q.options ? [...q.options] : [],
    })),
  );

  const [saving, setSaving] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [deleting, setDeleting] = useState(false);

  const selectedLocMeta =
    LOCATION_TYPES.find((l) => l.value === locationType) || LOCATION_TYPES[2];

  function addQuestion() {
    setQuestions((prev) => [
      ...prev,
      { id: makeQuestionId(), label: "", type: "text", required: false, options: [] },
    ]);
  }

  function updateQuestion(idx: number, patch: Partial<EventQuestion>) {
    setQuestions((prev) => prev.map((q, i) => (i === idx ? { ...q, ...patch } : q)));
  }

  function moveQuestion(idx: number, dir: -1 | 1) {
    const next = idx + dir;
    if (next < 0 || next >= questions.length) return;
    setQuestions((prev) => {
      const copy = [...prev];
      const [item] = copy.splice(idx, 1);
      copy.splice(next, 0, item);
      return copy;
    });
  }

  function removeQuestion(idx: number) {
    setQuestions((prev) => prev.filter((_, i) => i !== idx));
  }

  async function handleSave(e: React.FormEvent) {
    e.preventDefault();
    onError(null);
    setSaving(true);
    try {
      const cleanedQuestions: EventQuestion[] = questions
        .map((q) => ({
          id: q.id || makeQuestionId(),
          label: q.label.trim(),
          type: q.type,
          required: q.required,
          options:
            q.type === "select"
              ? (q.options || []).map((o) => o.trim()).filter(Boolean)
              : undefined,
        }))
        .filter((q) => q.label.length > 0);

      const updated = await apiFetch<EventType>(`/api/v1/event-types/${eventType.id}`, {
        method: "PATCH",
        body: JSON.stringify({
          schedule_id: scheduleId || undefined,
          slug: slug.trim().toLowerCase(),
          name: name.trim(),
          description: description.trim(),
          duration_min: Math.max(5, Number(durationMin) || 30),
          step_min: Math.max(5, Number(stepMin) || 15),
          buffer_before_min: Math.max(0, Number(bufferBeforeMin) || 0),
          buffer_after_min: Math.max(0, Number(bufferAfterMin) || 0),
          min_notice_min: Math.max(0, Number(minNoticeMin) || 0),
          max_advance_days: Math.max(1, Number(maxAdvanceDays) || 60),
          max_bookings_per_day: Math.max(0, Number(maxBookingsPerDay) || 0),
          location_type: locationType,
          location_value: locationValue.trim(),
          questions: cleanedQuestions,
          requires_approval: requiresApproval,
          hold_expiry_min: Math.max(15, Number(holdExpiryMin) || 1440),
          reminder_offsets_min: reminderOffsets,
          followup_offset_min: Math.max(0, Number(followupOffsetMin) || 0),
          redirect_url: redirectUrl.trim(),
          active,
        }),
      });
      await onSaved(updated);
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not save event type.");
    } finally {
      setSaving(false);
    }
  }

  async function handleDelete() {
    onError(null);
    setDeleting(true);
    try {
      await apiFetch(`/api/v1/event-types/${eventType.id}`, { method: "DELETE" });
      await onDeleted();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not delete event type.");
      setDeleting(false);
      setConfirmDelete(false);
    }
  }

  const displayOrigin = bookingOrigin.replace(/^https?:\/\//, "");
  const cleanSlug = slug.trim().toLowerCase() || eventType.slug;

  return (
    <form onSubmit={handleSave} className="stack" style={{ gap: 16 }}>
      <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 12, flexWrap: "wrap" }}>
        <Button className="btn btn-sm" type="button" onClick={onCancel}>
          &larr; All event types
        </Button>
        <div style={{ display: "flex", alignItems: "center", gap: 10 }}>
          <label style={{ display: "flex", alignItems: "center", gap: 7, fontSize: 12.5, color: "var(--text-secondary)", cursor: "pointer" }}>
            <input
              type="checkbox"
              checked={active}
              onChange={(e) => setActive(e.target.checked)}
            />
            <span>{active ? "Active (bookable)" : "Paused (hidden from public)"}</span>
          </label>
          <Button className="btn btn-primary btn-sm" type="submit" disabled={saving}>
            {saving ? "Saving…" : "Save changes"}
          </Button>
        </div>
      </div>

      {/* Basics & Location */}
      <div className="panel">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">Details &amp; Location</h2>
            <p className="panel-sub mono" style={{ fontSize: 11.5 }}>
              {displayOrigin}/{ownerSlug}/{cleanSlug}
            </p>
          </div>
        </div>
        <div className="panel-pad stack" style={{ gap: 12 }}>
          <div className="grid-2" style={{ gap: 12 }}>
            <div>
              <label className="field-label">Event name</label>
              <input
                className="input"
                required
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </div>
            <div>
              <label className="field-label">URL slug</label>
              <input
                className="input mono"
                required
                pattern="[a-z0-9][a-z0-9-]{1,62}[a-z0-9]"
                title="Lowercase letters, numbers, and hyphens (3–64 characters)"
                value={slug}
                onChange={(e) => setSlug(e.target.value)}
              />
            </div>
          </div>

          <div>
            <label className="field-label">Description (shown on booking page)</label>
            <textarea
              className="input"
              rows={2}
              placeholder="What should invitees expect from this meeting?"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
          </div>

          <div className="grid-2" style={{ gap: 12 }}>
            <div>
              <label className="field-label">Location type</label>
              <select
                className="input"
                value={locationType}
                onChange={(e) => {
                  const next = e.target.value;
                  setLocationType(next);
                  if (!locationValue.trim() || locationValue === "Video call" || locationValue === "Google Meet" || locationValue === "Microsoft Teams") {
                    if (next === "google_meet") setLocationValue("Google Meet");
                    else if (next === "teams") setLocationValue("Microsoft Teams");
                  }
                }}
              >
                {LOCATION_TYPES.map((lt) => (
                  <option key={lt.value} value={lt.value}>
                    {lt.label}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label className="field-label">Location details</label>
              <input
                className="input"
                placeholder={selectedLocMeta.placeholder}
                value={locationValue}
                onChange={(e) => setLocationValue(e.target.value)}
              />
            </div>
          </div>
          {locationType === "google_meet" && (
            <div className="muted" style={{ fontSize: 12 }}>
              Automatically creates a unique Google Meet link per booking when Google Calendar is connected.
            </div>
          )}
          {locationType === "teams" && (
            <div className="muted" style={{ fontSize: 12 }}>
              Automatically creates a unique Microsoft Teams link per booking when Microsoft 365 is connected.
            </div>
          )}

          <div>
            <label className="field-label">Post-booking redirect URL (optional, https://)</label>
            <input
              className="input mono"
              type="url"
              placeholder="https://yourdomain.com/thank-you"
              value={redirectUrl}
              onChange={(e) => setRedirectUrl(e.target.value)}
            />
          </div>
        </div>
      </div>

      {/* Scheduling rules */}
      <div className="panel">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">Availability &amp; Limits</h2>
            <p className="panel-sub">Control which schedule applies, slot increments, buffers, and booking caps.</p>
          </div>
        </div>
        <div className="panel-pad stack" style={{ gap: 12 }}>
          <div className="grid-2" style={{ gap: 12 }}>
            <div>
              <label className="field-label">Availability schedule</label>
              <select
                className="input"
                value={scheduleId}
                onChange={(e) => setScheduleId(e.target.value)}
              >
                {schedules.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name} ({s.timezone})
                  </option>
                ))}
              </select>
            </div>
            <div className="grid-2" style={{ gap: 10 }}>
              <div>
                <label className="field-label">Duration (min)</label>
                <input
                  className="input mono"
                  type="number"
                  min={5}
                  max={480}
                  value={durationMin}
                  onChange={(e) => setDurationMin(Number(e.target.value))}
                />
              </div>
              <div>
                <label className="field-label">Slot interval (min)</label>
                <input
                  className="input mono"
                  type="number"
                  min={5}
                  max={240}
                  step={5}
                  value={stepMin}
                  onChange={(e) => setStepMin(Number(e.target.value))}
                />
              </div>
            </div>
          </div>

          <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fit, minmax(135px, 1fr))", gap: 10 }}>
            <div>
              <label className="field-label">Buffer before (min)</label>
              <input
                className="input mono"
                type="number"
                min={0}
                max={240}
                value={bufferBeforeMin}
                onChange={(e) => setBufferBeforeMin(Number(e.target.value))}
              />
            </div>
            <div>
              <label className="field-label">Buffer after (min)</label>
              <input
                className="input mono"
                type="number"
                min={0}
                max={240}
                value={bufferAfterMin}
                onChange={(e) => setBufferAfterMin(Number(e.target.value))}
              />
            </div>
            <div>
              <label className="field-label">Min notice (min)</label>
              <input
                className="input mono"
                type="number"
                min={0}
                value={minNoticeMin}
                onChange={(e) => setMinNoticeMin(Number(e.target.value))}
              />
            </div>
            <div>
              <label className="field-label">Max advance (days)</label>
              <input
                className="input mono"
                type="number"
                min={1}
                max={365}
                value={maxAdvanceDays}
                onChange={(e) => setMaxAdvanceDays(Number(e.target.value))}
              />
            </div>
            <div>
              <label className="field-label">Max bookings / day</label>
              <input
                className="input mono"
                type="number"
                min={0}
                title="0 means unlimited"
                value={maxBookingsPerDay}
                onChange={(e) => setMaxBookingsPerDay(Number(e.target.value))}
              />
            </div>
          </div>

          <div style={{ display: "flex", alignItems: "center", gap: 16, flexWrap: "wrap", paddingTop: 4 }}>
            <label style={{ display: "flex", alignItems: "center", gap: 8, fontSize: 13, color: "var(--text-primary)", cursor: "pointer" }}>
              <input
                type="checkbox"
                checked={requiresApproval}
                onChange={(e) => setRequiresApproval(e.target.checked)}
              />
              Require host approval before confirming
            </label>
            {requiresApproval && (
              <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                <label className="field-label" style={{ margin: 0 }}>Hold expires after (min):</label>
                <input
                  className="input mono"
                  type="number"
                  min={15}
                  max={10080}
                  style={{ width: 92 }}
                  value={holdExpiryMin}
                  onChange={(e) => setHoldExpiryMin(Number(e.target.value))}
                />
              </div>
            )}
          </div>
        </div>
      </div>

      {/* Reminders & Follow-up */}
      <div className="panel">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">Reminders &amp; Follow-up</h2>
            <p className="panel-sub">Automated email reminders sent before the meeting, plus an optional post-meeting thank-you.</p>
          </div>
        </div>
        <div className="panel-pad stack" style={{ gap: 12 }}>
          <div>
            <div className="field-label" style={{ marginBottom: 8 }}>Pre-meeting email reminders</div>
            <div style={{ display: "flex", gap: 16, flexWrap: "wrap" }}>
              {(
                [
                  [1440, "24 hours before"],
                  [60, "1 hour before"],
                  [15, "15 minutes before"],
                ] as Array<[number, string]>
              ).map(([mins, label]) => {
                const checked = reminderOffsets.includes(mins);
                return (
                  <label key={mins} style={{ display: "inline-flex", alignItems: "center", gap: 7, fontSize: 13, color: "var(--text-primary)", cursor: "pointer" }}>
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={(e) => {
                        if (e.target.checked) {
                          setReminderOffsets((prev) => Array.from(new Set([...prev, mins])).sort((a, b) => b - a));
                        } else {
                          setReminderOffsets((prev) => prev.filter((x) => x !== mins));
                        }
                      }}
                    />
                    {label}
                  </label>
                );
              })}
            </div>
          </div>
          <div style={{ maxWidth: 280 }}>
            <label className="field-label">Post-meeting follow-up email</label>
            <select
              className="input"
              value={followupOffsetMin}
              onChange={(e) => setFollowupOffsetMin(Number(e.target.value))}
            >
              <option value={0}>Off</option>
              <option value={60}>1 hour after meeting ends</option>
              <option value={1440}>24 hours after meeting ends</option>
            </select>
          </div>
        </div>
      </div>

      {/* Custom intake questions */}
      <div className="panel">
        <div className="panel-head">
          <div>
            <h2 className="panel-title">Invitee Questions</h2>
            <p className="panel-sub">Collect extra context on the booking form (name, email, and notes are always included).</p>
          </div>
          <Button className="btn btn-sm" type="button" onClick={addQuestion}>
            + Add question
          </Button>
        </div>
        <div className="panel-pad stack" style={{ gap: 10 }}>
          {questions.length === 0 ? (
            <div className="muted" style={{ fontSize: 12.5 }}>
              No custom questions yet. Click <strong>+ Add question</strong> to ask invitees for company name, agenda, or a dropdown choice.
            </div>
          ) : (
            questions.map((q, idx) => (
              <div
                key={q.id}
                style={{
                  border: "1px solid var(--border)",
                  background: "var(--bg-elevated)",
                  borderRadius: 8,
                  padding: 12,
                  display: "flex",
                  flexDirection: "column",
                  gap: 10,
                }}
              >
                <div style={{ display: "grid", gridTemplateColumns: "1fr 140px auto", gap: 8, alignItems: "center" }}>
                  <input
                    className="input"
                    placeholder="Question label (e.g. Company website or topic)"
                    value={q.label}
                    onChange={(e) => updateQuestion(idx, { label: e.target.value })}
                  />
                  <select
                    className="input"
                    value={q.type}
                    onChange={(e) =>
                      updateQuestion(idx, {
                        type: e.target.value as EventQuestion["type"],
                      })
                    }
                  >
                    <option value="text">Short text</option>
                    <option value="textarea">Long text</option>
                    <option value="select">Dropdown</option>
                  </select>
                  <div style={{ display: "flex", gap: 4 }}>
                    <button
                      type="button"
                      className="btn btn-sm"
                      title="Move up"
                      disabled={idx === 0}
                      onClick={() => moveQuestion(idx, -1)}
                    >
                      &uarr;
                    </button>
                    <button
                      type="button"
                      className="btn btn-sm"
                      title="Move down"
                      disabled={idx === questions.length - 1}
                      onClick={() => moveQuestion(idx, 1)}
                    >
                      &darr;
                    </button>
                    <button
                      type="button"
                      className="btn btn-sm btn-danger"
                      title="Remove question"
                      onClick={() => removeQuestion(idx)}
                    >
                      &times;
                    </button>
                  </div>
                </div>

                {q.type === "select" && (
                  <div>
                    <label className="field-label">Dropdown options (comma-separated)</label>
                    <input
                      className="input"
                      placeholder="Option A, Option B, Option C"
                      value={(q.options || []).join(", ")}
                      onChange={(e) =>
                        updateQuestion(idx, {
                          options: e.target.value.split(",").map((s) => s.trim()),
                        })
                      }
                    />
                  </div>
                )}

                <label style={{ display: "inline-flex", alignItems: "center", gap: 7, fontSize: 12.5, color: "var(--text-secondary)", cursor: "pointer" }}>
                  <input
                    type="checkbox"
                    checked={q.required}
                    onChange={(e) => updateQuestion(idx, { required: e.target.checked })}
                  />
                  Required answer
                </label>
              </div>
            ))
          )}
        </div>
      </div>

      {/* Footer actions + delete */}
      <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 12, flexWrap: "wrap" }}>
        <div>
          {!confirmDelete ? (
            <Button
              className="btn btn-sm btn-danger"
              type="button"
              onClick={() => setConfirmDelete(true)}
            >
              Delete event type
            </Button>
          ) : (
            <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
              <span className="muted" style={{ fontSize: 12.5 }}>Permanently delete this event type?</span>
              <Button className="btn btn-sm btn-danger" type="button" disabled={deleting} onClick={handleDelete}>
                {deleting ? "Deleting…" : "Confirm delete"}
              </Button>
              <Button className="btn btn-sm" type="button" onClick={() => setConfirmDelete(false)}>
                Keep
              </Button>
            </div>
          )}
        </div>
        <div style={{ display: "flex", gap: 8 }}>
          <Button className="btn" type="button" onClick={onCancel}>
            Cancel
          </Button>
          <Button className="btn btn-primary" type="submit" disabled={saving}>
            {saving ? "Saving…" : "Save changes"}
          </Button>
        </div>
      </div>
    </form>
  );
}
