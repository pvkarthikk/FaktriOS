export interface Panel {
  id: string;
  title: string;
  path: string;
  category: string;
  description: string;
}

export interface BaySummary {
  id: string;
  name: string;
  status: string;
  trusted_branch: string;
  repo_path?: string;
  manifest_path?: string;
}

export interface StageRecord {
  id: string;
  run_id: string;
  stage_id: string;
  role: string;
  status: string;
  attempt: number;
  exit_code: number;
  cost_usd: number;
  logs?: string;
  started_at?: string;
  finished_at?: string;
}

export interface RunRecord {
  id: string;
  root_run_id: string;
  bay_id: string;
  trigger_type: string;
  initiator_id: string;
  mode: string;
  queue_gate: string;
  line_id?: string;
  branch_name?: string;
  pr_url?: string;
  status: string;
  cancel_reason?: string;
  cost_usd: number;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  stages?: StageRecord[];
}

export interface QueueViewData {
  bay_id: string;
  max_lines: number;
  active_lines: RunRecord[] | null;
  queued_runs: RunRecord[] | null;
  awaiting_merge: RunRecord[] | null;
}

export interface HandoffEnvelope {
  envelope_version: string;
  handoff_id: string;
  event: string;
  source: {
    factory_id: string;
    bay_id: string;
    run_id: string;
    emitted_at: string;
    release_tag?: string;
    external?: boolean;
  };
  contract: {
    schema_id: string;
    schema_version: string;
    adapter_kind?: string;
  };
  migration_brief?: {
    breaking: boolean;
    summary: string;
  };
  signature?: {
    algorithm: string;
    key_id: string;
  };
}

export interface ActionCard {
  id: string;
  kind: string;
  approval_id?: string;
  bound_digest?: string;
  bay_id?: string;
  title: string;
  summary: string;
  daemon_issued: boolean;
  signature: string;
  expires_at?: string;
}

export interface ChangeSetMember {
  bay_id: string;
  run_id?: string;
  branch_name: string;
  pr_url: string;
  order_index: number;
  status: string;
}

export interface ChangeSetRecord {
  id: string;
  title: string;
  created_by: string;
  status: string;
  approval_id: string;
  bound_digest: string;
  members: ChangeSetMember[] | null;
  releases_emitted: number;
  abort_reason?: string;
  created_at: string;
}

export interface ManagerMsg {
  id: string;
  thread_id: string;
  from: string;
  to: string;
  bay_id?: string;
  text: string;
  reply?: string;
  tainted: boolean;
  created_at: string;
}

export interface ChatThread {
  thread_id: string;
  bay_id: string;
  label: string;
  tainted: boolean;
  taint_reason: string;
  messages: ManagerMsg[];
}

export interface PeerRecord {
  peer_id: string;
  endpoint: string;
  key_id: string;
  scopes: string[] | null;
  status: string;
  protocol: string;
  stream_active: boolean;
  created_at: string;
}

export interface KeyRecord {
  key_id: string;
  status: string;
  public_hex: string;
  created_at: string;
  rotated_at?: string;
  revoked_at?: string;
}

export interface TemplateInfo {
  id: string;
  name: string;
  version: string;
  kind: string;
  scope: string;
  description: string;
  lang?: string;
  framework?: string;
  app_type?: string;
  pack_id?: string;
}

export interface MemoryEntry {
  id: string;
  bay_id: string;
  tier: string;
  key: string;
  content: string;
  tainted: boolean;
  active: boolean;
  pinned_until?: string;
  shared: boolean;
  approved_by?: string;
  created_at: string;
}

export interface ProposalRecord {
  proposal_id: string;
  scope: string;
  bay_id?: string;
  title: string;
  summary: string;
  target_kind: string;
  status: string;
  verdict: string;
  confidence: number;
  requires_admin: boolean;
  baseline_success_rate: number;
  trial_success_rate: number;
}

export interface AuditEvent {
  seq: number;
  ts: string;
  actor_id: string;
  actor_role: string;
  action: string;
  target: string;
  hash: string;
}

export interface AuditCheckpoint {
  id: number;
  seq: number;
  event_hash: string;
  key_id: string;
  created_at: string;
}

export interface MetricsSummary {
  bay_id: string;
  day: string;
  runs_total: number;
  runs_succeeded: number;
  runs_failed: number;
  spend_usd: number;
  budget_max_usd?: number;
  budget_exceeded: boolean;
}

export interface PauseScope {
  scope_key: string;
  paused_by: string;
  actor_role: string;
  reason: string;
  paused_at: string;
}

export interface UIEvent {
  time: string;
  kind: string;
  detail: string;
}

export interface Snapshot {
  profile: string;
  panels: Panel[];
  bays: BaySummary[];
  runs: RunRecord[];
  queues: QueueViewData[];
  handoffs: HandoffEnvelope[];
  approvals: ActionCard[];
  changesets: ChangeSetRecord[];
  threads: ChatThread[];
  federation: {
    factory_id: string;
    peers: PeerRecord[];
    keys: KeyRecord[];
  };
  templates: TemplateInfo[];
  memory: MemoryEntry[];
  proposals: ProposalRecord[];
  evolve_config: {
    enabled: boolean;
    max_open_factory: number;
  };
  audit_count: number;
  audit_valid: boolean;
  audit_events: AuditEvent[];
  audit_checkpoint: AuditCheckpoint | null;
  metrics: MetricsSummary;
  pauses: PauseScope[];
  events: UIEvent[];
}

export type ApiPostFn = (path: string, body: unknown) => Promise<unknown>;
export type NavigateFn = (panelId: string, path: string) => void;
