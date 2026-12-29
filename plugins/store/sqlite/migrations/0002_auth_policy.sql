CREATE TABLE IF NOT EXISTS principals (
  id TEXT PRIMARY KEY,
  display_name TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('human', 'service')),
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS role_bindings (
  principal_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
  role TEXT NOT NULL CHECK (role IN ('viewer', 'operator', 'approver', 'admin')),
  scope_type TEXT NOT NULL CHECK (scope_type IN ('factory', 'bay', 'environment')),
  scope_id TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (principal_id, role, scope_type, scope_id)
);

CREATE TABLE IF NOT EXISTS principal_external_ids (
  principal_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
  provider TEXT NOT NULL,
  external_id TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (provider, external_id)
);

CREATE TABLE IF NOT EXISTS sessions (
  token_id TEXT PRIMARY KEY,
  token_hash TEXT NOT NULL UNIQUE,
  principal_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
  expires_at TEXT NOT NULL,
  revoked INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS recovery_key_meta (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  salt_hex TEXT NOT NULL,
  hash_hex TEXT NOT NULL,
  rotated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS bays (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  repo_path TEXT NOT NULL,
  manifest_path TEXT NOT NULL,
  trusted_branch TEXT NOT NULL DEFAULT 'main',
  status TEXT NOT NULL CHECK (status IN ('active', 'pending_admin_approval')),
  manifest_yaml TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS bay_privilege_baselines (
  bay_id TEXT PRIMARY KEY REFERENCES bays(id) ON DELETE CASCADE,
  manifest_yaml TEXT NOT NULL,
  approved_by TEXT NOT NULL,
  approved_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS bay_privilege_tombstones (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  bay_id TEXT NOT NULL,
  removed_by TEXT NOT NULL,
  previous_manifest_yaml TEXT NOT NULL,
  removed_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS pending_policy_approvals (
  id TEXT PRIMARY KEY,
  bay_id TEXT NOT NULL REFERENCES bays(id) ON DELETE CASCADE,
  requested_by TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('pending', 'approved', 'denied')),
  escalations_json TEXT NOT NULL,
  manifest_yaml TEXT NOT NULL,
  decided_by TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  decided_at TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS bay_trust_pins (
  bay_id TEXT PRIMARY KEY REFERENCES bays(id) ON DELETE CASCADE,
  trusted_branch TEXT NOT NULL,
  pinned_sha256 TEXT NOT NULL,
  pinned_yaml TEXT NOT NULL,
  trusted_by TEXT NOT NULL,
  trusted_at TEXT NOT NULL
);
