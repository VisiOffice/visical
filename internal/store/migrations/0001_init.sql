PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS schema_migrations (
	version INTEGER PRIMARY KEY,
	applied_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS accounts (
	id TEXT PRIMARY KEY,
	issuer TEXT NOT NULL,
	subject TEXT NOT NULL,
	slug TEXT NOT NULL UNIQUE,
	email TEXT NOT NULL,
	name TEXT NOT NULL,
	timezone TEXT NOT NULL DEFAULT 'UTC',
	password_hash TEXT NOT NULL DEFAULT '',
	is_owner INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	UNIQUE(issuer, subject)
);

CREATE TABLE IF NOT EXISTS resources (
	id TEXT PRIMARY KEY,
	owner_type TEXT NOT NULL, -- 'account' | 'client' | 'team'
	owner_id TEXT NOT NULL,
	slug TEXT NOT NULL UNIQUE,
	name TEXT NOT NULL,
	timezone TEXT NOT NULL DEFAULT 'UTC',
	metadata_json TEXT NOT NULL DEFAULT '{}',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_resources_owner ON resources(owner_type, owner_id);

CREATE TABLE IF NOT EXISTS connections (
	id TEXT PRIMARY KEY,
	account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	provider TEXT NOT NULL, -- 'google' | 'microsoft' | 'caldav'
	provider_email TEXT NOT NULL,
	encrypted_tokens TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'active',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_connections_account ON connections(account_id);

CREATE TABLE IF NOT EXISTS calendars (
	id TEXT PRIMARY KEY,
	connection_id TEXT NOT NULL REFERENCES connections(id) ON DELETE CASCADE,
	external_id TEXT NOT NULL,
	name TEXT NOT NULL,
	check_conflicts INTEGER NOT NULL DEFAULT 1,
	write_bookings INTEGER NOT NULL DEFAULT 0,
	sync_token TEXT NOT NULL DEFAULT '',
	webhook_channel_id TEXT NOT NULL DEFAULT '',
	webhook_expires_at INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	UNIQUE(connection_id, external_id)
);

CREATE TABLE IF NOT EXISTS schedules (
	id TEXT PRIMARY KEY,
	owner_type TEXT NOT NULL, -- 'account' | 'resource'
	owner_id TEXT NOT NULL,
	name TEXT NOT NULL,
	timezone TEXT NOT NULL DEFAULT 'UTC',
	is_default INTEGER NOT NULL DEFAULT 0,
	weekly_json TEXT NOT NULL DEFAULT '[]',
	overrides_json TEXT NOT NULL DEFAULT '[]',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_schedules_owner ON schedules(owner_type, owner_id);

CREATE TABLE IF NOT EXISTS event_types (
	id TEXT PRIMARY KEY,
	owner_type TEXT NOT NULL, -- 'account' | 'resource'
	owner_id TEXT NOT NULL,
	schedule_id TEXT NOT NULL REFERENCES schedules(id),
	slug TEXT NOT NULL,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	duration_min INTEGER NOT NULL,
	step_min INTEGER NOT NULL DEFAULT 0,
	buffer_before_min INTEGER NOT NULL DEFAULT 0,
	buffer_after_min INTEGER NOT NULL DEFAULT 0,
	min_notice_min INTEGER NOT NULL DEFAULT 0,
	max_advance_days INTEGER NOT NULL DEFAULT 60,
	max_bookings_per_day INTEGER NOT NULL DEFAULT 0,
	location_type TEXT NOT NULL DEFAULT 'custom',
	location_value TEXT NOT NULL DEFAULT '',
	questions_json TEXT NOT NULL DEFAULT '[]',
	requires_approval INTEGER NOT NULL DEFAULT 0,
	hold_expiry_min INTEGER NOT NULL DEFAULT 1440,
	active INTEGER NOT NULL DEFAULT 1,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	UNIQUE(owner_type, owner_id, slug)
);
CREATE INDEX IF NOT EXISTS idx_event_types_owner ON event_types(owner_type, owner_id);

CREATE TABLE IF NOT EXISTS event_type_hosts (
	event_type_id TEXT NOT NULL REFERENCES event_types(id) ON DELETE CASCADE,
	host_type TEXT NOT NULL, -- 'account' | 'resource'
	host_id TEXT NOT NULL,
	role TEXT NOT NULL DEFAULT 'required', -- 'required' | 'pool'
	priority INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (event_type_id, host_type, host_id)
);

CREATE TABLE IF NOT EXISTS bookings (
	id TEXT PRIMARY KEY,
	event_type_id TEXT NOT NULL REFERENCES event_types(id),
	owner_type TEXT NOT NULL, -- 'account' | 'resource'
	owner_id TEXT NOT NULL,
	start_utc INTEGER NOT NULL,
	end_utc INTEGER NOT NULL,
	host_timezone TEXT NOT NULL,
	invitee_timezone TEXT NOT NULL,
	status TEXT NOT NULL, -- 'pending_approval' | 'awaiting_payment' | 'awaiting_signature' | 'confirmed' | 'cancelled' | 'declined' | 'no_show'
	hold_expires_at INTEGER NOT NULL DEFAULT 0,
	cancel_token TEXT NOT NULL UNIQUE,
	reschedule_token TEXT NOT NULL UNIQUE,
	external_event_id TEXT NOT NULL DEFAULT '',
	external_calendar_id TEXT NOT NULL DEFAULT '',
	client_id TEXT NOT NULL DEFAULT '',
	external_ref TEXT NOT NULL DEFAULT '',
	answers_json TEXT NOT NULL DEFAULT '{}',
	notes TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_bookings_owner_time ON bookings(owner_type, owner_id, start_utc, end_utc);
CREATE INDEX IF NOT EXISTS idx_bookings_external_ref ON bookings(client_id, external_ref);

CREATE TABLE IF NOT EXISTS attendees (
	id TEXT PRIMARY KEY,
	booking_id TEXT NOT NULL REFERENCES bookings(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	email TEXT NOT NULL,
	timezone TEXT NOT NULL DEFAULT 'UTC',
	status TEXT NOT NULL DEFAULT 'accepted',
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_attendees_booking ON attendees(booking_id);

CREATE TABLE IF NOT EXISTS workflows (
	id TEXT PRIMARY KEY,
	owner_type TEXT NOT NULL,
	owner_id TEXT NOT NULL,
	event_type_id TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL,
	trigger_type TEXT NOT NULL, -- 'on_book' | 'before_event' | 'on_cancel' | 'on_reschedule'
	offset_min INTEGER NOT NULL DEFAULT 0,
	active INTEGER NOT NULL DEFAULT 1,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS workflow_steps (
	id TEXT PRIMARY KEY,
	workflow_id TEXT NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
	position INTEGER NOT NULL,
	action_type TEXT NOT NULL, -- 'email_confirmation' | 'email_reminder' | 'sms_reminder' | 'visisign_gate' | 'webhook'
	config_json TEXT NOT NULL DEFAULT '{}',
	created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS clients (
	id TEXT PRIMARY KEY,
	owner_account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	client_id TEXT NOT NULL UNIQUE,
	client_secret_hash TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	revoked_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS tokens (
	id TEXT PRIMARY KEY,
	account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	token_hash TEXT NOT NULL UNIQUE,
	scope TEXT NOT NULL, -- 'read' | 'propose' | 'act'
	event_type_ids_json TEXT NOT NULL DEFAULT '[]',
	last_used_at INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	revoked_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_tokens_account ON tokens(account_id);

CREATE TABLE IF NOT EXISTS webhooks (
	id TEXT PRIMARY KEY,
	owner_type TEXT NOT NULL,
	owner_id TEXT NOT NULL,
	url TEXT NOT NULL,
	secret TEXT NOT NULL,
	events_json TEXT NOT NULL DEFAULT '[]',
	active INTEGER NOT NULL DEFAULT 1,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS webhook_deliveries (
	id TEXT PRIMARY KEY,
	webhook_id TEXT NOT NULL REFERENCES webhooks(id) ON DELETE CASCADE,
	event_type TEXT NOT NULL,
	payload_json TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'pending', -- 'pending' | 'delivered' | 'failed'
	attempts INTEGER NOT NULL DEFAULT 0,
	last_status_code INTEGER NOT NULL DEFAULT 0,
	last_error TEXT NOT NULL DEFAULT '',
	next_retry_at INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	delivered_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_webhook_deliveries_webhook ON webhook_deliveries(webhook_id);

CREATE TABLE IF NOT EXISTS custom_domains (
	id TEXT PRIMARY KEY,
	owner_type TEXT NOT NULL,
	owner_id TEXT NOT NULL,
	domain TEXT NOT NULL UNIQUE,
	verified INTEGER NOT NULL DEFAULT 0,
	hide_branding INTEGER NOT NULL DEFAULT 1,
	created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	token_hash TEXT NOT NULL UNIQUE,
	expires_at INTEGER NOT NULL,
	created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS audit (
	id TEXT PRIMARY KEY,
	actor_type TEXT NOT NULL, -- 'host' | 'token' | 'client' | 'invitee' | 'system'
	actor_id TEXT NOT NULL,
	account_id TEXT NOT NULL,
	entity_type TEXT NOT NULL,
	entity_id TEXT NOT NULL,
	action TEXT NOT NULL,
	before_json TEXT NOT NULL DEFAULT '',
	after_json TEXT NOT NULL DEFAULT '',
	undone_at INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_account ON audit(account_id, created_at DESC);
