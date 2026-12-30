import React, { useState } from 'react';
import type { ActionCard, ApiPostFn, NavigateFn, Snapshot } from './types';

function statusClass(status: string): string {
  const s = (status || '').toLowerCase();
  if (['active', 'completed', 'passed', 'merged', 'online', 'approved', 'adopted', 'improved'].includes(s)) {
    return 'pill ok';
  }
  if (['failed', 'error', 'revoked', 'aborted', 'regressed', 'canceled', 'rejected', 'tainted'].includes(s)) {
    return 'pill danger';
  }
  if (['pending', 'queued', 'running', 'awaiting_approval', 'awaiting_pr_merge', 'trial', 'retiring', 'open'].includes(s)) {
    return 'pill warn';
  }
  return 'pill';
}

export function DashboardView({
  snapshot,
  onNavigate,
}: {
  snapshot: Snapshot;
  onNavigate: NavigateFn;
}) {
  const spend = snapshot.metrics?.spend_usd ?? 0;
  const activeRuns = snapshot.runs.filter((r) => r.status === 'running' || r.status === 'queued').length;
  return (
    <div className="view-stack">
      {snapshot.pauses.length > 0 && (
        <div className="banner-warn">
          <strong>Active Pauses ({snapshot.pauses.length}):</strong>{' '}
          {snapshot.pauses.map((p) => `${p.scope_key} (${p.actor_role})`).join(', ')}
        </div>
      )}

      <section className="kpi-grid">
        <button className="kpi-card" onClick={() => onNavigate('bays', '/bays')}>
          <span className="kpi-label">Registered Bays</span>
          <strong className="kpi-value">{snapshot.bays.length}</strong>
        </button>
        <button className="kpi-card" onClick={() => onNavigate('runs', '/runs')}>
          <span className="kpi-label">Total / Active Runs</span>
          <strong className="kpi-value">
            {snapshot.runs.length} <span className="muted">/ {activeRuns} active</span>
          </strong>
        </button>
        <button className="kpi-card" onClick={() => onNavigate('approvals', '/approvals')}>
          <span className="kpi-label">Pending Approvals</span>
          <strong className="kpi-value">{snapshot.approvals.length}</strong>
        </button>
        <button className="kpi-card" onClick={() => onNavigate('audit', '/audit')}>
          <span className="kpi-label">Audit Chain</span>
          <strong className="kpi-value">
            {snapshot.audit_count}{' '}
            <span className={snapshot.audit_valid ? 'pill ok' : 'pill danger'}>
              {snapshot.audit_valid ? 'valid' : 'broken'}
            </span>
          </strong>
        </button>
        <button className="kpi-card" onClick={() => onNavigate('runs', '/runs')}>
          <span className="kpi-label">Today&apos;s Spend</span>
          <strong className="kpi-value">${spend.toFixed(4)}</strong>
        </button>
      </section>

      <section className="grid">
        <article className="card">
          <h3>Live Activity Feed</h3>
          {snapshot.events.length === 0 ? (
            <p className="muted">No live run events captured yet.</p>
          ) : (
            <ul className="plain-list">
              {snapshot.events.slice(-10).reverse().map((ev, idx) => (
                <li key={idx}>
                  <code>{ev.kind}</code> — {ev.detail}{' '}
                  <span className="muted">{ev.time}</span>
                </li>
              ))}
            </ul>
          )}
        </article>

        <article className="card">
          <h3>Quick Navigation</h3>
          <div className="chip-grid">
            {snapshot.panels.filter((p) => p.id !== 'dashboard').map((p) => (
              <button key={p.id} className="chip-btn" onClick={() => onNavigate(p.id, p.path)}>
                <strong>{p.title}</strong>
                <span className="muted">{p.category}</span>
              </button>
            ))}
          </div>
        </article>
      </section>
    </div>
  );
}

