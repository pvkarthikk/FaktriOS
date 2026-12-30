ALTER TABLE consumer_latest_handoffs ADD COLUMN last_accepted_epoch INTEGER NOT NULL DEFAULT 0;
ALTER TABLE consumer_latest_handoffs ADD COLUMN last_accepted_sequence INTEGER NOT NULL DEFAULT 0;
ALTER TABLE consumer_latest_handoffs ADD COLUMN approval_id TEXT NOT NULL DEFAULT '';
