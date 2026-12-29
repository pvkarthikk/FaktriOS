CREATE TABLE IF NOT EXISTS runs (
  id TEXT PRIMARY KEY,
  root_run_id TEXT NOT NULL,
  bay_id TEXT NOT NULL,
  trigger_type TEXT NOT NULL,
  initiator_id TEXT NOT NULL,
  git_author_email TEXT NOT NULL DEFAULT '',
  handoff_id TEXT NOT NULL DEFAULT '',
  mode TEXT NOT NULL DEFAULT 'queue',
  queue_gate TEXT NOT NULL DEFAULT 'wait-merge',
  stack_parent_run_id TEXT NOT NULL DEFAULT '',
  stack_depth INTEGER NOT NULL DEFAULT 0,
  line_id TEXT NOT NULL DEFAULT '',
  branch_name TEXT NOT NULL DEFAULT '',
  pr_url TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  cancel_reason TEXT NOT NULL DEFAULT '',
  bound_digest TEXT NOT NULL DEFAULT '',
  approval_id TEXT NOT NULL DEFAULT '',
  cost_usd REAL NOT NULL DEFAULT 0,
  conflict_retries INTEGER NOT NULL DEFAULT 0,
  inputs_json TEXT NOT NULL DEFAULT '{}',
  outputs_json TEXT NOT NULL DEFAULT '{}',
  simulate INTEGER NOT NULL DEFAULT 0,
  preflight INTEGER NOT NULL DEFAULT 0,
  environment TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  started_at TEXT NOT NULL DEFAULT '',
  finished_at TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_runs_bay_status ON runs(bay_id, status);
CREATE INDEX IF NOT EXISTS idx_runs_root ON runs(root_run_id);

CREATE TABLE IF NOT EXISTS run_stages (
  id TEXT PRIMARY KEY,
  run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  stage_id TEXT NOT NULL,
  role TEXT NOT NULL,
  status TEXT NOT NULL,
  attempt INTEGER NOT NULL DEFAULT 1,
  exit_code INTEGER NOT NULL DEFAULT 0,
  cost_usd REAL NOT NULL DEFAULT 0,
  logs TEXT NOT NULL DEFAULT '',
  started_at TEXT NOT NULL DEFAULT '',
  finished_at TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_run_stages_run ON run_stages(run_id);

CREATE TABLE IF NOT EXISTS artifacts (
  id TEXT PRIMARY KEY,
  run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  stage_id TEXT NOT NULL,
  name TEXT NOT NULL,
  rel_path TEXT NOT NULL,
  sha256 TEXT NOT NULL,
  size_bytes INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  UNIQUE(run_id, stage_id, name)
);

CREATE TABLE IF NOT EXISTS approvals (
  id TEXT PRIMARY KEY,
  run_id TEXT NOT NULL DEFAULT '',
  bay_id TEXT NOT NULL,
  environment TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('pending', 'approved', 'rejected', 'expired')),
  bound_digest TEXT NOT NULL,
  protected_paths_json TEXT NOT NULL DEFAULT '[]',
  initiator_ids_json TEXT NOT NULL DEFAULT '[]',
  decided_by TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT '',
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL,
  decided_at TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_approvals_run ON approvals(run_id);
CREATE INDEX IF NOT EXISTS idx_approvals_bay_status ON approvals(bay_id, status);
