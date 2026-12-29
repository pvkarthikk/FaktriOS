CREATE TABLE IF NOT EXISTS environments_state (
  bay_id TEXT NOT NULL,
  environment TEXT NOT NULL,
  commit_or_run TEXT NOT NULL,
  status TEXT NOT NULL,
  promoted_by TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  PRIMARY KEY (bay_id, environment)
);

CREATE TABLE IF NOT EXISTS rollouts (
  id TEXT PRIMARY KEY,
  provider_bay TEXT NOT NULL,
  handoff_id TEXT NOT NULL,
  status TEXT NOT NULL,
  max_failed INTEGER NOT NULL DEFAULT 1,
  auto_withdraw INTEGER NOT NULL DEFAULT 1,
  current_wave INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS rollout_waves (
  rollout_id TEXT NOT NULL REFERENCES rollouts(id) ON DELETE CASCADE,
  wave_index INTEGER NOT NULL,
  name TEXT NOT NULL,
  bays_json TEXT NOT NULL,
  status TEXT NOT NULL,
  PRIMARY KEY (rollout_id, wave_index)
);

CREATE TABLE IF NOT EXISTS reminder_schedules (
  id TEXT PRIMARY KEY,
  bay_id TEXT NOT NULL,
  interval_spec TEXT NOT NULL,
  last_sent_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS backup_history (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL,
  actor_id TEXT NOT NULL,
  archive_sha256 TEXT NOT NULL,
  epoch INTEGER NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS retention_policies (
  scope TEXT PRIMARY KEY,
  max_age_days INTEGER NOT NULL DEFAULT 90,
  updated_at TEXT NOT NULL
);
