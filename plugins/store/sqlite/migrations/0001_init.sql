CREATE TABLE IF NOT EXISTS schema_migrations (
  version TEXT PRIMARY KEY,
  applied_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS factory_config (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  profile TEXT NOT NULL DEFAULT 'solo',
  initialized_at TEXT NOT NULL,
  epoch INTEGER NOT NULL DEFAULT 1,
  active_key_id TEXT NOT NULL DEFAULT ''
);
