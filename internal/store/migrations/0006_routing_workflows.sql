-- Routing forms, conditional intake submissions, workflow automations & Twilio SMS settings.

CREATE TABLE IF NOT EXISTS routing_forms (
    id                     TEXT PRIMARY KEY,
    account_id             TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    slug                   TEXT NOT NULL,
    name                   TEXT NOT NULL,
    description            TEXT NOT NULL DEFAULT '',
    fields_json            TEXT NOT NULL DEFAULT '[]',
    rules_json             TEXT NOT NULL DEFAULT '[]',
    fallback_action_type   TEXT NOT NULL DEFAULT 'message', -- event_type | url | message
    fallback_action_target TEXT NOT NULL DEFAULT 'Thanks for reaching out — we will follow up shortly.',
    active                 INTEGER NOT NULL DEFAULT 1,
    created_at             INTEGER NOT NULL,
    updated_at             INTEGER NOT NULL,
    UNIQUE(account_id, slug)
);

CREATE INDEX IF NOT EXISTS idx_routing_forms_account ON routing_forms(account_id);

CREATE TABLE IF NOT EXISTS routing_submissions (
    id              TEXT PRIMARY KEY,
    form_id         TEXT NOT NULL REFERENCES routing_forms(id) ON DELETE CASCADE,
    account_id      TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    answers_json    TEXT NOT NULL DEFAULT '{}',
    matched_rule_id TEXT NOT NULL DEFAULT '',
    action_type     TEXT NOT NULL,
    action_target   TEXT NOT NULL,
    created_at      INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_routing_submissions_form ON routing_submissions(form_id, created_at DESC);

-- Replace unused placeholder workflow tables from 0001_init.sql with the full workflow schema.
DROP TABLE IF EXISTS workflow_steps;
DROP TABLE IF EXISTS workflows;

CREATE TABLE IF NOT EXISTS workflows (
    id                  TEXT PRIMARY KEY,
    account_id          TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    name                TEXT NOT NULL,
    active              INTEGER NOT NULL DEFAULT 1,
    trigger_type        TEXT NOT NULL, -- booking_created | before_start | after_end | booking_cancelled | booking_no_show
    offset_min          INTEGER NOT NULL DEFAULT 0,
    event_type_ids_json TEXT NOT NULL DEFAULT '[]',
    action_type         TEXT NOT NULL, -- email_invitee | email_host | sms_invitee | sms_host | webhook
    subject             TEXT NOT NULL DEFAULT '',
    body                TEXT NOT NULL DEFAULT '',
    webhook_url         TEXT NOT NULL DEFAULT '',
    webhook_secret      TEXT NOT NULL DEFAULT '',
    created_at          INTEGER NOT NULL,
    updated_at          INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_workflows_account ON workflows(account_id, active);

CREATE TABLE IF NOT EXISTS workflow_runs (
    id            TEXT PRIMARY KEY,
    workflow_id   TEXT NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
    account_id    TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    booking_id    TEXT NOT NULL REFERENCES bookings(id) ON DELETE CASCADE,
    trigger_type  TEXT NOT NULL,
    action_type   TEXT NOT NULL,
    scheduled_for INTEGER NOT NULL,
    status        TEXT NOT NULL DEFAULT 'pending', -- pending | sent | failed | cancelled
    attempts      INTEGER NOT NULL DEFAULT 0,
    last_error    TEXT NOT NULL DEFAULT '',
    executed_at   INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_workflow_runs_due ON workflow_runs(status, scheduled_for);
CREATE INDEX IF NOT EXISTS idx_workflow_runs_booking ON workflow_runs(booking_id);
CREATE INDEX IF NOT EXISTS idx_workflow_runs_workflow ON workflow_runs(workflow_id, created_at DESC);

CREATE TABLE IF NOT EXISTS sms_settings (
    account_id            TEXT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    twilio_account_sid    TEXT NOT NULL DEFAULT '',
    twilio_auth_token_enc TEXT NOT NULL DEFAULT '',
    twilio_from_number    TEXT NOT NULL DEFAULT '',
    host_phone            TEXT NOT NULL DEFAULT '',
    sms_month_ym          TEXT NOT NULL DEFAULT '',
    sms_sent_this_month   INTEGER NOT NULL DEFAULT 0,
    sms_monthly_limit     INTEGER NOT NULL DEFAULT 25,
    updated_at            INTEGER NOT NULL
);
