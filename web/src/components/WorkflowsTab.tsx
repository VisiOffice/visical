import React, { useEffect, useState } from "react";
import { Button } from "@ui-sdk/react/button";
import {
  apiFetch,
  type Account,
  type EventType,
  type RoutingField,
  type RoutingFormItem,
  type RoutingRule,
  type RoutingSubmissionItem,
  type SMSSettingsItem,
  type WorkflowItem,
  type WorkflowRunItem,
} from "../api";

interface WorkflowsTabProps {
  account: Account;
  bookingOrigin: string;
  eventTypes: EventType[];
  onError: (msg: string | null) => void;
}

type SubTab = "workflows" | "routing" | "sms";

const TEMPLATE_VARS = [
  "{{invitee_name}}",
  "{{invitee_email}}",
  "{{host_name}}",
  "{{event_name}}",
  "{{start_time}}",
  "{{meeting_url}}",
  "{{cancel_url}}",
  "{{reschedule_url}}",
];

const TRIGGER_LABELS: Record<WorkflowItem["trigger_type"], string> = {
  booking_created: "When booked",
  before_start: "Before start",
  after_end: "After end",
  booking_cancelled: "When cancelled",
  booking_no_show: "On no-show",
};

const ACTION_LABELS: Record<WorkflowItem["action_type"], string> = {
  email_invitee: "Email invitee",
  email_host: "Email host",
  sms_invitee: "SMS invitee",
  sms_host: "SMS host",
  webhook: "Webhook",
};

function formatOffset(trigger: WorkflowItem["trigger_type"], min: number): string {
  if (trigger !== "before_start" && trigger !== "after_end") return TRIGGER_LABELS[trigger];
  const unit = min >= 1440 && min % 1440 === 0 ? `${min / 1440}d` : min >= 60 && min % 60 === 0 ? `${min / 60}h` : `${min}m`;
  return trigger === "before_start" ? `${unit} before start` : `${unit} after end`;
}

