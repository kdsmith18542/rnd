import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  BookOpen,
  Check,
  Feather,
  FileText,
  FlaskConical,
  Folder,
  KeyRound,
  Loader2,
  MessagesSquare,
  Plus,
  Settings as SettingsIcon,
  Trash2,
  X,
} from 'lucide-react';
import { ApiError, api, errorMessage } from './api';
import { onRndEvent } from './events';
import type { ModelInfo, Project, ProviderStatus, PublicConfig, RndDocumentUpdate, Tab } from './types';
import ResearchView from './components/ResearchView';
import ChatView from './components/ChatView';
import DocumentsView from './components/DocumentsView';
import SettingsView from './components/SettingsView';

type ToastKind = 'success' | 'error' | 'info';

function Welcome({ onAdd }: { onAdd: () => void }) {
  return (
    <div className="welcome">
      <div className="welcome-card">
        <div className="welcome-logo"><FlaskConical size={26} /></div>
        <h1>Research-grounded R&amp;D for your coding projects</h1>
        <p className="welcome-lead">
          rnd is a workbench for literature-driven engineering: it looks up papers on Semantic Scholar, OpenAlex and arXiv, compounds what it
          learns into a project research library, and lets cloud models turn that evidence into plans, design documents and research papers.
        </p>
        <div className="welcome-steps">
          <div className="welcome-step">
            <span className="step-num">1</span>
            <div>
              <strong>Add a coding project</strong>
              <p>Pick the folder you are doing R&amp;D for. rnd reads its README and docs as context — it never edits code or runs commands.</p>
            </div>
          </div>
          <div className="welcome-step">
            <span className="step-num">2</span>
            <div>
              <strong>Search and build the library</strong>
              <p>Search papers in the GUI, or let coding agents use the same tools through <span className="mono">rnd mcp</span>. Saved papers and notes become the project's research memory.</p>
            </div>
          </div>
          <div className="welcome-step">
            <span className="step-num">3</span>
            <div>
              <strong>Ask the analyst for deliverables</strong>
              <p>With an OpenCode Go, OpenRouter or MiMo Token Plan key, the analyst writes design docs, plans, reviews and papers in the Documents tab.</p>
            </div>
          </div>
        </div>
        <button className="btn btn-primary btn-lg" onClick={onAdd}>
          <Plus size={17} /> Add your first project
        </button>
        <div className="welcome-cli">
          <span className="faint">For coding agents in a harness:</span> <span className="mono">opencode mcp add rnd -- rnd mcp</span>
        </div>
      </div>
    </div>
  );
}

