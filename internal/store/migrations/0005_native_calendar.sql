CREATE TABLE IF NOT EXISTS native_calendars (
	id TEXT PRIMARY KEY,
	account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	color TEXT NOT NULL DEFAULT '#14b8a6',
	timezone TEXT NOT NULL DEFAULT 'UTC',
	is_default INTEGER NOT NULL DEFAULT 0,
	visible INTEGER NOT NULL DEFAULT 1,
	check_conflicts INTEGER NOT NULL DEFAULT 1,
	feed_token TEXT NOT NULL UNIQUE,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_native_calendars_account ON native_calendars(account_id, created_at ASC);

CREATE TABLE IF NOT EXISTS calendar_events (
	id TEXT PRIMARY KEY,
	account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	calendar_source TEXT NOT NULL DEFAULT 'native',
	calendar_id TEXT NOT NULL,
	external_event_id TEXT NOT NULL DEFAULT '',
	etag TEXT NOT NULL DEFAULT '',
	title TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	location TEXT NOT NULL DEFAULT '',
	meeting_url TEXT NOT NULL DEFAULT '',
	start_utc INTEGER NOT NULL,
	end_utc INTEGER NOT NULL,
	all_day INTEGER NOT NULL DEFAULT 0,
	timezone TEXT NOT NULL DEFAULT 'UTC',
	rrule TEXT NOT NULL DEFAULT '',
	exdates_json TEXT NOT NULL DEFAULT '[]',
	recurrence_id TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'confirmed',
	busy TEXT NOT NULL DEFAULT 'busy',
	organizer_name TEXT NOT NULL DEFAULT '',
	organizer_email TEXT NOT NULL DEFAULT '',
	attendees_json TEXT NOT NULL DEFAULT '[]',
	rsvp_status TEXT NOT NULL DEFAULT 'accepted',
	booking_id TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_calendar_events_account_time ON calendar_events(account_id, start_utc, end_utc);
CREATE INDEX IF NOT EXISTS idx_calendar_events_calendar ON calendar_events(calendar_id, start_utc);
CREATE INDEX IF NOT EXISTS idx_calendar_events_external ON calendar_events(calendar_source, calendar_id, external_event_id);