export function WorkflowsTab({ account, bookingOrigin, eventTypes, onError }: WorkflowsTabProps) {
  const [subTab, setSubTab] = useState<SubTab>("workflows");
  const [statusMsg, setStatusMsg] = useState<string | null>(null);
  const [copiedId, setCopiedId] = useState<string | null>(null);

  // Workflows & runs
  const [workflows, setWorkflows] = useState<WorkflowItem[]>([]);
  const [runs, setRuns] = useState<WorkflowRunItem[]>([]);
  const [showNewWF, setShowNewWF] = useState(false);
  const [wfName, setWfName] = useState("");
  const [wfTrigger, setWfTrigger] = useState<WorkflowItem["trigger_type"]>("before_start");
  const [wfOffset, setWfOffset] = useState(60);
  const [wfAction, setWfAction] = useState<WorkflowItem["action_type"]>("sms_invitee");
  const [wfEventTypeIds, setWfEventTypeIds] = useState<string[]>([]);
  const [wfSubject, setWfSubject] = useState("Reminder: {{event_name}} with {{host_name}}");
  const [wfBody, setWfBody] = useState(
    "Hi {{invitee_name}}, quick reminder for {{event_name}} at {{start_time}}. Join: {{meeting_url}}",
  );
  const [wfWebhookURL, setWfWebhookURL] = useState("");
  const [wfWebhookSecret, setWfWebhookSecret] = useState("");

  // Routing forms & submissions
  const [forms, setForms] = useState<RoutingFormItem[]>([]);
  const [showNewForm, setShowNewForm] = useState(false);
  const [rfName, setRfName] = useState("");
  const [rfSlug, setRfSlug] = useState("");
  const [rfDesc, setRfDesc] = useState("");
  const [rfFields, setRfFields] = useState<RoutingField[]>([
    { id: "name", label: "Full Name", type: "text", required: true },
    { id: "email", label: "Work Email", type: "email", required: true },
    { id: "topic", label: "How can we help?", type: "select", required: true, options: ["Sales", "Support", "Partnership"] },
  ]);
  const [rfRules, setRfRules] = useState<RoutingRule[]>([]);
  const [rfFallbackType, setRfFallbackType] = useState<"event_type" | "url" | "message">("message");
  const [rfFallbackTarget, setRfFallbackTarget] = useState("Thanks for reaching out — we will follow up shortly.");
  const [expandedSubsFormId, setExpandedSubsFormId] = useState<string | null>(null);
  const [submissions, setSubmissions] = useState<Record<string, RoutingSubmissionItem[]>>({});

  // SMS (Twilio) settings
  const [smsCfg, setSmsCfg] = useState<SMSSettingsItem | null>(null);
  const [twilioSid, setTwilioSid] = useState("");
  const [twilioToken, setTwilioToken] = useState("");
  const [twilioFrom, setTwilioFrom] = useState("");
  const [hostPhone, setHostPhone] = useState("");
  const [testTo, setTestTo] = useState("");
  const [savingSMS, setSavingSMS] = useState(false);
  const [sendingTest, setSendingTest] = useState(false);

  async function loadAll() {
    try {
      const [wfRes, runRes, rfRes, smsRes] = await Promise.all([
        apiFetch<{ workflows: WorkflowItem[] }>("/api/v1/workflows"),
        apiFetch<{ workflow_runs: WorkflowRunItem[] }>("/api/v1/workflow-runs?limit=30"),
        apiFetch<{ routing_forms: RoutingFormItem[] }>("/api/v1/routing-forms"),
        apiFetch<{ sms_settings: SMSSettingsItem }>("/api/v1/sms-settings"),
      ]);
      setWorkflows(wfRes.workflows || []);
      setRuns(runRes.workflow_runs || []);
      setForms(rfRes.routing_forms || []);
      if (smsRes.sms_settings) {
        setSmsCfg(smsRes.sms_settings);
        setTwilioSid(smsRes.sms_settings.twilio_account_sid || "");
        setTwilioFrom(smsRes.sms_settings.twilio_from_number || "");
        setHostPhone(smsRes.sms_settings.host_phone || "");
      }
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not load workflows");
    }
  }

  useEffect(() => {
    loadAll();
  }, []);

  function flash(msg: string) {
    setStatusMsg(msg);
    window.setTimeout(() => setStatusMsg((cur) => (cur === msg ? null : cur)), 4000);
  }

  function copyLink(id: string, url: string) {
    navigator.clipboard?.writeText(url).catch(() => {});
    setCopiedId(id);
    window.setTimeout(() => setCopiedId((cur) => (cur === id ? null : cur)), 1800);
  }

  // --- Workflow CRUD ---
  async function createWorkflow(e: React.FormEvent) {
    e.preventDefault();
    onError(null);
    try {
      await apiFetch("/api/v1/workflows", {
        method: "POST",
        body: JSON.stringify({
          name: wfName.trim(),
          trigger_type: wfTrigger,
          offset_min: wfTrigger === "before_start" || wfTrigger === "after_end" ? Number(wfOffset) : 0,
          event_type_ids: wfEventTypeIds,
          action_type: wfAction,
          subject: wfAction === "email_invitee" || wfAction === "email_host" ? wfSubject : "",
          body: wfAction === "webhook" ? "" : wfBody,
          webhook_url: wfAction === "webhook" ? wfWebhookURL.trim() : "",
          webhook_secret: wfAction === "webhook" ? wfWebhookSecret.trim() : "",
        }),
      });
      setWfName("");
      setWfEventTypeIds([]);
      setWfWebhookURL("");
      setWfWebhookSecret("");
      setShowNewWF(false);
      flash("Workflow created.");
      await loadAll();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not create workflow");
    }
  }

  async function toggleWorkflow(wf: WorkflowItem) {
    onError(null);
    try {
      await apiFetch(`/api/v1/workflows/${wf.id}`, {
        method: "PATCH",
        body: JSON.stringify({ active: !wf.active }),
      });
      await loadAll();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not update workflow");
    }
  }

  async function deleteWorkflow(wf: WorkflowItem) {
    onError(null);
    try {
      await apiFetch(`/api/v1/workflows/${wf.id}`, { method: "DELETE" });
      flash(`Deleted workflow "${wf.name}".`);
      await loadAll();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not delete workflow");
    }
  }

  // --- Routing Form CRUD ---
  function addField() {
    const idx = rfFields.length + 1;
    setRfFields([...rfFields, { id: `q_${idx}`, label: "", type: "text", required: false }]);
  }

  function updateField(i: number, patch: Partial<RoutingField>) {
    setRfFields((prev) => prev.map((f, idx) => (idx === i ? { ...f, ...patch } : f)));
  }

  function removeField(i: number) {
    setRfFields((prev) => prev.filter((_, idx) => idx !== i));
  }

  function addRule() {
    const defaultField = rfFields[rfFields.length - 1]?.id || "topic";
    const defaultTarget = eventTypes[0]?.id || "";
    setRfRules([
      ...rfRules,
      {
        id: `r_${rfRules.length + 1}`,
        field_id: defaultField,
        operator: "equals",
        value: "",
        action_type: defaultTarget ? "event_type" : "message",
        action_target: defaultTarget || "Thanks for submitting!",
      },
    ]);
  }

  function updateRule(i: number, patch: Partial<RoutingRule>) {
    setRfRules((prev) => prev.map((r, idx) => (idx === i ? { ...r, ...patch } : r)));
  }

  function removeRule(i: number) {
    setRfRules((prev) => prev.filter((_, idx) => idx !== i));
  }

  async function createRoutingForm(e: React.FormEvent) {
    e.preventDefault();
    onError(null);
    try {
      await apiFetch("/api/v1/routing-forms", {
        method: "POST",
        body: JSON.stringify({
          name: rfName.trim(),
          slug: rfSlug.trim(),
          description: rfDesc.trim(),
          fields: rfFields,
          rules: rfRules,
          fallback_action_type: rfFallbackType,
          fallback_action_target: rfFallbackTarget.trim(),
        }),
      });
      setRfName("");
      setRfSlug("");
      setRfDesc("");
      setRfRules([]);
      setShowNewForm(false);
      flash("Routing form created.");
      await loadAll();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not create routing form");
    }
  }

  async function toggleRoutingForm(form: RoutingFormItem) {
    onError(null);
    try {
      await apiFetch(`/api/v1/routing-forms/${form.id}`, {
        method: "PATCH",
        body: JSON.stringify({ active: !form.active }),
      });
      await loadAll();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not update routing form");
    }
  }

  async function deleteRoutingForm(form: RoutingFormItem) {
    onError(null);
    try {
      await apiFetch(`/api/v1/routing-forms/${form.id}`, { method: "DELETE" });
      flash(`Deleted routing form "${form.name}".`);
      await loadAll();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not delete routing form");
    }
  }

  async function toggleSubmissions(formId: string) {
    if (expandedSubsFormId === formId) {
      setExpandedSubsFormId(null);
      return;
    }
    setExpandedSubsFormId(formId);
    try {
      const res = await apiFetch<{ submissions: RoutingSubmissionItem[] }>(
        `/api/v1/routing-forms/${formId}/submissions?limit=25`,
      );
      setSubmissions((prev) => ({ ...prev, [formId]: res.submissions || [] }));
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not load submissions");
    }
  }

  // --- SMS Settings ---
  async function saveSMSSettings(e: React.FormEvent) {
    e.preventDefault();
    onError(null);
    setSavingSMS(true);
    try {
      const payload: Record<string, string> = {
        twilio_account_sid: twilioSid.trim(),
        twilio_from_number: twilioFrom.trim(),
        host_phone: hostPhone.trim(),
      };
      if (twilioToken.trim() !== "") {
        payload.twilio_auth_token = twilioToken.trim();
      }
      const res = await apiFetch<{ sms_settings: SMSSettingsItem }>("/api/v1/sms-settings", {
        method: "PUT",
        body: JSON.stringify(payload),
      });
      setSmsCfg(res.sms_settings);
      setTwilioToken("");
      flash("SMS settings saved.");
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not save SMS settings");
    } finally {
      setSavingSMS(false);
    }
  }

  async function clearBYOTwilio() {
    onError(null);
    try {
      const res = await apiFetch<{ sms_settings: SMSSettingsItem }>("/api/v1/sms-settings", {
        method: "PUT",
        body: JSON.stringify({
          twilio_account_sid: "",
          twilio_auth_token: "",
          twilio_from_number: "",
        }),
      });
      setSmsCfg(res.sms_settings);
      setTwilioSid("");
      setTwilioToken("");
      setTwilioFrom("");
      flash("Cleared custom Twilio credentials.");
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not clear Twilio credentials");
    }
  }

  async function sendTestSMS() {
    onError(null);
    setSendingTest(true);
    try {
      const res = await apiFetch<{ sent: boolean; to: string }>("/api/v1/sms-settings/test", {
        method: "POST",
        body: JSON.stringify({
          to: testTo.trim() || hostPhone.trim(),
          body: `Test SMS from ${account.name} on VisiCal workflows.`,
        }),
      });
      flash(`Test SMS sent to ${res.to}.`);
      await loadAll();
    } catch (err) {
      onError(err instanceof Error ? err.message : "Could not send test SMS");
    } finally {
      setSendingTest(false);
    }
  }

  const wfNameById = new Map(workflows.map((w) => [w.id, w.name]));
  const etNameById = new Map(eventTypes.map((e) => [e.id, e.name]));

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
      {/* Sub-tab switcher */}
      <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 12, flexWrap: "wrap" }}>
        <div className="segmented" role="tablist" aria-label="Automations sections">
          {(
            [
              ["workflows", `Workflows (${workflows.length})`],
              ["routing", `Routing Forms (${forms.length})`],
              ["sms", "SMS (Twilio)"],
            ] as Array<[SubTab, string]>
          ).map(([key, label]) => (
            <button
              key={key}
              type="button"
              role="tab"
              aria-selected={subTab === key}
              className={`seg-btn ${subTab === key ? "active" : ""}`}
              onClick={() => setSubTab(key)}
            >
              {label}
            </button>
          ))}
        </div>

        {subTab === "workflows" && (
          <Button className="btn btn-primary" onClick={() => setShowNewWF((v) => !v)}>
            {showNewWF ? "Cancel" : "+ New workflow"}
          </Button>
        )}
        {subTab === "routing" && (
          <Button className="btn btn-primary" onClick={() => setShowNewForm((v) => !v)}>
            {showNewForm ? "Cancel" : "+ New routing form"}
          </Button>
        )}
      </div>

      {statusMsg && <div className="banner-ok">{statusMsg}</div>}

      {/* ===================== WORKFLOWS SUB-TAB ===================== */}
      {subTab === "workflows" && (
        <>
          {showNewWF && (
            <form className="panel" onSubmit={createWorkflow}>
              <div className="panel-head">
                <h2 className="panel-title">Create workflow automation</h2>
              </div>
              <div className="panel-pad" style={{ display: "flex", flexDirection: "column", gap: 12 }}>
                <div className="grid-2">
                  <div>
                    <label className="label">Workflow name</label>
                    <input
                      className="input"
                      required
                      placeholder="e.g. 1-hour SMS reminder"
                      value={wfName}
                      onChange={(e) => setWfName(e.target.value)}
                    />
                  </div>
                  <div>
                    <label className="label">Trigger</label>
                    <div style={{ display: "flex", gap: 8 }}>
                      <select
                        className="input"
                        value={wfTrigger}
                        onChange={(e) => setWfTrigger(e.target.value as WorkflowItem["trigger_type"])}
                      >
                        <option value="booking_created">When booked</option>
                        <option value="before_start">Before start</option>
                        <option value="after_end">After end</option>
                        <option value="booking_cancelled">When cancelled</option>
                        <option value="booking_no_show">When marked no-show</option>
                      </select>
                      {(wfTrigger === "before_start" || wfTrigger === "after_end") && (
                        <input
                          className="input"
                          type="number"
                          min={1}
                          max={43200}
                          style={{ width: 110 }}
                          title="Offset in minutes"
                          value={wfOffset}
                          onChange={(e) => setWfOffset(Number(e.target.value))}
                        />
                      )}
                    </div>
                  </div>
                </div>

                <div className="grid-2">
                  <div>
                    <label className="label">Action</label>
                    <select
                      className="input"
                      value={wfAction}
                      onChange={(e) => setWfAction(e.target.value as WorkflowItem["action_type"])}
                    >
                      <option value="email_invitee">Send email to invitee</option>
                      <option value="email_host">Send email to host</option>
                      <option value="sms_invitee">Send SMS to invitee (Twilio)</option>
                      <option value="sms_host">Send SMS to host (Twilio)</option>
                      <option value="webhook">POST signed webhook</option>
                    </select>
                  </div>
                  <div>
                    <label className="label">Applies to event types (leave unchecked for all)</label>
                    <div style={{ display: "flex", gap: 8, flexWrap: "wrap", paddingTop: 6 }}>
                      {eventTypes.map((et) => {
                        const checked = wfEventTypeIds.includes(et.id);
                        return (
                          <label
                            key={et.id}
                            style={{ display: "flex", alignItems: "center", gap: 5, fontSize: 12.5, cursor: "pointer" }}
                          >
                            <input
                              type="checkbox"
                              checked={checked}
                              onChange={() =>
                                setWfEventTypeIds((prev) =>
                                  checked ? prev.filter((id) => id !== et.id) : [...prev, et.id],
                                )
                              }
                            />
                            {et.name}
                          </label>
                        );
                      })}
                    </div>
                  </div>
                </div>

                {(wfAction === "email_invitee" || wfAction === "email_host") && (
                  <div>
                    <label className="label">Email subject</label>
                    <input
                      className="input"
                      required
                      value={wfSubject}
                      onChange={(e) => setWfSubject(e.target.value)}
                    />
                  </div>
                )}

                {wfAction !== "webhook" ? (
                  <div>
                    <label className="label">Message body</label>
                    <textarea
                      className="input"
                      rows={3}
                      required
                      value={wfBody}
                      onChange={(e) => setWfBody(e.target.value)}
                    />
                    <div style={{ display: "flex", gap: 6, flexWrap: "wrap", marginTop: 6 }}>
                      {TEMPLATE_VARS.map((v) => (
                        <button
                          key={v}
                          type="button"
                          className="badge"
                          style={{ cursor: "pointer", border: "1px solid var(--border)" }}
                          onClick={() => setWfBody((cur) => (cur ? `${cur} ${v}` : v))}
                        >
                          {v}
                        </button>
                      ))}
                    </div>
                  </div>
                ) : (
                  <div className="grid-2">
                    <div>
                      <label className="label">Webhook URL</label>
                      <input
                        className="input"
                        type="url"
                        required
                        placeholder="https://hooks.example.com/visical"
                        value={wfWebhookURL}
                        onChange={(e) => setWfWebhookURL(e.target.value)}
                      />
                    </div>
                    <div>
                      <label className="label">Signing secret (optional, HMAC-SHA256)</label>
                      <input
                        className="input"
                        placeholder="whsec_..."
                        value={wfWebhookSecret}
                        onChange={(e) => setWfWebhookSecret(e.target.value)}
                      />
                    </div>
                  </div>
                )}

                <div style={{ display: "flex", justifyContent: "flex-end", gap: 8 }}>
                  <Button type="button" className="btn" onClick={() => setShowNewWF(false)}>
                    Cancel
                  </Button>
                  <Button type="submit" className="btn btn-primary">
                    Save workflow
                  </Button>
                </div>
              </div>
            </form>
          )}

          <div className="panel">
            <div className="panel-head">
              <div>
                <h2 className="panel-title">Active workflows</h2>
                <div className="muted" style={{ fontSize: 12, marginTop: 2 }}>
                  Trigger custom emails, Twilio SMS reminders, or signed webhooks on booking lifecycle events.
                </div>
              </div>
            </div>
            {workflows.length === 0 ? (
              <div className="empty-state">
                No workflows yet. Create a pre-meeting SMS reminder, post-call follow-up, or CRM webhook.
              </div>
            ) : (
              workflows.map((wf) => (
                <div className="list-row" key={wf.id}>
                  <div className="row-main">
                    <span className={`status-dot ${wf.active ? "ok" : ""}`} />
                    <div style={{ minWidth: 0 }}>
                      <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                        <span className="row-title">{wf.name}</span>
                        <span className="badge badge-accent">{formatOffset(wf.trigger_type, wf.offset_min)}</span>
                        <span className="badge">{ACTION_LABELS[wf.action_type]}</span>
                        {wf.event_type_ids.length > 0 && (
                          <span className="badge">
                            {wf.event_type_ids.map((id) => etNameById.get(id) || id).join(", ")}
                          </span>
                        )}
                      </div>
                      <div className="row-sub" style={{ fontSize: 12 }}>
                        {wf.action_type === "webhook"
                          ? wf.webhook_url
                          : wf.subject
                            ? `${wf.subject} — ${wf.body.slice(0, 90)}`
                            : wf.body.slice(0, 110)}
                      </div>
                    </div>
                  </div>
                  <div style={{ display: "flex", gap: 8 }}>
                    <Button className="btn btn-sm" onClick={() => toggleWorkflow(wf)}>
                      {wf.active ? "Pause" : "Enable"}
                    </Button>
                    <Button className="btn btn-sm btn-danger" onClick={() => deleteWorkflow(wf)}>
                      Delete
                    </Button>
                  </div>
                </div>
              ))
            )}
          </div>

          <div className="panel">
            <div className="panel-head">
              <h2 className="panel-title">Recent workflow runs</h2>
              <Button className="btn btn-sm" onClick={loadAll}>
                Refresh
              </Button>
            </div>
            {runs.length === 0 ? (
              <div className="empty-state">No workflow executions recorded yet.</div>
            ) : (
              runs.map((run) => (
                <div className="list-row" key={run.id}>
                  <div className="row-main">
                    <span
                      className={`status-dot ${
                        run.status === "sent" ? "ok" : run.status === "failed" ? "warn" : ""
                      }`}
                    />
                    <div>
                      <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                        <span className="row-title">{wfNameById.get(run.workflow_id) || run.workflow_id}</span>
                        <span className={`badge ${run.status === "sent" ? "badge-accent" : ""}`}>{run.status}</span>
                        <span className="badge">{run.action_type}</span>
                      </div>
                      <div className="row-sub mono" style={{ fontSize: 11.5 }}>
                        Scheduled {new Date(run.scheduled_for * 1000).toLocaleString()}
                        {run.last_error ? ` · Error: ${run.last_error}` : ""}
                      </div>
                    </div>
                  </div>
                </div>
              ))
            )}
          </div>
        </>
      )}

      {/* ===================== ROUTING FORMS SUB-TAB ===================== */}
      {subTab === "routing" && (
        <>
          {showNewForm && (
            <form className="panel" onSubmit={createRoutingForm}>
              <div className="panel-head">
                <h2 className="panel-title">Create routing form</h2>
              </div>
              <div className="panel-pad" style={{ display: "flex", flexDirection: "column", gap: 14 }}>
                <div className="grid-2">
                  <div>
                    <label className="label">Form name</label>
                    <input
                      className="input"
                      required
                      placeholder="e.g. Sales Intake"
                      value={rfName}
                      onChange={(e) => setRfName(e.target.value)}
                    />
                  </div>
                  <div>
                    <label className="label">URL slug (optional)</label>
                    <input
                      className="input mono"
                      placeholder="sales-intake"
                      value={rfSlug}
                      onChange={(e) => setRfSlug(e.target.value)}
                    />
                  </div>
                </div>
                <div>
                  <label className="label">Description shown to invitees</label>
                  <input
                    className="input"
                    placeholder="Answer a few quick questions so we can connect you with the right calendar."
                    value={rfDesc}
                    onChange={(e) => setRfDesc(e.target.value)}
                  />
                </div>

                {/* Intake fields */}
                <div>
                  <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", marginBottom: 8 }}>
                    <label className="label" style={{ margin: 0 }}>Intake questions</label>
                    <Button type="button" className="btn btn-sm" onClick={addField}>
                      + Add question
                    </Button>
                  </div>
                  <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
                    {rfFields.map((f, i) => (
                      <div
                        key={i}
                        style={{
                          display: "grid",
                          gridTemplateColumns: "1fr 120px 1fr auto auto",
                          gap: 8,
                          alignItems: "center",
                        }}
                      >
                        <input
                          className="input"
                          required
                          placeholder="Question label"
                          value={f.label}
                          onChange={(e) => updateField(i, { label: e.target.value })}
                        />
                        <select
                          className="input"
                          value={f.type}
                          onChange={(e) => updateField(i, { type: e.target.value as RoutingField["type"] })}
                        >
                          <option value="text">Text</option>
                          <option value="email">Email</option>
                          <option value="phone">Phone</option>
                          <option value="select">Dropdown</option>
                          <option value="textarea">Long text</option>
                        </select>
                        {f.type === "select" ? (
                          <input
                            className="input"
                            placeholder="Options (comma-separated)"
                            value={(f.options || []).join(", ")}
                            onChange={(e) =>
                              updateField(i, {
                                options: e.target.value
                                  .split(",")
                                  .map((s) => s.trim())
                                  .filter(Boolean),
                              })
                            }
                          />
                        ) : (
                          <span className="muted mono" style={{ fontSize: 11.5 }}>
                            id: {f.id}
                          </span>
                        )}
                        <label style={{ display: "flex", alignItems: "center", gap: 4, fontSize: 12 }}>
                          <input
                            type="checkbox"
                            checked={f.required}
                            onChange={(e) => updateField(i, { required: e.target.checked })}
                          />
                          Req
                        </label>
                        <Button type="button" className="btn btn-sm" onClick={() => removeField(i)}>
                          ×
                        </Button>
                      </div>
                    ))}
                  </div>
                </div>

                {/* Conditional routing rules */}
                <div>
                  <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", marginBottom: 8 }}>
                    <label className="label" style={{ margin: 0 }}>Conditional routing rules (first match wins)</label>
                    <Button type="button" className="btn btn-sm" onClick={addRule}>
                      + Add rule
                    </Button>
                  </div>
                  {rfRules.length === 0 ? (
                    <div className="muted" style={{ fontSize: 12.5 }}>
                      No rules yet — all submissions will use the fallback destination below.
                    </div>
                  ) : (
                    <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
                      {rfRules.map((r, i) => (
                        <div
                          key={i}
                          style={{
                            display: "grid",
                            gridTemplateColumns: "1fr 120px 1fr 130px 1.2fr auto",
                            gap: 8,
                            alignItems: "center",
                          }}
                        >
                          <select
                            className="input"
                            value={r.field_id}
                            onChange={(e) => updateRule(i, { field_id: e.target.value })}
                          >
                            {rfFields.map((f) => (
                              <option key={f.id} value={f.id}>
                                {f.label || f.id}
                              </option>
                            ))}
                          </select>
                          <select
                            className="input"
                            value={r.operator}
                            onChange={(e) => updateRule(i, { operator: e.target.value as RoutingRule["operator"] })}
                          >
                            <option value="equals">equals</option>
                            <option value="not_equals">not equals</option>
                            <option value="contains">contains</option>
                            <option value="starts_with">starts with</option>
                            <option value="not_empty">is not empty</option>
                          </select>
                          <input
                            className="input"
                            placeholder="Match value"
                            disabled={r.operator === "not_empty"}
                            value={r.value}
                            onChange={(e) => updateRule(i, { value: e.target.value })}
                          />
                          <select
                            className="input"
                            value={r.action_type}
                            onChange={(e) => {
                              const nextType = e.target.value as RoutingRule["action_type"];
                              updateRule(i, {
                                action_type: nextType,
                                action_target: nextType === "event_type" ? eventTypes[0]?.id || "" : "",
                              });
                            }}
                          >
                            <option value="event_type">Event type</option>
                            <option value="url">External URL</option>
                            <option value="message">Message</option>
                          </select>
                          {r.action_type === "event_type" ? (
                            <select
                              className="input"
                              value={r.action_target}
                              onChange={(e) => updateRule(i, { action_target: e.target.value })}
                            >
                              {eventTypes.map((et) => (
                                <option key={et.id} value={et.id}>
                                  {et.name}
                                </option>
                              ))}
                            </select>
                          ) : (
                            <input
                              className="input"
                              required
                              placeholder={r.action_type === "url" ? "https://..." : "Custom message"}
                              value={r.action_target}
                              onChange={(e) => updateRule(i, { action_target: e.target.value })}
                            />
                          )}
                          <Button type="button" className="btn btn-sm" onClick={() => removeRule(i)}>
                            ×
                          </Button>
                        </div>
                      ))}
                    </div>
                  )}
                </div>

                {/* Fallback destination */}
                <div className="grid-2">
                  <div>
                    <label className="label">Fallback action (when no rule matches)</label>
                    <select
                      className="input"
                      value={rfFallbackType}
                      onChange={(e) => {
                        const nextType = e.target.value as "event_type" | "url" | "message";
                        setRfFallbackType(nextType);
                        setRfFallbackTarget(
                          nextType === "event_type"
                            ? eventTypes[0]?.id || ""
                            : nextType === "message"
                              ? "Thanks for reaching out — we will follow up shortly."
                              : "",
                        );
                      }}
                    >
                      <option value="message">Show custom message</option>
                      <option value="event_type">Route to Event Type</option>
                      <option value="url">Redirect to URL</option>
                    </select>
                  </div>
                  <div>
                    <label className="label">Fallback destination</label>
                    {rfFallbackType === "event_type" ? (
                      <select
                        className="input"
                        value={rfFallbackTarget}
                        onChange={(e) => setRfFallbackTarget(e.target.value)}
                      >
                        {eventTypes.map((et) => (
                          <option key={et.id} value={et.id}>
                            {et.name}
                          </option>
                        ))}
                      </select>
                    ) : (
                      <input
                        className="input"
                        required
                        placeholder={rfFallbackType === "url" ? "https://..." : "Message to display"}
                        value={rfFallbackTarget}
                        onChange={(e) => setRfFallbackTarget(e.target.value)}
                      />
                    )}
                  </div>
                </div>

                <div style={{ display: "flex", justifyContent: "flex-end", gap: 8 }}>
                  <Button type="button" className="btn" onClick={() => setShowNewForm(false)}>
                    Cancel
                  </Button>
                  <Button type="submit" className="btn btn-primary">
                    Create routing form
                  </Button>
                </div>
              </div>
            </form>
          )}

          <div className="panel">
            <div className="panel-head">
              <div>
                <h2 className="panel-title">Routing forms</h2>
                <div className="muted" style={{ fontSize: 12, marginTop: 2 }}>
                  Screen invitees with intake questions and route them to the right booking page (with prefilled name &amp; email), URL, or message.
                </div>
              </div>
            </div>
            {forms.length === 0 ? (
              <div className="empty-state">
                No routing forms yet. Create one to qualify leads or triage support calls before booking.
              </div>
            ) : (
              forms.map((form) => {
                const publicURL = `${bookingOrigin}/route/${account.slug}/${form.slug}`;
                const subs = submissions[form.id];
                const isExpanded = expandedSubsFormId === form.id;
                return (
                  <div key={form.id} style={{ borderBottom: "1px solid var(--border)" }}>
                    <div className="list-row" style={{ borderBottom: "none" }}>
                      <div className="row-main">
                        <span className={`status-dot ${form.active ? "ok" : ""}`} />
                        <div style={{ minWidth: 0 }}>
                          <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                            <span className="row-title">{form.name}</span>
                            <span className="badge">{form.fields.length} fields</span>
                            <span className="badge badge-accent">{form.rules.length} rules</span>
                          </div>
                          <div className="row-sub mono" style={{ fontSize: 11.5 }}>
                            {publicURL}
                          </div>
                        </div>
                      </div>
                      <div style={{ display: "flex", gap: 8, flexWrap: "wrap" }}>
                        <Button className="btn btn-sm" onClick={() => copyLink(form.id, publicURL)}>
                          {copiedId === form.id ? "Copied" : "Copy link"}
                        </Button>
                        <Button className="btn btn-sm" onClick={() => toggleSubmissions(form.id)}>
                          {isExpanded ? "Hide submissions" : "Submissions"}
                        </Button>
                        <Button className="btn btn-sm" onClick={() => toggleRoutingForm(form)}>
                          {form.active ? "Pause" : "Enable"}
                        </Button>
                        <Button className="btn btn-sm btn-danger" onClick={() => deleteRoutingForm(form)}>
                          Delete
                        </Button>
                      </div>
                    </div>

                    {isExpanded && (
                      <div className="panel-pad" style={{ background: "var(--bg-subtle)", borderTop: "1px solid var(--border)" }}>
                        {!subs ? (
                          <div className="muted" style={{ fontSize: 12.5 }}>Loading submissions…</div>
                        ) : subs.length === 0 ? (
                          <div className="muted" style={{ fontSize: 12.5 }}>No submissions yet.</div>
                        ) : (
                          <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
                            {subs.map((sub) => (
                              <div
                                key={sub.id}
                                style={{
                                  padding: "8px 10px",
                                  borderRadius: 6,
                                  border: "1px solid var(--border)",
                                  background: "var(--surface)",
                                  fontSize: 12.5,
                                }}
                              >
                                <div style={{ display: "flex", justifyContent: "space-between", gap: 8, marginBottom: 4 }}>
                                  <span className="badge badge-accent">
                                    {sub.action_type}: {etNameById.get(sub.action_target) || sub.action_target}
                                  </span>
                                  <span className="muted mono" style={{ fontSize: 11 }}>
                                    {new Date(sub.created_at * 1000).toLocaleString()}
                                  </span>
                                </div>
                                <div className="muted">
                                  {Object.entries(sub.answers)
                                    .map(([k, v]) => `${k}: ${v}`)
                                    .join(" · ")}
                                </div>
                              </div>
                            ))}
                          </div>
                        )}
                      </div>
                    )}
                  </div>
                );
              })
            )}
          </div>
        </>
      )}

      {/* ===================== SMS (TWILIO) SUB-TAB ===================== */}
      {subTab === "sms" && (
        <div className="panel">
          <div className="panel-head">
            <div>
              <h2 className="panel-title">SMS delivery (Twilio)</h2>
              <div className="muted" style={{ fontSize: 12, marginTop: 2 }}>
                Connect your own Twilio account for unlimited SMS workflow reminders (encrypted at rest with AES-GCM).
              </div>
            </div>
            {smsCfg && (
              <span className={`badge ${smsCfg.using_byo_twilio ? "badge-accent" : ""}`}>
                {smsCfg.using_byo_twilio
                  ? "Using your Twilio account"
                  : smsCfg.hosted_sms_available
                    ? `Included pool: ${smsCfg.sms_sent_this_month}/${smsCfg.sms_monthly_limit} this month`
                    : "Bring your own Twilio"}
              </span>
            )}
          </div>

          <form className="panel-pad" onSubmit={saveSMSSettings} style={{ display: "flex", flexDirection: "column", gap: 14 }}>
            <div className="grid-2">
              <div>
                <label className="label">Twilio Account SID</label>
                <input
                  className="input mono"
                  placeholder="ACxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"
                  value={twilioSid}
                  onChange={(e) => setTwilioSid(e.target.value)}
                />
              </div>
              <div>
                <label className="label">
                  Twilio Auth Token {smsCfg?.has_twilio_auth_token ? "(saved — leave blank to keep)" : ""}
                </label>
                <input
                  className="input mono"
                  type="password"
                  placeholder={smsCfg?.has_twilio_auth_token ? "••••••••••••••••" : "Paste Twilio Auth Token"}
                  value={twilioToken}
                  onChange={(e) => setTwilioToken(e.target.value)}
                />
              </div>
            </div>

            <div className="grid-2">
              <div>
                <label className="label">Twilio From Number (E.164)</label>
                <input
                  className="input mono"
                  placeholder="+14155550100"
                  value={twilioFrom}
                  onChange={(e) => setTwilioFrom(e.target.value)}
                />
              </div>
              <div>
                <label className="label">Host Phone Number (for “SMS host” workflows)</label>
                <input
                  className="input mono"
                  placeholder="+14155550199"
                  value={hostPhone}
                  onChange={(e) => setHostPhone(e.target.value)}
                />
              </div>
            </div>

            <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: 12, flexWrap: "wrap" }}>
              <div style={{ display: "flex", gap: 8 }}>
                <Button type="submit" className="btn btn-primary" disabled={savingSMS}>
                  {savingSMS ? "Saving…" : "Save SMS settings"}
                </Button>
                {smsCfg?.using_byo_twilio && (
                  <Button type="button" className="btn btn-sm" onClick={clearBYOTwilio}>
                    Clear custom Twilio
                  </Button>
                )}
              </div>

              <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                <input
                  className="input mono"
                  style={{ width: 170 }}
                  placeholder={hostPhone || "+14155550199"}
                  value={testTo}
                  onChange={(e) => setTestTo(e.target.value)}
                />
                <Button type="button" className="btn" disabled={sendingTest} onClick={sendTestSMS}>
                  {sendingTest ? "Sending…" : "Send test SMS"}
                </Button>
              </div>
            </div>
          </form>
        </div>
      )}
    </div>
  );
}
