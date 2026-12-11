-- Per-account Calendar Workspace preferences (zoom, layout, filters, speedy meetings, internal domains)
ALTER TABLE accounts ADD COLUMN IF NOT EXISTS calendar_prefs_json TEXT NOT NULL DEFAULT '{}';
