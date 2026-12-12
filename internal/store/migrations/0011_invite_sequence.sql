-- Track RFC 5545 SEQUENCE and DTSTAMP for email-invite updates and cancellations
ALTER TABLE calendar_events ADD COLUMN sequence INTEGER NOT NULL DEFAULT 0;
ALTER TABLE calendar_events ADD COLUMN dtstamp_utc INTEGER NOT NULL DEFAULT 0;
