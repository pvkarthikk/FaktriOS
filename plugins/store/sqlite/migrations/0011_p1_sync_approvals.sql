ALTER TABLE handoff_deliveries ADD COLUMN approval_id TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS consumer_latest_handoffs (
  consumer_bay_id TEXT NOT NULL,
  provider_bay_id TEXT NOT NULL,
  handoff_id TEXT NOT NULL REFERENCES handoff_envelopes(handoff_id) ON DELETE CASCADE,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (consumer_bay_id, provider_bay_id)
);

CREATE INDEX IF NOT EXISTS idx_handoff_deliveries_approval ON handoff_deliveries(approval_id);