export function BaysView({
  snapshot,
  apiPost,
  onNotify,
}: {
  snapshot: Snapshot;
  apiPost: ApiPostFn;
  onNotify: (msg: string) => void;
}) {
  const [simulate, setSimulate] = useState(false);
  const pausedKeys = new Set(snapshot.pauses.map((p) => p.scope_key));

  const triggerRun = async (bayId: string, mode: 'queue' | 'parallel') => {
    await apiPost('/api/ui/run', { bay_id: bayId, mode, simulate });
    onNotify(`Enqueued ${mode} run on ${bayId}${simulate ? ' (simulate)' : ''}`);
  };

  const togglePause = async (scopeKey: string, paused: boolean) => {
    await apiPost('/api/ui/pause', {
      scope_key: scopeKey,
      action: paused ? 'resume' : 'pause',
      reason: 'Triggered from Web UI',
    });
    onNotify(`${paused ? 'Resumed' : 'Paused'} ${scopeKey}`);
  };

  const factoryPaused = pausedKeys.has('factory');

  return (
    <div className="view-stack">
      <div className="toolbar">
        <label className="checkbox-label">
          <input type="checkbox" checked={simulate} onChange={(e) => setSimulate(e.target.checked)} />
          Simulate triggered runs
        </label>
        <button className={factoryPaused ? 'secondary' : 'danger-btn'} onClick={() => togglePause('factory', factoryPaused)}>
          {factoryPaused ? 'Resume Factory' : 'Pause Factory'}
        </button>
      </div>

      <article className="card">
        <h3>Registered Bays ({snapshot.bays.length})</h3>
        {snapshot.bays.length === 0 ? (
          <p className="muted">No bays registered yet.</p>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Bay ID</th>
                  <th>Name</th>
                  <th>Status</th>
                  <th>Trusted Branch</th>
                  <th>Repo / Manifest</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {snapshot.bays.map((b) => {
                  const key = `bay:${b.id}`;
                  const isPaused = pausedKeys.has(key);
                  return (
                    <tr key={b.id}>
                      <td><code>{b.id}</code></td>
                      <td>{b.name}</td>
                      <td>
                        <span className={statusClass(b.status)}>{b.status}</span>{' '}
                        {isPaused && <span className="pill warn">paused</span>}
                      </td>
                      <td><code>{b.trusted_branch}</code></td>
                      <td className="muted">{b.repo_path || b.manifest_path || '—'}</td>
                      <td>
                        <div className="row-actions">
                          <button onClick={() => triggerRun(b.id, 'queue')}>Run (Queue)</button>
                          <button className="secondary" onClick={() => triggerRun(b.id, 'parallel')}>Run (Parallel)</button>
                          <button className="secondary" onClick={() => togglePause(key, isPaused)}>
                            {isPaused ? 'Resume' : 'Pause'}
                          </button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </article>
    </div>
  );
}

export function RunsView({ snapshot }: { snapshot: Snapshot }) {
  const [expanded, setExpanded] = useState<string>('');
  return (
    <article className="card">
      <h3>Runs &amp; Stage Timelines ({snapshot.runs.length})</h3>
      {snapshot.runs.length === 0 ? (
        <p className="muted">No runs recorded yet.</p>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>Run ID</th>
                <th>Bay</th>
                <th>Trigger / Actor</th>
                <th>Mode / Line</th>
                <th>Status</th>
                <th>Cost</th>
                <th>PR</th>
                <th>Stages</th>
              </tr>
            </thead>
            <tbody>
              {snapshot.runs.map((r) => {
                const isOpen = expanded === r.id;
                return (
                  <React.Fragment key={r.id}>
                    <tr>
                      <td><code>{r.id}</code></td>
                      <td><code>{r.bay_id}</code></td>
                      <td>{r.trigger_type} / <span className="muted">{r.initiator_id}</span></td>
                      <td>{r.mode} {r.line_id ? `(${r.line_id})` : ''}</td>
                      <td><span className={statusClass(r.status)}>{r.status}</span></td>
                      <td>${(r.cost_usd ?? 0).toFixed(4)}</td>
                      <td>{r.pr_url ? <code>{r.pr_url}</code> : '—'}</td>
                      <td>
                        <button className="secondary" onClick={() => setExpanded(isOpen ? '' : r.id)}>
                          {isOpen ? 'Hide' : `View (${r.stages?.length ?? 0})`}
                        </button>
                      </td>
                    </tr>
                    {isOpen && (
                      <tr>
                        <td colSpan={8}>
                          <div className="stage-box">
                            {(r.stages ?? []).length === 0 ? (
                              <p className="muted">No stage records loaded for this run.</p>
                            ) : (
                              (r.stages ?? []).map((st) => (
                                <div key={st.id} className="stage-row">
                                  <div className="stage-head">
                                    <strong>{st.stage_id}</strong> ({st.role}) — attempt #{st.attempt}
                                    <span className={statusClass(st.status)}>{st.status}</span>
                                    <span className="muted">exit {st.exit_code} · ${(st.cost_usd ?? 0).toFixed(4)}</span>
                                  </div>
                                  {st.logs && <pre className="log-pre">{st.logs}</pre>}
                                </div>
                              ))
                            )}
                          </div>
                        </td>
                      </tr>
                    )}
                  </React.Fragment>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </article>
  );
}

export function QueueView({ snapshot }: { snapshot: Snapshot }) {
  return (
    <div className="view-stack">
      {snapshot.queues.length === 0 ? (
        <article className="card">
          <h3>Assembly Lines</h3>
          <p className="muted">No registered bays with queue telemetry yet.</p>
        </article>
      ) : (
        snapshot.queues.map((q) => (
          <article key={q.bay_id} className="card">
            <div className="card-head">
              <h3>Bay: <code>{q.bay_id}</code></h3>
              <span className="pill">max_lines: {q.max_lines}</span>
            </div>
            <div className="grid-3">
              <div>
                <h4>Active Lines ({q.active_lines?.length ?? 0})</h4>
                {(q.active_lines ?? []).length === 0 ? (
                  <p className="muted">Idle</p>
                ) : (
                  <ul className="plain-list">
                    {(q.active_lines ?? []).map((r) => (
                      <li key={r.id}><code>{r.id}</code> — {r.line_id || 'line'} ({r.mode})</li>
                    ))}
                  </ul>
                )}
              </div>
              <div>
                <h4>Queued ({q.queued_runs?.length ?? 0})</h4>
                {(q.queued_runs ?? []).length === 0 ? (
                  <p className="muted">Queue empty</p>
                ) : (
                  <ul className="plain-list">
                    {(q.queued_runs ?? []).map((r) => (
                      <li key={r.id}><code>{r.id}</code> — {r.status}</li>
                    ))}
                  </ul>
                )}
              </div>
              <div>
                <h4>Awaiting PR Merge ({q.awaiting_merge?.length ?? 0})</h4>
                {(q.awaiting_merge ?? []).length === 0 ? (
                  <p className="muted">None waiting</p>
                ) : (
                  <ul className="plain-list">
                    {(q.awaiting_merge ?? []).map((r) => (
                      <li key={r.id}><code>{r.id}</code> — {r.pr_url || r.branch_name}</li>
                    ))}
                  </ul>
                )}
              </div>
            </div>
          </article>
        ))
      )}
    </div>
  );
}

export function HandoffsView({ snapshot }: { snapshot: Snapshot }) {
  return (
    <article className="card">
      <h3>Signed Handoff Envelopes ({snapshot.handoffs.length})</h3>
      {snapshot.handoffs.length === 0 ? (
        <p className="muted">No handoff envelopes recorded in the ledger yet.</p>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>Handoff ID</th>
                <th>Event</th>
                <th>Source Bay</th>
                <th>Schema</th>
                <th>Tag</th>
                <th>Migration Brief</th>
                <th>Signature</th>
              </tr>
            </thead>
            <tbody>
              {snapshot.handoffs.map((h) => (
                <tr key={h.handoff_id}>
                  <td><code>{h.handoff_id}</code></td>
                  <td><span className="pill">{h.event}</span></td>
                  <td><code>{h.source.bay_id}</code>{h.source.external ? ' (external)' : ''}</td>
                  <td><code>{h.contract.schema_id}@{h.contract.schema_version}</code></td>
                  <td>{h.source.release_tag || '—'}</td>
                  <td>
                    {h.migration_brief ? (
                      <span className={h.migration_brief.breaking ? 'pill danger' : 'pill ok'}>
                        {h.migration_brief.breaking ? 'breaking' : 'compatible'}: {h.migration_brief.summary}
                      </span>
                    ) : '—'}
                  </td>
                  <td className="muted">{h.signature ? `${h.signature.algorithm}:${h.signature.key_id}` : 'unsigned'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </article>
  );
}

export function ApprovalsView({
  snapshot,
  apiPost,
  onNotify,
}: {
  snapshot: Snapshot;
  apiPost: ApiPostFn;
  onNotify: (msg: string) => void;
}) {
  const decide = async (card: ActionCard, approve: boolean) => {
    if (!card.daemon_issued) {
      throw new Error('Blocked: non-daemon Action Card rejected (S18)');
    }
    await apiPost('/api/ui/action-card', {
      card,
      card_id: card.id,
      approval_id: card.approval_id,
      bound_digest: card.bound_digest,
      approve,
    });
    onNotify(`Action card ${card.id} ${approve ? 'approved' : 'rejected'}`);
  };

  return (
    <article className="card">
      <h3>Daemon-Only Action Cards ({snapshot.approvals.length})</h3>
      {snapshot.approvals.length === 0 ? (
        <p className="muted">No pending approvals.</p>
      ) : (
        snapshot.approvals.map((c) => (
          <div key={c.id} className="action-card">
            <div className="action-card-head">
              <strong>{c.title}</strong>
              <span className={c.daemon_issued ? 'pill ok' : 'pill danger'}>
                {c.daemon_issued ? 'daemon-signed' : 'untrusted'}
              </span>
            </div>
            <p>{c.summary}</p>
            <p className="muted">
              Kind: <code>{c.kind}</code> · Bay: <code>{c.bay_id || 'factory'}</code> · Expires: {c.expires_at || '—'}
            </p>
            <div className="action-card-buttons">
              <button onClick={() => decide(c, true)}>Approve</button>
              <button className="secondary" onClick={() => decide(c, false)}>Reject</button>
            </div>
          </div>
        ))
      )}
    </article>
  );
}

export function ChangeSetsView({
  snapshot,
  apiPost,
  onNotify,
}: {
  snapshot: Snapshot;
  apiPost: ApiPostFn;
  onNotify: (msg: string) => void;
}) {
  const act = async (id: string, action: 'approve' | 'merge' | 'abort', boundDigest: string) => {
    await apiPost('/api/ui/changeset/action', {
      id,
      action,
      bound_digest: boundDigest,
      note: `Triggered via Web UI (${action})`,
    });
    onNotify(`Change set ${id}: ${action}`);
  };

  return (
    <div className="view-stack">
      {snapshot.changesets.length === 0 ? (
        <article className="card">
          <h3>Linked Change Sets</h3>
          <p className="muted">No multi-bay change sets created yet.</p>
        </article>
      ) : (
        snapshot.changesets.map((cs) => (
          <article key={cs.id} className="card">
            <div className="card-head">
              <div>
                <h3><code>{cs.id}</code> — {cs.title}</h3>
                <p className="muted">Created by {cs.created_by} · Releases emitted: {cs.releases_emitted}</p>
              </div>
              <span className={statusClass(cs.status)}>{cs.status}</span>
            </div>
            <div className="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>Order</th>
                    <th>Bay</th>
                    <th>Branch</th>
                    <th>PR</th>
                    <th>Status</th>
                  </tr>
                </thead>
                <tbody>
                  {(cs.members ?? []).map((m) => (
                    <tr key={`${cs.id}-${m.bay_id}`}>
                      <td>{m.order_index + 1}</td>
                      <td><code>{m.bay_id}</code></td>
                      <td><code>{m.branch_name}</code></td>
                      <td><code>{m.pr_url || '—'}</code></td>
                      <td><span className={statusClass(m.status)}>{m.status}</span></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            <div className="action-card-buttons">
              {cs.status === 'open' && (
                <button onClick={() => act(cs.id, 'approve', cs.bound_digest)}>Approve Bundle</button>
              )}
              {cs.status === 'approved' && (
                <button onClick={() => act(cs.id, 'merge', cs.bound_digest)}>Merge in Order</button>
              )}
              {cs.status !== 'merged' && cs.status !== 'aborted' && (
                <button className="secondary" onClick={() => act(cs.id, 'abort', cs.bound_digest)}>Abort</button>
              )}
            </div>
          </article>
        ))
      )}
    </div>
  );
}

export function ChatView({
  snapshot,
  apiPost,
  onNotify,
}: {
  snapshot: Snapshot;
  apiPost: ApiPostFn;
  onNotify: (msg: string) => void;
}) {
  const [selectedThreadId, setSelectedThreadId] = useState<string>('factory');
  const [message, setMessage] = useState<string>('');
  const [sending, setSending] = useState<boolean>(false);

  const threads = snapshot.threads.length
    ? snapshot.threads
    : [{ thread_id: 'factory', bay_id: '', label: 'Factory Manager', tainted: false, taint_reason: '', messages: [] }];
  const active = threads.find((t) => t.thread_id === selectedThreadId) || threads[0];

  const send = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!message.trim()) return;
    setSending(true);
    try {
      await apiPost('/api/ui/chat', {
        thread_id: active.thread_id,
        bay_id: active.bay_id,
        message: message.trim(),
      });
      setMessage('');
      onNotify(`Sent message to ${active.label}`);
    } finally {
      setSending(false);
    }
  };

  const clearTaint = async () => {
    await apiPost('/api/ui/chat', {
      thread_id: active.thread_id,
      bay_id: active.bay_id,
      clear_taint: true,
    });
    onNotify(`Cleared taint lock on ${active.thread_id}`);
  };

  return (
    <div className="chat-layout">
      <aside className="card chat-sidebar">
        <h3>Manager Threads</h3>
        {threads.map((t) => (
          <button
            key={t.thread_id}
            className={t.thread_id === active.thread_id ? 'nav-btn active' : 'nav-btn'}
            onClick={() => setSelectedThreadId(t.thread_id)}
          >
            <span>{t.label}</span>
            {t.tainted && <span className="pill danger">tainted</span>}
          </button>
        ))}
      </aside>
      <section className="card chat-main">
        <div className="card-head">
          <h3>{active.label}</h3>
          {active.tainted ? (
            <div className="row-actions">
              <span className="pill danger">Taint Locked: {active.taint_reason || 'untrusted data'}</span>
              <button className="secondary" onClick={clearTaint}>Clear Taint</button>
            </div>
          ) : (
            <span className="pill ok">Clean thread</span>
          )}
        </div>
        <div className="transcript">
          {active.messages.length === 0 ? (
            <p className="muted">No messages yet. Managers require a configured LLM provider (K5).</p>
          ) : (
            active.messages.map((m) => (
              <div key={m.id} className="msg-card">
                <div className="msg-meta">
                  <strong>{m.from}</strong> → {m.to}
                  {m.tainted && <span className="pill danger">tainted</span>}
                  <span className="muted">{m.created_at}</span>
                </div>
                <p>{m.text}</p>
                {m.reply && <div className="msg-reply"><strong>Reply:</strong> {m.reply}</div>}
              </div>
            ))
          )}
        </div>
        <form className="chat-form" onSubmit={send}>
          <input
            placeholder={`Message ${active.label}...`}
            value={message}
            onChange={(e) => setMessage(e.target.value)}
            disabled={sending}
          />
          <button type="submit" disabled={sending}>{sending ? 'Sending...' : 'Send'}</button>
        </form>
      </section>
    </div>
  );
}

export function FederationView({ snapshot }: { snapshot: Snapshot }) {
  const { factory_id, peers, keys } = snapshot.federation;
  return (
    <div className="view-stack">
      <article className="card">
        <h3>Local Factory Identity</h3>
        <p>Factory ID: <code>{factory_id || 'local-default'}</code></p>
      </article>

      <article className="card">
        <h3>Paired Remote Peers ({peers.length})</h3>
        {peers.length === 0 ? (
          <p className="muted">No remote factories paired yet.</p>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Peer ID</th>
                  <th>Endpoint</th>
                  <th>Protocol</th>
                  <th>Status</th>
                  <th>Scopes</th>
                </tr>
              </thead>
              <tbody>
                {peers.map((p) => (
                  <tr key={p.peer_id}>
                    <td><code>{p.peer_id}</code></td>
                    <td><code>{p.endpoint}</code></td>
                    <td><code>{p.protocol}</code></td>
                    <td><span className={statusClass(p.status)}>{p.status}</span></td>
                    <td>{(p.scopes ?? []).join(', ') || '—'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </article>

      <article className="card">
        <h3>Ed25519 Signing Keys ({keys.length})</h3>
        {keys.length === 0 ? (
          <p className="muted">No federation keys generated yet.</p>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Key ID</th>
                  <th>Status</th>
                  <th>Public Key (hex)</th>
                  <th>Created</th>
                </tr>
              </thead>
              <tbody>
                {keys.map((k) => (
                  <tr key={k.key_id}>
                    <td><code>{k.key_id}</code></td>
                    <td><span className={statusClass(k.status)}>{k.status}</span></td>
                    <td><code>{k.public_hex.slice(0, 24)}…</code></td>
                    <td className="muted">{k.created_at}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </article>
    </div>
  );
}

export function TemplatesView({ snapshot }: { snapshot: Snapshot }) {
  const [query, setQuery] = useState('');
  const q = query.trim().toLowerCase();
  const filtered = snapshot.templates.filter(
    (t) =>
      !q ||
      t.id.toLowerCase().includes(q) ||
      (t.lang || '').toLowerCase().includes(q) ||
      (t.framework || '').toLowerCase().includes(q) ||
      (t.app_type || '').toLowerCase().includes(q),
  );
  return (
    <div className="view-stack">
      <div className="toolbar">
        <input
          placeholder="Filter templates (go, node, python, rust, web...)"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <span className="muted">{filtered.length} of {snapshot.templates.length} combos</span>
      </div>
      <div className="grid">
        {filtered.map((t) => (
          <article key={t.id} className="card">
            <div className="card-head">
              <h3><code>{t.id}</code></h3>
              <span className="pill">{t.version}</span>
            </div>
            <p>{t.description || t.name}</p>
            <p className="muted">
              {t.lang || '—'} / {t.framework || '—'} / {t.app_type || '—'}
              {t.pack_id ? ` · pack: ${t.pack_id}` : ' · built-in'}
            </p>
          </article>
        ))}
      </div>
    </div>
  );
}

export function MemoryEvolveView({
  snapshot,
  apiPost,
  onNotify,
}: {
  snapshot: Snapshot;
  apiPost: ApiPostFn;
  onNotify: (msg: string) => void;
}) {
  const approvePlaybook = async (id: string) => {
    await apiPost('/api/ui/memory/approve', { id });
    onNotify(`Approved playbook ${id}`);
  };
  const evolveAct = async (id: string, action: 'trial' | 'adopt' | 'revert') => {
    await apiPost('/api/ui/evolve/action', { id, action, reason: `Triggered via Web UI (${action})` });
    onNotify(`Proposal ${id}: ${action}`);
  };

  return (
    <div className="view-stack">
      <article className="card">
        <h3>3-Tier Bay Memory ({snapshot.memory.length})</h3>
        {snapshot.memory.length === 0 ? (
          <p className="muted">No memory entries recorded yet.</p>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Bay</th>
                  <th>Tier</th>
                  <th>Key</th>
                  <th>Taint</th>
                  <th>Active</th>
                  <th>Content</th>
                  <th>Action</th>
                </tr>
              </thead>
              <tbody>
                {snapshot.memory.map((m) => (
                  <tr key={m.id}>
                    <td><code>{m.bay_id}</code></td>
                    <td><span className="pill">{m.tier}</span></td>
                    <td><code>{m.key}</code></td>
                    <td>
                      <span className={m.tainted ? 'pill danger' : 'pill ok'}>
                        {m.tainted ? 'tainted' : 'clean'}
                      </span>
                    </td>
                    <td>{m.active ? 'yes' : 'no'}</td>
                    <td className="muted">{m.content.slice(0, 80)}</td>
                    <td>
                      {m.tier === 'procedural' && !m.active ? (
                        <button onClick={() => approvePlaybook(m.id)}>Approve Playbook</button>
                      ) : '—'}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </article>

      <article className="card">
        <div className="card-head">
          <h3>Governed Evolution ({snapshot.proposals.length})</h3>
          <span className={snapshot.evolve_config.enabled ? 'pill ok' : 'pill warn'}>
            {snapshot.evolve_config.enabled
              ? `enabled (cap: ${snapshot.evolve_config.max_open_factory})`
              : 'disabled by default (R8)'}
          </span>
        </div>
        {snapshot.proposals.length === 0 ? (
          <p className="muted">No evolution proposals yet.</p>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>ID</th>
                  <th>Title</th>
                  <th>Target</th>
                  <th>Status</th>
                  <th>Verdict (Daemon)</th>
                  <th>Conf.</th>
                  <th>Admin?</th>
                  <th>Actions</th>
                </tr>
              </thead>
              <tbody>
                {snapshot.proposals.map((p) => (
                  <tr key={p.proposal_id}>
                    <td><code>{p.proposal_id}</code></td>
                    <td>{p.title}</td>
                    <td><code>{p.target_kind}</code></td>
                    <td><span className={statusClass(p.status)}>{p.status}</span></td>
                    <td><span className={statusClass(p.verdict)}>{p.verdict}</span></td>
                    <td>{p.confidence.toFixed(2)}</td>
                    <td>{p.requires_admin ? 'yes' : 'no'}</td>
                    <td>
                      <div className="row-actions">
                        {p.status === 'open' && (
                          <button onClick={() => evolveAct(p.proposal_id, 'trial')}>Start Trial</button>
                        )}
                        {p.status === 'trial' && (
                          <button className="secondary" onClick={() => evolveAct(p.proposal_id, 'revert')}>Revert</button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </article>
    </div>
  );
}

export function AuditView({ snapshot }: { snapshot: Snapshot }) {
  return (
    <div className="view-stack">
      <section className="grid">
        <article className="card">
          <h3>Tamper-Evident Audit Chain</h3>
          <p>
            Status:{' '}
            <span className={snapshot.audit_valid ? 'pill ok' : 'pill danger'}>
              {snapshot.audit_valid ? 'verified intact' : 'integrity failure'}
            </span>
          </p>
          <p>Events checked: <strong>{snapshot.audit_count}</strong></p>
          <p className="muted">
            Latest checkpoint:{' '}
            {snapshot.audit_checkpoint
              ? `seq #${snapshot.audit_checkpoint.seq} signed by ${snapshot.audit_checkpoint.key_id}`
              : 'none anchored yet'}
          </p>
        </article>

        <article className="card">
          <h3>S18 Security Controls</h3>
          <ul className="plain-list">
            <li><span className="pill ok">active</span> Mandatory auth on all API routes</li>
            <li><span className="pill ok">active</span> Strict CSP (<code>default-src &apos;self&apos;</code>)</li>
            <li><span className="pill ok">active</span> CSRF token check on all mutations</li>
            <li><span className="pill ok">active</span> Host &amp; Origin loopback enforcement</li>
            <li><span className="pill ok">active</span> TLS 1.3 required for non-loopback bind</li>
          </ul>
        </article>
      </section>

      <article className="card">
        <h3>Recent Audit Events ({snapshot.audit_events.length})</h3>
        {snapshot.audit_events.length === 0 ? (
          <p className="muted">No audit events recorded yet.</p>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>Seq</th>
                  <th>Timestamp</th>
                  <th>Actor</th>
                  <th>Role</th>
                  <th>Action</th>
                  <th>Target</th>
                  <th>Hash</th>
                </tr>
              </thead>
              <tbody>
                {snapshot.audit_events.map((ev) => (
                  <tr key={ev.seq}>
                    <td>{ev.seq}</td>
                    <td className="muted">{ev.ts}</td>
                    <td><code>{ev.actor_id}</code></td>
                    <td>{ev.actor_role}</td>
                    <td><code>{ev.action}</code></td>
                    <td>{ev.target}</td>
                    <td><code>{ev.hash.slice(0, 12)}…</code></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </article>
    </div>
  );
}
