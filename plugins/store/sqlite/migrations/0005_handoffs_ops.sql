CREATE TABLE IF NOT EXISTS handoff_envelopes (
  handoff_id TEXT PRIMARY KEY,
  idempotency_key TEXT NOT NULL UNIQUE,
  event TEXT NOT NULL,
  source_factory_id TEXT NOT NULL,
  source_bay_id TEXT NOT NULL,
  source_run_id TEXT NOT NULL,
  root_run_id TEXT NOT NULL,
  epoch INTEGER NOT NULL DEFAULT 1,
  sequence INTEGER NOT NULL DEFAULT 1,
  supersedes_handoff_id TEXT NOT NULL DEFAULT '',
  tainted INTEGER NOT NULL DEFAULT 0,
  withdrawn INTEGER NOT NULL DEFAULT 0,
  envelope_json TEXT NOT NULL,
  emitted_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_handoffs_source ON handoff_envelopes(source_bay_id, event);
CREATE INDEX IF NOT EXISTS idx_handoffs_root ON handoff_envelopes(root_run_id);

CREATE TABLE IF NOT EXISTS handoff_deliveries (
  id TEXT PRIMARY KEY,
  handoff_id TEXT NOT NULL REFERENCES handoff_envelopes(handoff_id) ON DELETE CASCADE,
  target_bay_id TEXT NOT NULL,
  mode TEXT NOT NULL,
  status TEXT NOT NULL,
  run_id TEXT NOT NULL DEFAULT '',
  tainted INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_deliveries_handoff ON handoff_deliveries(handoff_id);
CREATE INDEX IF NOT EXISTS idx_deliveries_target ON handoff_deliveries(target_bay_id, status);

CREATE TABLE IF NOT EXISTS latest_handoffs (
  provider_bay_id TEXT PRIMARY KEY,
  handoff_id TEXT NOT NULL REFERENCES handoff_envelopes(handoff_id) ON DELETE CASCADE,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS handoff_receipts (
  receipt_id TEXT PRIMARY KEY,
  handoff_id TEXT NOT NULL,
  delivery_id TEXT NOT NULL,
  responder_factory_id TEXT NOT NULL,
  responder_bay_id TEXT NOT NULL,
  responder_run_id TEXT NOT NULL DEFAULT '',
  outcome TEXT NOT NULL,
  receipt_json TEXT NOT NULL,
  completed_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_receipts_handoff ON handoff_receipts(handoff_id);

CREATE TABLE IF NOT EXISTS external_watch_state (
  source TEXT NOT NULL,
  ref TEXT NOT NULL,
  target_bay_id TEXT NOT NULL,
  last_version TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL,
  PRIMARY KEY (source, ref, target_bay_id)
);

CREATE TABLE IF NOT EXISTS pause_scopes (
  scope_key TEXT PRIMARY KEY,
  paused_by TEXT NOT NULL,
  actor_role TEXT NOT NULL,
  reason TEXT NOT NULL DEFAULT '',
  paused_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS metrics_daily (
  bay_id TEXT NOT NULL,
  day TEXT NOT NULL,
  runs_total INTEGER NOT NULL DEFAULT 0,
  runs_succeeded INTEGER NOT NULL DEFAULT 0,
  runs_failed INTEGER NOT NULL DEFAULT 0,
  spend_usd REAL NOT NULL DEFAULT 0,
  PRIMARY KEY (bay_id, day)
);