export default function App() {
  const [config, setConfig] = useState<PublicConfig | null>(null);
  const [providers, setProviders] = useState<ProviderStatus[]>([]);
  const [models, setModels] = useState<ModelInfo[]>([]);
  const [modelsLoading, setModelsLoading] = useState(true);
  const [projects, setProjects] = useState<Project[]>([]);
  const [projectId, setProjectId] = useState<string>(() => localStorage.getItem('rnd.project') || '');
  const [tab, setTab] = useState<Tab>(() => {
    const t = localStorage.getItem('rnd.tab');
    return t === 'analyst' || t === 'documents' || t === 'research' ? t : 'research';
  });
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [bootError, setBootError] = useState('');
  const [signedOut, setSignedOut] = useState(false);
  const [toast, setToast] = useState<{ text: string; kind: ToastKind } | null>(null);
  const [docVersion, setDocVersion] = useState(0);
  const [addOpen, setAddOpen] = useState(false);
  const [newPath, setNewPath] = useState('');
  const [newName, setNewName] = useState('');
  const [adding, setAdding] = useState(false);
  const [addError, setAddError] = useState('');
  const pathInputRef = useRef<HTMLInputElement | null>(null);
  const toastTimer = useRef<number | null>(null);

  const showToast = useCallback((text: string, kind: ToastKind = 'info') => {
    setToast({ text, kind });
    if (toastTimer.current) window.clearTimeout(toastTimer.current);
    toastTimer.current = window.setTimeout(() => setToast(null), 4500);
  }, []);

  const refreshModels = useCallback(async () => {
    setModelsLoading(true);
    try {
      const res = await api<{ models: ModelInfo[] | null }>('/api/models');
      setModels(res.models || []);
    } catch {
      setModels([]);
    } finally {
      setModelsLoading(false);
    }
  }, []);

  const refreshProviders = useCallback(async () => {
    try {
      const res = await api<{ providers: ProviderStatus[] | null }>('/api/providers');
      setProviders(res.providers || []);
    } catch {
      /* ignore */
    }
  }, []);

  const loadAll = useCallback(async () => {
    try {
      const [cfg, prov, projs] = await Promise.all([
        api<PublicConfig>('/api/config'),
        api<{ providers: ProviderStatus[] | null }>('/api/providers'),
        api<{ projects: Project[] | null }>('/api/projects'),
      ]);
      setConfig(cfg);
      setProviders(prov.providers || []);
      const list = projs.projects || [];
      setProjects(list);
      setProjectId((prev) => (prev && list.some((p) => p.id === prev) ? prev : list[0]?.id || ''));
      setBootError('');
      setSignedOut(false);
      void refreshModels();
    } catch (err) {
      setSignedOut(err instanceof ApiError && err.status === 401);
      setBootError(errorMessage(err));
    }
  }, [refreshModels]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  useEffect(() => {
    if (projectId) localStorage.setItem('rnd.project', projectId);
  }, [projectId]);

  useEffect(() => {
    localStorage.setItem('rnd.tab', tab);
  }, [tab]);

  useEffect(
    () =>
      onRndEvent((ev) => {
        if (ev.type === 'document.updated') {
          const doc = ev.data?.document as RndDocumentUpdate | undefined;
          setDocVersion((v) => v + 1);
          if (doc) {
            showToast(`${doc.updated ? 'Updated' : 'Created'} document “${doc.title}” — open Documents to read or export it`, 'success');
          }
        }
      }),
    [showToast],
  );

  const project = useMemo(() => projects.find((p) => p.id === projectId) || null, [projects, projectId]);

  const openAddProject = useCallback(() => {
    setAddOpen(true);
    setAddError('');
    window.setTimeout(() => pathInputRef.current?.focus(), 50);
  }, []);

  async function addProject(e: React.FormEvent) {
    e.preventDefault();
    const path = newPath.trim();
    if (!path) {
      setAddError('Enter the absolute path of a project folder.');
      return;
    }
    setAdding(true);
    setAddError('');
    try {
      const res = await api<{ project: Project }>('/api/projects', { method: 'POST', body: { path, name: newName.trim() || undefined } });
      const p = res.project;
      setProjects((prev) => [p, ...prev.filter((x) => x.id !== p.id)]);
      setProjectId(p.id);
      setNewPath('');
      setNewName('');
      setAddOpen(false);
      showToast(`Project “${p.name}” added`, 'success');
    } catch (err) {
      setAddError(errorMessage(err));
    } finally {
      setAdding(false);
    }
  }

  async function removeProject(p: Project) {
    if (!confirm(`Remove “${p.name}” from rnd?\n\nThis only removes rnd's library, sessions and documents for the project. Files on disk are not touched.`)) return;
    try {
      await api(`/api/projects/${p.id}`, { method: 'DELETE' });
      setProjects((prev) => {
        const next = prev.filter((x) => x.id !== p.id);
        setProjectId((cur) => (cur === p.id ? next[0]?.id || '' : cur));
        return next;
      });
      showToast('Project removed from rnd', 'info');
    } catch (err) {
      showToast(errorMessage(err), 'error');
    }
  }

  if (signedOut) {
    return (
      <div className="boot-screen">
        <div className="boot-card">
          <KeyRound size={26} />
          <h2>Open rnd from its link</h2>
          <p>
            This browser is not signed in to the running rnd. Open the link that rnd printed in its terminal.
            Each link works once, and a new one is printed after it is used.
          </p>
        </div>
      </div>
    );
  }

  if (bootError) {
    return (
      <div className="boot-screen">
        <div className="boot-card">
          <AlertTriangle size={26} />
          <h2>Could not reach the rnd server</h2>
          <p>{bootError}</p>
          <button className="btn btn-primary" onClick={() => void loadAll()}>Retry</button>
        </div>
      </div>
    );
  }

  if (!config) {
    return (
      <div className="boot-screen">
        <div className="boot-loading"><Loader2 size={22} className="spin" /> Loading rnd…</div>
      </div>
    );
  }

  const realProviders = providers.filter((p) => p.id !== 'mock');
  const configuredCount = realProviders.filter((p) => p.configured).length;
  const anyProviderReady = providers.some((p) => p.configured);

  return (
    <div className="app">
      <aside className="sidebar">
        <div className="brand">
          <div className="brand-mark"><FlaskConical size={19} /></div>
          <div>
            <div className="brand-name">rnd</div>
            <div className="brand-sub">R&amp;D workbench</div>
          </div>
        </div>

        <div className="side-section-head">
          <span>Projects</span>
          <button className="icon-btn" title="Add project" onClick={() => (addOpen ? setAddOpen(false) : openAddProject())}>
            {addOpen ? <X size={15} /> : <Plus size={16} />}
          </button>
        </div>

        {addOpen ? (
          <form className="add-project" onSubmit={(e) => void addProject(e)}>
            <input
              ref={pathInputRef}
              className="input input-sm"
              value={newPath}
              onChange={(e) => setNewPath(e.target.value)}
              placeholder="/home/you/code/my-project"
              spellCheck={false}
              autoComplete="off"
            />
            <input
              className="input input-sm"
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
              placeholder="Display name (optional)"
              autoComplete="off"
            />
            {addError ? <div className="form-error">{addError}</div> : null}
            <div className="add-project-actions">
              <button type="button" className="btn btn-ghost btn-sm" onClick={() => { setAddOpen(false); setAddError(''); }}>Cancel</button>
              <button type="submit" className="btn btn-primary btn-sm" disabled={adding}>
                {adding ? <Loader2 size={13} className="spin" /> : <Plus size={13} />} Add
              </button>
            </div>
          </form>
        ) : null}

        <div className="project-list">
          {projects.length === 0 && !addOpen ? (
            <div className="side-empty">No projects yet. Add a coding project folder to ground research in it.</div>
          ) : (
            projects.map((p) => (
              <div
                key={p.id}
                className={`project-item ${p.id === projectId ? 'active' : ''}`}
                role="button"
                tabIndex={0}
                onClick={() => setProjectId(p.id)}
                onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setProjectId(p.id); } }}
                title={p.path}
              >
                <Folder size={15} className="project-icon" />
                <div className="project-text">
                  <div className="project-name">{p.name}</div>
                  <div className="project-path">{p.path}</div>
                </div>
                <button
                  className="icon-btn project-del"
                  title="Remove project"
                  onClick={(e) => { e.stopPropagation(); void removeProject(p); }}
                >
                  <Trash2 size={14} />
                </button>
              </div>
            ))
          )}
        </div>

        <div className="sidebar-footer">
          <button className="settings-btn" onClick={() => setSettingsOpen(true)}>
            <SettingsIcon size={15} />
            <span className="grow">Settings</span>
            <span className={`provider-pill ${configuredCount > 0 ? 'ok' : 'warn'}`}>
              <span className={`dot ${configuredCount > 0 ? 'dot-ok' : 'dot-warn'}`} />
              {configuredCount > 0 ? `${configuredCount}/${realProviders.length} providers` : 'no providers'}
            </span>
          </button>
        </div>
      </aside>

      <main className="main">
        <header className="topbar">
          {project ? (
            <div className="topbar-project">
              <div className="topbar-title">{project.name}</div>
              <div className="topbar-path" title={project.path}>{project.path}</div>
            </div>
          ) : (
            <div className="topbar-title">Welcome</div>
          )}
          {project ? (
            <nav className="tabs">
              <button className={`tab ${tab === 'research' ? 'active' : ''}`} onClick={() => setTab('research')}>
                <BookOpen size={15} /> Research
              </button>
              <button className={`tab ${tab === 'analyst' ? 'active' : ''}`} onClick={() => setTab('analyst')}>
                <MessagesSquare size={15} /> Analyst
              </button>
              <button className={`tab ${tab === 'documents' ? 'active' : ''}`} onClick={() => setTab('documents')}>
                <FileText size={15} /> Documents
              </button>
            </nav>
          ) : <div />}
          <div className="topbar-right">
            {!anyProviderReady ? (
              <button className="pill pill-warn" onClick={() => setSettingsOpen(true)} title="Open Settings">
                <AlertTriangle size={13} /> No cloud provider configured
              </button>
            ) : configuredCount === 0 ? (
              <button className="pill pill-info" onClick={() => setSettingsOpen(true)} title="Open Settings">
                Offline mock mode
              </button>
            ) : null}
          </div>
        </header>

        {!project ? (
          <Welcome onAdd={openAddProject} />
        ) : (
          <div className="content">
            <div className="tab-pane" style={{ display: tab === 'research' ? 'flex' : 'none' }}>
              <ResearchView key={`research-${project.id}`} project={project} onToast={showToast} />
            </div>
            <div className="tab-pane" style={{ display: tab === 'analyst' ? 'flex' : 'none' }}>
              <ChatView
                key={`analyst-${project.id}`}
                project={project}
                models={models}
                modelsLoading={modelsLoading}
                config={config}
                providers={providers}
                onOpenSettings={() => setSettingsOpen(true)}
                onToast={showToast}
              />
            </div>
            <div className="tab-pane" style={{ display: tab === 'documents' ? 'flex' : 'none' }}>
              <DocumentsView key={`documents-${project.id}`} project={project} version={docVersion} onToast={showToast} />
            </div>
          </div>
        )}

        {settingsOpen ? (
          <SettingsView
            config={config}
            models={models}
            onClose={() => setSettingsOpen(false)}
            onSaved={async (cfg) => {
              setConfig(cfg);
              await Promise.all([refreshProviders(), refreshModels()]);
              showToast('Settings saved', 'success');
            }}
          />
        ) : null}

        {toast ? (
          <div className={`toast toast-${toast.kind}`}>
            {toast.kind === 'success' ? <Check size={15} /> : toast.kind === 'error' ? <AlertTriangle size={15} /> : <Feather size={15} />}
            <span>{toast.text}</span>
            <button className="icon-btn" onClick={() => setToast(null)} title="Dismiss"><X size={13} /></button>
          </div>
        ) : null}
      </main>
    </div>
  );
}
