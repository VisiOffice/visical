-- Track RFC 5545 SEQUENCE and DTSTAMP for email-invite updates and cancellations
ALTER TABLE calendar_events ADD COLUMN IF NOT EXISTS sequence INTEGER NOT NULL DEFAULT 0;
ALTER TABLE calendar_events ADD COLUMN IF NOT EXISTS dtstamp_utc BIGINT NOT NULL DEFAULT 0;
