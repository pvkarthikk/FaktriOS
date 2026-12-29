CREATE TABLE IF NOT EXISTS factory_keys (
  key_id TEXT PRIMARY KEY,
  status TEXT NOT NULL CHECK (status IN ('active', 'retiring', 'revoked')),
  public_hex TEXT NOT NULL,
  created_at TEXT NOT NULL,
  rotated_at TEXT NOT NULL DEFAULT '',
  revoked_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS remote_peers (
  peer_id TEXT PRIMARY KEY,
  endpoint TEXT NOT NULL,
  pubkey_hex TEXT NOT NULL,
  key_id TEXT NOT NULL,
  scopes_json TEXT NOT NULL,
  status TEXT NOT NULL,
  protocol TEXT NOT NULL DEFAULT 'faktri.fed/1',
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS remote_config_overlays (
  peer_id TEXT NOT NULL,
  bay_id TEXT NOT NULL,
  trigger_id TEXT NOT NULL,
  enabled INTEGER NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (peer_id, bay_id, trigger_id)
);

CREATE TABLE IF NOT EXISTS federation_outbox (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  peer_id TEXT NOT NULL,
  handoff_id TEXT NOT NULL,
  envelope_json TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending',
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS federation_inbox (
  handoff_id TEXT PRIMARY KEY,
  peer_id TEXT NOT NULL,
  epoch INTEGER NOT NULL,
  sequence INTEGER NOT NULL,
  status TEXT NOT NULL,
  received_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS peer_sequences (
  source_factory_id TEXT NOT NULL,
  source_bay_id TEXT NOT NULL,
  last_epoch INTEGER NOT NULL DEFAULT 1,
  last_sequence INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (source_factory_id, source_bay_id)
);
