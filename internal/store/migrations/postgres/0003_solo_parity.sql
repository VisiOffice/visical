ALTER TABLE event_types ADD COLUMN IF NOT EXISTS reminder_offsets_json TEXT NOT NULL DEFAULT '[1440,60]';
ALTER TABLE event_types ADD COLUMN IF NOT EXISTS followup_offset_min INTEGER NOT NULL DEFAULT 0;
ALTER TABLE event_types ADD COLUMN IF NOT EXISTS redirect_url TEXT NOT NULL DEFAULT '';

ALTER TABLE bookings ADD COLUMN IF NOT EXISTS meeting_url TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS single_use_links (
	id TEXT PRIMARY KEY,
	event_type_id TEXT NOT NULL REFERENCES event_types(id) ON DELETE CASCADE,
	owner_type TEXT NOT NULL,
	owner_id TEXT NOT NULL,
	token TEXT NOT NULL UNIQUE,
	expires_at BIGINT NOT NULL DEFAULT 0,
	used_booking_id TEXT NOT NULL DEFAULT '',
	used_at BIGINT NOT NULL DEFAULT 0,
	created_at BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_single_use_links_event_type ON single_use_links(event_type_id, created_at DESC);
