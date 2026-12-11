-- VisiCal Slot Offers (Vimcal-style ad-hoc bookable time offers + auto-releasing calendar holds)

ALTER TABLE calendar_events ADD COLUMN IF NOT EXISTS color TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS slot_offers (
    id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    token TEXT NOT NULL UNIQUE,
    event_type_id TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    duration_min INTEGER NOT NULL DEFAULT 30,
    timezone TEXT NOT NULL DEFAULT 'UTC',
    windows_json TEXT NOT NULL,
    conferencing TEXT NOT NULL DEFAULT '',
    location TEXT NOT NULL DEFAULT '',
    calendar_id TEXT NOT NULL DEFAULT '',
    attendees_json TEXT NOT NULL DEFAULT '[]',
    invitee_name TEXT NOT NULL DEFAULT '',
    invitee_email TEXT NOT NULL DEFAULT '',
    questions_json TEXT NOT NULL DEFAULT '[]',
    link_style TEXT NOT NULL DEFAULT 'plaintext_url',
    date_format TEXT NOT NULL DEFAULT 'default',
    ignore_all_conflicts INTEGER NOT NULL DEFAULT 0,
    ignore_internal_conflicts INTEGER NOT NULL DEFAULT 0,
    ignore_flexible_meetings INTEGER NOT NULL DEFAULT 1,
    check_conflict_calendar_ids_json TEXT NOT NULL DEFAULT '[]',
    create_holds INTEGER NOT NULL DEFAULT 0,
    hold_title TEXT NOT NULL DEFAULT 'Hold',
    hold_color TEXT NOT NULL DEFAULT '#0ea5e9',
    hold_busy TEXT NOT NULL DEFAULT 'free',
    hold_attendees_json TEXT NOT NULL DEFAULT '[]',
    hold_event_ids_json TEXT NOT NULL DEFAULT '[]',
    status TEXT NOT NULL DEFAULT 'open',
    booked_event_id TEXT NOT NULL DEFAULT '',
    booked_start_utc BIGINT NOT NULL DEFAULT 0,
    booked_end_utc BIGINT NOT NULL DEFAULT 0,
    booked_by_name TEXT NOT NULL DEFAULT '',
    booked_by_email TEXT NOT NULL DEFAULT '',
    booked_at BIGINT NOT NULL DEFAULT 0,
    expires_at BIGINT NOT NULL DEFAULT 0,
    created_at BIGINT NOT NULL,
    updated_at BIGINT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_slot_offers_account ON slot_offers(account_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_slot_offers_token ON slot_offers(token);
