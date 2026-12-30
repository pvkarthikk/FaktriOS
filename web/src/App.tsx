import React, { useCallback, useEffect, useState } from 'react';
import type { Panel, Snapshot } from './types';
import {
  ApprovalsView,
  AuditView,
  BaysView,
  ChangeSetsView,
  ChatView,
  DashboardView,
  FederationView,
  HandoffsView,
  MemoryEvolveView,
  QueueView,
  RunsView,
  TemplatesView,
} from './views';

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

function panelIdFromPath(pathname: string, panels: Panel[]): string {
  const clean = pathname === '/' ? '/' : pathname.replace(/\/+$/, '');
  const match = panels.find((p) => p.path === clean);
  return match ? match.id : 'dashboard';
}

export default function App() {
  const [activeView, setActiveView] = useState<string>(() =>
    panelIdFromPath(window.location.pathname, DEFAULT_PANELS),
  );
  const [token, setToken] = useState<string>('');
  const [csrf, setCsrf] = useState<string>('');
  const [username, setUsername] = useState<string>('admin');
  const [password, setPassword] = useState<string>('');
  const [error, setError] = useState<string>('');
  const [snapshot, setSnapshot] = useState<Snapshot | null>(null);
  const [notice, setNotice] = useState<string>('');

  const loadSnapshot = useCallback(async (authToken: string) => {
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
  }, []);

  useEffect(() => {
    const onPop = () => {
      const list = snapshot?.panels?.length ? snapshot.panels : DEFAULT_PANELS;
      setActiveView(panelIdFromPath(window.location.pathname, list));
    };
    window.addEventListener('popstate', onPop);
    return () => window.removeEventListener('popstate', onPop);
  }, [snapshot]);

  useEffect(() => {
    if (!token) return;
    loadSnapshot(token).catch((e) => setError(String(e)));
    const timer = setInterval(() => {
      loadSnapshot(token).catch(() => {});
    }, 5000);
    return () => clearInterval(timer);
  }, [token, loadSnapshot]);

  const navigate = (panelId: string, path: string) => {
    setActiveView(panelId);
    setError('');
    if (window.location.pathname !== path) {
      window.history.pushState({}, '', path);
    }
  };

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

  const apiPost = async (path: string, body: unknown): Promise<unknown> => {
    setError('');
    const res = await fetch(path, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${token}`,
        'X-Faktri-CSRF': csrf,
      },
      body: JSON.stringify(body),
    });
    if (!res.ok) {
      const txt = await res.text();
      setError(txt || `Request failed (${res.status})`);
      throw new Error(txt || `HTTP ${res.status}`);
    }
    const json = await res.json();
    await loadSnapshot(token);
    return json;
  };

  const notify = (msg: string) => {
    setNotice(msg);
    setError('');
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

  const activePanel = panels.find((p) => p.id === activeView) || panels[0];

  const renderView = () => {
    if (!snapshot) {
      return <article className="card"><p className="muted">Loading factory snapshot...</p></article>;
    }
    switch (activeView) {
      case 'dashboard':
        return <DashboardView snapshot={snapshot} onNavigate={navigate} />;
      case 'bays':
        return <BaysView snapshot={snapshot} apiPost={apiPost} onNotify={notify} />;
      case 'runs':
        return <RunsView snapshot={snapshot} />;
      case 'queue':
        return <QueueView snapshot={snapshot} />;
      case 'handoffs':
        return <HandoffsView snapshot={snapshot} />;
      case 'approvals':
        return <ApprovalsView snapshot={snapshot} apiPost={apiPost} onNotify={notify} />;
      case 'changesets':
        return <ChangeSetsView snapshot={snapshot} apiPost={apiPost} onNotify={notify} />;
      case 'chat':
        return <ChatView snapshot={snapshot} apiPost={apiPost} onNotify={notify} />;
      case 'federation':
        return <FederationView snapshot={snapshot} />;
      case 'templates':
        return <TemplatesView snapshot={snapshot} />;
      case 'memory-evolve':
        return <MemoryEvolveView snapshot={snapshot} apiPost={apiPost} onNotify={notify} />;
      case 'audit':
        return <AuditView snapshot={snapshot} />;
      default:
        return <DashboardView snapshot={snapshot} onNavigate={navigate} />;
    }
  };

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
              onClick={() => navigate(p.id, p.path)}
            >
              {p.title}
            </button>
          ))}
        </nav>
      </aside>
      <main className="content">
        <header className="topbar">
          <div>
            <h2>{activePanel.title}</h2>
            <p className="muted topbar-desc">{activePanel.description}</p>
          </div>
          <div className="topbar-actions">
            {notice && <span className="notice">{notice}</span>}
            {error && <span className="error-inline">{error}</span>}
            <button className="secondary" onClick={() => setToken('')}>Sign Out</button>
          </div>
        </header>
        {renderView()}
      </main>
    </div>
  );
}
