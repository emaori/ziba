-- The scheduler continues to use collect_every = 0 for manual-only mode.
-- Older paused schedules have no prior interval, so the form proposes 6h.
ALTER TABLE app_settings ADD COLUMN paused_every TEXT;
