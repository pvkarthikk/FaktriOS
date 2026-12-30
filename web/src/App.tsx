import React, { useEffect, useState } from 'react';

interface Panel {
  id: string;
  title: string;
  path: string;
  category: string;
  description: string;
}

interface ActionCard {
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

interface Snapshot {
  profile: string;
  panels: Panel[];
  bays: Array<{ id: string; name: string; status: string; trusted_branch: string }>;
  approvals: ActionCard[];
  changesets: Array<{ id: string; title: string; status: string; releases_emitted: number }>;
  templates: Array<{ id: string; name: string; version: string; lang: string; framework: string; app_type: string }>;
  proposals: Array<{ proposal_id: string; title: string; status: string; verdict: string; confidence: number; requires_admin: boolean }>;
  audit_count: number;
  events: Array<{ time: string; kind: string; detail: string }>;
}

const DEFAULT_PANELS: Panel[] = [
  { id: 'dashboard', title: 'Factory Overview', path: '/', category: 'core', description: 'Live factory status, assembly lines, and health checks.' },
  { id: 'bays', title: 'Bays', path: '/bays', category: 'core', description: 'Registered bays, trust pins, and privilege baselines.' },
  { id: 'runs', title: 'Runs', path: '/runs', category: 'core', description: 'Active and historical bay executions and repair loops.' },
  { id: 'queue', title: 'Assembly Lines', path: '/queue', category: 'core', description: 'Serial queue and parallel git worktree assembly lines.' },
  { id: 'handoffs', title: 'Handoffs & Receipts', path: '/handoffs', category: 'core', description: 'Signed typed contracts, receipts, and release badges.' },
  { id: 'approvals', title: 'Approvals', path: '/approvals', category: 'governance', description: 'Daemon-only Action Cards bound by cryptographic digest.' },
  { id: 'changesets', title: 'Change Sets', path: '/changesets', category: 'governance', description: 'Linked cross-bay PRs merged strictly in dependency order.' },
  { id: 'chat', title: 'Managers Chat', path: '/chat', category: 'managers', description: 'Factory Manager and Bay Manager threads with taint isolation.' },
  { id: 'federation', title: 'Federation', path: '/federation', category: 'federation', description: 'Paired remote factories, Ed25519 keys, and attestations.' },
  { id: 'templates', title: 'Templates', path: '/templates', category: 'catalog', description: '8 curated v1 combos and admin-pinned Git template packs.' },
  { id: 'memory-evolve', title: 'Memory & Evolution', path: '/memory-evolve', category: 'intelligence', description: '3-tier bay memory with taint tracking and daemon-graded trials.' },
  { id: 'audit', title: 'Audit & Settings', path: '/audit', category: 'governance', description: 'Tamper-evident hash chain, anchors, and S18 controls.' },
];

export default function App() {
  const [activeView, setActiveView] = useState<string>('dashboard');
  const [token, setToken] = useState<string>('');
  const [csrf, setCsrf] = useState<string>('');
  const [username, setUsername] = useState<string>('admin');
  const [password, setPassword] = useState<string>('');
  const [error, setError] = useState<string>('');
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null);
  const [notice, setNotice] = useState<string>('');

  const loadSnapshot = async (authToken: string) => {
    const res = await fetch('/api/ui/snapshot', {
      headers: { Authorization: `Bearer ${authToken}` },
    });
    if (res.status === 401) {
      setToken('');
      setSnapshot(null);
      return;
    }
    if (!res.ok) {
      throw new Error(`HTTP ${res.status}`);
    }
    const data = (await res.json()) as Snapshot;
    setSnapshot(data);
  };

  useEffect(() => {
    if (!token) return;
    loadSnapshot(token).catch((e) => setError(String(e)));
    const timer = setInterval(() => {
      loadSnapshot(token).catch(() => {});
    }, 5000);
    return () => clearInterval(timer);
  }, [token]);

