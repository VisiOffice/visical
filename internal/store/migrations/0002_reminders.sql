CREATE TABLE IF NOT EXISTS reminder_deliveries (
	booking_id TEXT NOT NULL REFERENCES bookings(id) ON DELETE CASCADE,
	reminder_key TEXT NOT NULL,
	sent_at INTEGER NOT NULL,
	PRIMARY KEY (booking_id, reminder_key)
);
