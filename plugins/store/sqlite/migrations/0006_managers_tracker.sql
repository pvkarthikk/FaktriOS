CREATE TABLE IF NOT EXISTS chat_threads (
  id TEXT PRIMARY KEY,
  scope TEXT NOT NULL,
  bay_id TEXT NOT NULL DEFAULT '',
  autonomy TEXT NOT NULL DEFAULT 'supervised',
  tainted INTEGER NOT NULL DEFAULT 0,
  taint_reason TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS chat_messages (
  id TEXT PRIMARY KEY,
  thread_id TEXT NOT NULL REFERENCES chat_threads(id) ON DELETE CASCADE,
  role TEXT NOT NULL,
  sender TEXT NOT NULL,
  content TEXT NOT NULL,
  tainted INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS manager_transcripts (
  id TEXT PRIMARY KEY,
  thread_id TEXT NOT NULL REFERENCES chat_threads(id) ON DELETE CASCADE,
  from_actor TEXT NOT NULL,
  to_actor TEXT NOT NULL,
  bay_id TEXT NOT NULL DEFAULT '',
  msg_json TEXT NOT NULL,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS interviews (
  id TEXT PRIMARY KEY,
  bay_id TEXT NOT NULL,
  repo_dir TEXT NOT NULL,
  template TEXT NOT NULL,
  detection_json TEXT NOT NULL,
  answers_json TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS tracker_links (
  id TEXT PRIMARY KEY,
  provider TEXT NOT NULL,
  issue_id TEXT NOT NULL,
  bay_id TEXT NOT NULL,
  run_id TEXT NOT NULL,
  comments_json TEXT NOT NULL DEFAULT '[]',
  created_at TEXT NOT NULL
);
