-- Phase 8 (M4 Exit): Templates, Linked Change Sets, 3-Tier Memory, and Governed Evolution.

CREATE TABLE IF NOT EXISTS factory_settings (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS template_packs (
    id          TEXT PRIMARY KEY,
    git_url     TEXT NOT NULL,
    commit_sha  TEXT NOT NULL,
    sha256      TEXT NOT NULL,
    templates   TEXT NOT NULL DEFAULT '{}',
    added_by    TEXT NOT NULL,
    added_at    TEXT NOT NULL,
    updated_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS changesets (
    id               TEXT PRIMARY KEY,
    title            TEXT NOT NULL,
    created_by       TEXT NOT NULL,
    status           TEXT NOT NULL,
    approval_id      TEXT NOT NULL DEFAULT '',
    bound_digest     TEXT NOT NULL DEFAULT '',
    releases_emitted INTEGER NOT NULL DEFAULT 0,
    abort_reason     TEXT NOT NULL DEFAULT '',
    created_at       TEXT NOT NULL,
    updated_at       TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS changeset_members (
    changeset_id TEXT NOT NULL,
    bay_id       TEXT NOT NULL,
    run_id       TEXT NOT NULL DEFAULT '',
    branch_name  TEXT NOT NULL,
    pr_url       TEXT NOT NULL,
    order_index  INTEGER NOT NULL,
    status       TEXT NOT NULL,
    PRIMARY KEY (changeset_id, bay_id),
    FOREIGN KEY (changeset_id) REFERENCES changesets(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS memory_entries (
    id           TEXT PRIMARY KEY,
    bay_id       TEXT NOT NULL,
    tier         TEXT NOT NULL,
    key          TEXT NOT NULL,
    content      TEXT NOT NULL,
    tainted      INTEGER NOT NULL DEFAULT 0,
    active       INTEGER NOT NULL DEFAULT 1,
    pinned_until TEXT NOT NULL DEFAULT '',
    shared       INTEGER NOT NULL DEFAULT 0,
    approved_by  TEXT NOT NULL DEFAULT '',
    source_ids   TEXT NOT NULL DEFAULT '[]',
    created_at   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_memory_bay_tier ON memory_entries(bay_id, tier);

CREATE TABLE IF NOT EXISTS evolution_proposals (
    id                    TEXT PRIMARY KEY,
    scope                 TEXT NOT NULL,
    factory_id            TEXT NOT NULL,
    bay_id                TEXT NOT NULL DEFAULT '',
    proposed_by           TEXT NOT NULL,
    category              TEXT NOT NULL,
    title                 TEXT NOT NULL,
    summary               TEXT NOT NULL,
    target_kind           TEXT NOT NULL,
    target_path           TEXT NOT NULL,
    patch                 TEXT NOT NULL,
    episode_ids           TEXT NOT NULL DEFAULT '[]',
    confidence            REAL NOT NULL DEFAULT 0,
    verdict               TEXT NOT NULL DEFAULT 'pending',
    requires_admin        INTEGER NOT NULL DEFAULT 0,
    status                TEXT NOT NULL DEFAULT 'open',
    trial_overlay_path    TEXT NOT NULL DEFAULT '',
    baseline_success_rate REAL NOT NULL DEFAULT 0,
    trial_success_rate    REAL NOT NULL DEFAULT 0,
    trial_runs            INTEGER NOT NULL DEFAULT 0,
    trial_successes       INTEGER NOT NULL DEFAULT 0,
    pr_url                TEXT NOT NULL DEFAULT '',
    revert_reason         TEXT NOT NULL DEFAULT '',
    created_at            TEXT NOT NULL,
    updated_at            TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_evolve_status ON evolution_proposals(status);