  const handleLogin = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    try {
      const res = await fetch('/api/ui/login', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ username, password }),
      });
      if (!res.ok) {
        const body = await res.text();
        setError(body || `Login failed (${res.status})`);
        return;
      }
      const data = (await res.json()) as { token: string; csrf_token: string };
      setToken(data.token);
      setCsrf(data.csrf_token);
    } catch (err) {
      setError(String(err));
    }
  };

  const handleActionCard = async (card: ActionCard, approve: boolean) => {
    if (!card.daemon_issued) {
      setError('Blocked: non-daemon Action Card rejected (S18)');
      return;
    }
    const res = await fetch('/api/ui/action-card', {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${token}`,
        'X-Faktri-CSRF': csrf,
      },
      body: JSON.stringify({ card_id: card.id, approval_id: card.approval_id, bound_digest: card.bound_digest, approve }),
    });
    if (!res.ok) {
      setError(await res.text());
      return;
    }
    setNotice(`Action card ${card.id} ${approve ? 'approved' : 'rejected'}`);
    await loadSnapshot(token);
  };

  const panels = snapshot?.panels?.length ? snapshot.panels : DEFAULT_PANELS;

  if (!token) {
    return (
      <main className="login-shell">
        <section className="login-card">
          <h1>FaktriOS Control Plane</h1>
          <p className="muted">Mandatory authentication required (S18). Strict CSP &amp; CSRF enforced.</p>
          <form onSubmit={handleLogin}>
            <label>
              Username
              <input value={username} onChange={(e) => setUsername(e.target.value)} required />
            </label>
            <label>
              Password
              <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} required />
            </label>
            {error && <p className="error">{error}</p>}
            <button type="submit">Sign In</button>
          </form>
        </section>
      </main>
    );
  }

  return (
    <div className="app-shell">
      <aside className="sidebar">
        <div className="brand">
          <strong>FaktriOS</strong>
          <span className="pill">{snapshot?.profile || 'full'}</span>
        </div>
        <nav>
          {panels.map((p) => (
            <button
              key={p.id}
              className={activeView === p.id ? 'nav-btn active' : 'nav-btn'}
              onClick={() => setActiveView(p.id)}
            >
              {p.title}
            </button>
          ))}
        </nav>
      </aside>
      <main className="content">
        <header className="topbar">
          <h2>{panels.find((p) => p.id === activeView)?.title || 'FaktriOS'}</h2>
          <div className="topbar-actions">
            {notice && <span className="notice">{notice}</span>}
            {error && <span className="error-inline">{error}</span>}
            <button onClick={() => setToken('')}>Sign Out</button>
          </div>
        </header>

        <section className="grid">
          <article className="card">
            <h3>Registered Bays ({snapshot?.bays.length ?? 0})</h3>
            <ul>
              {(snapshot?.bays ?? []).map((b) => (
                <li key={b.id}>
                  <strong>{b.id}</strong> — {b.status} (<code>{b.trusted_branch}</code>)
                </li>
              ))}
            </ul>
          </article>

          <article className="card">
            <h3>Daemon-Only Action Cards ({snapshot?.approvals.length ?? 0})</h3>
            {(snapshot?.approvals ?? []).map((c) => (
              <div key={c.id} className="action-card">
                <div className="action-card-head">
                  <strong>{c.title}</strong>
                  <span className="pill">{c.daemon_issued ? 'daemon-signed' : 'untrusted'}</span>
                </div>
                <p>{c.summary}</p>
                <div className="action-card-buttons">
                  <button onClick={() => handleActionCard(c, true)}>Approve</button>
                  <button className="secondary" onClick={() => handleActionCard(c, false)}>Reject</button>
                </div>
              </div>
            ))}
          </article>

          <article className="card">
            <h3>Linked Change Sets ({snapshot?.changesets.length ?? 0})</h3>
            <ul>
              {(snapshot?.changesets ?? []).map((cs) => (
                <li key={cs.id}>
                  <strong>{cs.id}</strong>: {cs.title} — <em>{cs.status}</em> (releases: {cs.releases_emitted})
                </li>
              ))}
            </ul>
          </article>

          <article className="card">
            <h3>Template Catalog ({snapshot?.templates.length ?? 0})</h3>
            <ul>
              {(snapshot?.templates ?? []).map((t) => (
                <li key={t.id}>
                  <strong>{t.id}</strong> ({t.version}) — {t.lang}/{t.framework}/{t.app_type}
                </li>
              ))}
            </ul>
          </article>

          <article className="card">
            <h3>Governed Evolution ({snapshot?.proposals.length ?? 0})</h3>
            <ul>
              {(snapshot?.proposals ?? []).map((p) => (
                <li key={p.proposal_id}>
                  <strong>{p.proposal_id}</strong>: {p.title} — {p.status} / {p.verdict} (conf: {p.confidence})
                </li>
              ))}
            </ul>
          </article>

          <article className="card">
            <h3>Audit Chain &amp; Live Events</h3>
            <p>Verified audit entries: <strong>{snapshot?.audit_count ?? 0}</strong></p>
            <ul>
              {(snapshot?.events ?? []).slice(-6).map((ev, idx) => (
                <li key={idx}><code>{ev.kind}</code> — {ev.detail}</li>
              ))}
            </ul>
          </article>
        </section>
      </main>
    </div>
  );
}
