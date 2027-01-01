import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  Check,
  ChevronDown,
  ChevronRight,
  Feather,
  FlaskConical,
  Loader2,
  Plus,
  Send,
  Sparkles,
  Square,
  Trash2,
  X,
} from 'lucide-react';
import { api, errorMessage } from '../api';
import { onRndEvent } from '../events';
import type { Message, ModelInfo, Project, ProviderStatus, PublicConfig, Session, ToolCall } from '../types';
import Markdown from './Markdown';
import { fmtContext, fmtNum, providerLabel, shortModel, timeAgo, toolResultStatus } from '../utils';

interface Props {
  project: Project;
  models: ModelInfo[];
  modelsLoading: boolean;
  config: PublicConfig;
  providers: ProviderStatus[];
  onOpenSettings: () => void;
  onToast: (text: string, kind?: 'success' | 'error' | 'info') => void;
}

interface LiveTool {
  status: 'running' | 'done' | 'error';
  output?: string;
  summary?: string;
}

const SUGGESTIONS = [
  'Survey the state of the art relevant to this project and identify the most promising open gaps.',
  'Propose a novel approach for this project that has not been tried in the literature, with trade-offs and an evaluation plan.',
  'Draft an engineering design document for the next major feature, grounded in papers from the library.',
  'Write a literature review on the core algorithmic challenge of this project.',
];

function summarizeCall(name: string, args: any): string {
  if (!args || typeof args !== 'object') return name;
  const s = (k: string) => (args[k] !== undefined && args[k] !== null ? String(args[k]).slice(0, 90) : '');
  switch (name) {
    case 'research_search':
      return `Search literature: ${s('query')}`;
    case 'research_paper':
      return `Read paper ${s('paper_id')}`;
    case 'research_citations':
      return `Citations of ${s('paper_id')}`;
    case 'research_references':
      return `References of ${s('paper_id')}`;
    case 'research_recommend':
      return `Related work for ${s('paper_id')}`;
    case 'research_fulltext':
      return args.query ? `Full text ${s('paper_id')} — “${s('query')}”` : `Full text of ${s('paper_id')}`;
    case 'library_save':
      return `Save to library ${s('paper_id')}${args.status ? ` (${s('status')})` : ''}`;
    case 'library_note':
      return `Note on ${s('paper_id')}`;
    case 'library_list':
      return args.status ? `Library (${s('status')})` : 'List library';
    case 'project_files':
      return `List project files${args.glob ? ` (${s('glob')})` : ''}`;
    case 'project_read':
      return `Read project file ${s('path')}`;
    case 'project_search':
      return `Search project: ${s('pattern')}`;
    case 'write_document':
      return args.document_id ? `Update document ${s('title') || ''}`.trim() : `Write document: ${s('title')}`;
    case 'read_document':
      return `Read document ${s('document_id')}`;
    case 'check_citations':
      return 'Check citations';
    case 'list_documents':
      return 'List documents';
    default:
      return name;
  }
}

function prettyArgs(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw || '{}'), null, 2);
  } catch {
    return raw || '{}';
  }
}

function ToolCard({ call, result, live }: { call: ToolCall; result?: Message; live?: LiveTool }) {
  const [open, setOpen] = useState(false);
  const status: 'running' | 'done' | 'error' = live?.status || (result ? toolResultStatus(result.content || '') : 'running');
  let args: any = null;
  try {
    args = JSON.parse(call.arguments || '{}');
  } catch {
    args = null;
  }
  const summary = live?.summary || summarizeCall(call.name, args);
  const output = live?.output || result?.content || '';
  return (
    <div className={`tool-card tool-${status}`}>
      <button className="tool-head" onClick={() => setOpen((v) => !v)}>
        <span className="tool-status">
          {status === 'running' ? <Loader2 size={14} className="spin" /> : status === 'error' ? <AlertTriangle size={14} /> : <Check size={14} />}
        </span>
        <span className="tool-summary">{summary}</span>
        <span className="tool-name mono">{call.name}</span>
        {open ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
      </button>
      {open ? (
        <div className="tool-body">
          <div className="tool-label">Arguments</div>
          <pre>{prettyArgs(call.arguments)}</pre>
          {output ? (
            <>
              <div className="tool-label">Output</div>
              <pre>{output.length > 9000 ? `${output.slice(0, 9000)}\n… (truncated in view)` : output}</pre>
            </>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}

function ReasoningBlock({ text, live = false }: { text: string; live?: boolean }) {
  return (
    <details className="reasoning" open={live ? true : undefined}>
      <summary>
        <Sparkles size={12} /> {live ? 'Thinking…' : 'Reasoning'}
      </summary>
      <div className="reasoning-text">{text}</div>
    </details>
  );
}

function EmptyState({ hasModels, onOpenSettings, onPick, hasActive }: { hasModels: boolean; onOpenSettings: () => void; onPick: (text: string) => void; hasActive: boolean }) {
  return (
    <div className="chat-empty">
      <div className="chat-empty-icon"><Sparkles size={24} /></div>
      <h2>{hasActive ? 'Ask your first question' : 'Start a research session'}</h2>
      <p>
        The analyst searches Semantic Scholar, OpenAlex and arXiv, reads open-access full text, grows this project's research library, and
        writes plans, engineering design docs, literature reviews and research papers. It never edits code.
      </p>
      <div className="chat-feature-grid">
        <div className="feature-card">
          <FlaskConical size={16} />
          <div>
            <strong>Literature-grounded</strong>
            <span>Search, citations, references, recommendations and full text</span>
          </div>
        </div>
        <div className="feature-card">
          <Sparkles size={16} />
          <div>
            <strong>Compounding memory</strong>
            <span>Papers and notes persist in the project library for every session</span>
          </div>
        </div>
        <div className="feature-card">
          <Feather size={16} />
          <div>
            <strong>Deliverables</strong>
            <span>Research papers, design docs, plans and memos in Documents</span>
          </div>
        </div>
      </div>
      {!hasModels ? (
        <div className="notice notice-warn settings-callout">
          <AlertTriangle size={15} />
          <div>
            No cloud provider is configured yet. Add an OpenCode Go, OpenRouter or MiMo Token Plan API key to let the analyst work.
            <div className="callout-actions">
              <button className="btn btn-primary btn-sm" onClick={onOpenSettings}>Open Settings</button>
            </div>
          </div>
        </div>
      ) : (
        <div className="suggestions">
          {SUGGESTIONS.map((s) => (
            <button key={s} className="suggestion" onClick={() => onPick(s)}>
              {s}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

export default function ChatView({ project, models, modelsLoading, config, providers, onOpenSettings, onToast }: Props) {
  const [sessions, setSessions] = useState<Session[]>([]);
  const [activeId, setActiveId] = useState('');
  const [active, setActive] = useState<{ session: Session; messages: Message[] } | null>(null);
  const [loadingSessions, setLoadingSessions] = useState(true);
  const [loadingActive, setLoadingActive] = useState(false);
  const [running, setRunning] = useState(false);
  const [stopping, setStopping] = useState(false);
  const [stream, setStream] = useState({ content: '', reasoning: '' });
  const [toolLive, setToolLive] = useState<Record<string, LiveTool>>({});
  const [input, setInput] = useState('');
  const [sending, setSending] = useState(false);
  const [errorBanner, setErrorBanner] = useState('');
  const [pendingModel, setPendingModel] = useState('');

  const activeIdRef = useRef('');
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const endRef = useRef<HTMLDivElement | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const runningRef = useRef(false);
  runningRef.current = running;

  const modelRefs = useMemo(() => new Set(models.map((m) => m.ref)), [models]);

  const modelsByProvider = useMemo(() => {
    const groups: { provider: string; models: ModelInfo[] }[] = [];
    const index = new Map<string, number>();
    for (const m of models) {
      let i = index.get(m.provider);
      if (i === undefined) {
        i = groups.length;
        index.set(m.provider, i);
        groups.push({ provider: m.provider, models: [] });
      }
      groups[i].models.push(m);
    }
    return groups;
  }, [models]);

  const defaultModel = useMemo(() => {
    for (const c of [project.default_model, config.default_model]) {
      if (c && modelRefs.has(c)) return c;
    }
    return models[0]?.ref || '';
  }, [project.default_model, config.default_model, models, modelRefs]);

  useEffect(() => {
    setPendingModel((prev) => (prev && modelRefs.has(prev) ? prev : defaultModel));
  }, [defaultModel, modelRefs]);

  const selectSession = useCallback(
    (id: string, opts?: { skipFetch?: boolean; session?: Session }) => {
      activeIdRef.current = id;
      setActiveId(id);
      setStream({ content: '', reasoning: '' });
      setToolLive({});
      setErrorBanner('');
      setStopping(false);
      if (id) localStorage.setItem(`rnd.session.${project.id}`, id);
      if (!id) {
        setActive(null);
        setRunning(false);
        return;
      }
      if (opts?.skipFetch && opts.session) {
        setActive({ session: opts.session, messages: [] });
        setRunning(false);
        setLoadingActive(false);
        return;
      }
      setLoadingActive(true);
      void (async () => {
        try {
          const res = await api<{ session: Session; messages: Message[] | null }>(`/api/sessions/${id}`);
          if (activeIdRef.current !== id) return;
          setActive({ session: res.session, messages: res.messages || [] });
          setRunning(!!res.session.running);
        } catch (err) {
          if (activeIdRef.current === id) {
            setErrorBanner(errorMessage(err));
            setActive(null);
          }
        } finally {
          if (activeIdRef.current === id) setLoadingActive(false);
        }
      })();
    },
    [project.id],
  );

  // Load sessions for this project.
  useEffect(() => {
    let cancelled = false;
    activeIdRef.current = '';
    setActiveId('');
    setActive(null);
    setSessions([]);
    setRunning(false);
    setStream({ content: '', reasoning: '' });
    setToolLive({});
    setErrorBanner('');
    setInput('');
    setLoadingSessions(true);
    void (async () => {
      try {
        const res = await api<{ sessions: Session[] | null }>(`/api/projects/${project.id}/sessions`);
        if (cancelled) return;
        const list = res.sessions || [];
        setSessions(list);
        const stored = localStorage.getItem(`rnd.session.${project.id}`) || '';
        const pick = list.find((s) => s.id === stored)?.id || list[0]?.id || '';
        if (pick) selectSession(pick);
      } catch (err) {
        if (!cancelled) setErrorBanner(errorMessage(err));
      } finally {
        if (!cancelled) setLoadingSessions(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [project.id, selectSession]);

  // Global SSE subscription (single shared connection, filtered by active session).
  useEffect(() => {
    return onRndEvent((ev) => {
      const sid = ev.session_id || '';
      const isActive = !!sid && sid === activeIdRef.current;
      switch (ev.type) {
        case 'hello': {
          // Sent on every (re)connect: catch up on anything missed while offline.
          const id = activeIdRef.current;
          if (!id) break;
          void api<{ session: Session; messages: Message[] | null }>(`/api/sessions/${id}`)
            .then((res) => {
              if (activeIdRef.current !== id) return;
              const fetched = res.messages || [];
              const known = new Set(fetched.map((m) => m.id));
              setActive((prev) => ({
                session: res.session,
                messages: [...fetched, ...(prev?.session.id === id ? prev.messages.filter((m) => !known.has(m.id)) : [])],
              }));
              setRunning(!!res.session.running);
              setStream({ content: '', reasoning: '' });
              if (!res.session.running) setStopping(false);
            })
            .catch(() => {
              /* the next reconnect retries */
            });
          break;
        }
        case 'text.delta':
          if (isActive) {
            const d = String(ev.data?.delta || '');
            setStream((s) => ({ ...s, content: s.content + d }));
          }
          break;
        case 'reasoning.delta':
          if (isActive) {
            const d = String(ev.data?.delta || '');
            setStream((s) => ({ ...s, reasoning: s.reasoning + d }));
          }
          break;
        case 'message': {
          if (!isActive) break;
          const msg = ev.data?.message as Message | undefined;
          if (!msg) break;
          setActive((prev) => {
            if (!prev || prev.session.id !== sid) return prev;
            if (prev.messages.some((m) => m.id === msg.id)) return prev;
            return { ...prev, messages: [...prev.messages, msg] };
          });
          if (msg.role === 'assistant') {
            setStream({ content: '', reasoning: '' });
          } else if (msg.role === 'tool' && msg.tool_call_id) {
            const cid = msg.tool_call_id;
            setToolLive((prev) => {
              const cur = prev[cid];
              return {
                ...prev,
                [cid]: {
                  status: cur?.status || toolResultStatus(msg.content || ''),
                  output: msg.content || '',
                  summary: cur?.summary,
                },
              };
            });
          }
          break;
        }
        case 'tool.started':
          if (isActive) {
            const cid = String(ev.data?.call_id || '');
            const summary = String(ev.data?.summary || ev.data?.name || 'tool');
            setToolLive((prev) => ({ ...prev, [cid]: { status: 'running', summary } }));
          }
          break;
        case 'tool.finished':
          if (isActive) {
            const cid = String(ev.data?.call_id || '');
            const ok = ev.data?.ok !== false;
            const output = String(ev.data?.output || '');
            setToolLive((prev) => ({
              ...prev,
              [cid]: { status: ok ? 'done' : 'error', output, summary: prev[cid]?.summary },
            }));
          }
          break;
        case 'session.status':
          if (isActive) {
            const st = String(ev.data?.status || '');
            if (st === 'running') {
              setRunning(true);
              setErrorBanner('');
            } else if (st === 'idle') {
              setRunning(false);
              setStopping(false);
              setStream({ content: '', reasoning: '' });
            } else if (st === 'error') {
              setRunning(false);
              setStopping(false);
              setStream({ content: '', reasoning: '' });
              setErrorBanner(String(ev.data?.error || 'The request failed.'));
            }
          }
          break;
        case 'session.updated': {
          const s = ev.data?.session as Session | undefined;
          if (s && s.project_id === project.id) {
            setSessions((prev) => {
              const exists = prev.some((x) => x.id === s.id);
              const next = exists ? prev.map((x) => (x.id === s.id ? { ...x, ...s } : x)) : [s, ...prev];
              return next.sort((a, b) => (a.updated_at < b.updated_at ? 1 : -1));
            });
            if (s.id === activeIdRef.current) {
              setActive((prev) => (prev && prev.session.id === s.id ? { ...prev, session: { ...prev.session, ...s, running: undefined } } : prev));
            }
          }
          break;
        }
        case 'session.compaction':
          if (isActive) {
            if (ev.data?.error) {
              onToast(`Context compaction failed: ${String(ev.data.error)}`, 'error');
            }
          }
          break;
        default:
          break;
      }
    });
  }, [project.id, onToast]);

  // Auto-scroll to the latest content.
  useEffect(() => {
    endRef.current?.scrollIntoView({ block: 'end' });
  }, [active?.messages.length, stream.content, stream.reasoning, running, toolLive]);

  // Auto-grow the textarea.
  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = 'auto';
    // The view stays mounted while its tab is hidden, where scrollHeight is 0.
    if (el.scrollHeight > 0) el.style.height = `${Math.min(el.scrollHeight, 220)}px`;
  }, [input]);

  async function newSession(): Promise<Session | null> {
    if (models.length === 0) {
      setErrorBanner('No cloud provider is configured yet. Open Settings and add an API key first.');
      return null;
    }
    const modelRef = pendingModel && modelRefs.has(pendingModel) ? pendingModel : defaultModel;
    if (!modelRef) {
      setErrorBanner('No model available. Configure a provider in Settings.');
      return null;
    }
    try {
      const res = await api<{ session: Session }>(`/api/projects/${project.id}/sessions`, { method: 'POST', body: { model: modelRef } });
      const s = res.session;
      setSessions((prev) => [s, ...prev.filter((x) => x.id !== s.id)]);
      selectSession(s.id, { skipFetch: true, session: s });
      setErrorBanner('');
      return s;
    } catch (err) {
      setErrorBanner(errorMessage(err));
      return null;
    }
  }

  async function deleteSession(id: string) {
    if (!confirm('Delete this session and its messages? Documents it created are kept.')) return;
    try {
      await api(`/api/sessions/${id}`, { method: 'DELETE' });
      const remaining = sessions.filter((s) => s.id !== id);
      setSessions(remaining);
      if (activeIdRef.current === id) {
        if (remaining.length > 0) selectSession(remaining[0].id);
        else selectSession('');
      }
    } catch (err) {
      setErrorBanner(errorMessage(err));
    }
  }

  async function changeModel(ref: string) {
    if (!ref || running) return;
    setPendingModel(ref);
    if (!active) return;
    try {
      const res = await api<{ session: Session }>(`/api/sessions/${active.session.id}`, { method: 'PATCH', body: { model: ref } });
      setActive((prev) => (prev ? { ...prev, session: res.session } : prev));
      setSessions((prev) => prev.map((s) => (s.id === res.session.id ? res.session : s)));
    } catch (err) {
      setErrorBanner(errorMessage(err));
    }
  }

  async function send() {
    const text = input.trim();
    if (!text || running || sending) return;
    if (models.length === 0) {
      setErrorBanner('No cloud provider is configured yet. Open Settings and add an API key first.');
      return;
    }
    setErrorBanner('');
    setSending(true);
    try {
      let session = active?.session || null;
      let sid = session?.id || '';
      if (!session || !sid) {
        const created = await newSession();
        if (!created) return;
        session = created;
        sid = created.id;
      }
      if (!session.model) {
        const modelRef = pendingModel || defaultModel;
        if (!modelRef) {
          setErrorBanner('No model selected. Choose a model first.');
          return;
        }
        const res = await api<{ session: Session }>(`/api/sessions/${sid}`, { method: 'PATCH', body: { model: modelRef } });
        session = res.session;
        setActive((prev) => (prev ? { ...prev, session: res.session } : prev));
      }
      setInput('');
      setRunning(true);
      setStopping(false);
      setStream({ content: '', reasoning: '' });
      setToolLive({});
      try {
        await api(`/api/sessions/${sid}/prompt`, { method: 'POST', body: { text } });
      } catch (err) {
        setRunning(false);
        setErrorBanner(errorMessage(err));
      }
    } catch (err) {
      setErrorBanner(errorMessage(err));
    } finally {
      setSending(false);
    }
  }

  async function interrupt() {
    if (!active) return;
    setStopping(true);
    try {
      await api(`/api/sessions/${active.session.id}/interrupt`, { method: 'POST' });
    } catch (err) {
      setStopping(false);
      setErrorBanner(errorMessage(err));
    }
  }

  function pickSuggestion(text: string) {
    setInput(text);
    textareaRef.current?.focus();
  }

  // ----- render helpers -----
  const messages = active?.messages || [];
  const toolResults = useMemo(() => {
    const map = new Map<string, Message>();
    for (const m of messages) {
      if (m.role === 'tool' && m.tool_call_id) map.set(m.tool_call_id, m);
    }
    return map;
  }, [messages]);

  const runningTool = useMemo(() => Object.values(toolLive).find((t) => t.status === 'running'), [toolLive]);
  const hasConversation = messages.some((m) => m.role === 'user' || m.role === 'assistant');
  const selectValue = active ? active.session.model || pendingModel || '' : pendingModel || '';
  const selectOptions = useMemo(() => {
    const groups = modelsByProvider.map((g) => ({ provider: g.provider, models: [...g.models] }));
    if (selectValue && !modelRefs.has(selectValue)) {
      groups.unshift({ provider: 'unavailable', models: [{ ref: selectValue, provider: '', id: selectValue, name: `${selectValue} (not available)` }] });
    }
    return groups;
  }, [modelsByProvider, selectValue, modelRefs]);

  const configuredCount = providers.filter((p) => p.configured).length;

  return (
    <div className="chat-view">
      <aside className="session-rail">
        <div className="rail-head">
          <span>Sessions</span>
          <button className="icon-btn" title="New session" onClick={() => void newSession()} disabled={models.length === 0}>
            <Plus size={16} />
          </button>
        </div>
        <div className="rail-list">
          {loadingSessions ? (
            <div className="rail-state"><Loader2 size={15} className="spin" /></div>
          ) : sessions.length === 0 ? (
            <div className="rail-state small muted">No sessions yet.</div>
          ) : (
            sessions.map((s) => (
              <div
                key={s.id}
                className={`rail-item ${s.id === activeId ? 'active' : ''}`}
                role="button"
                tabIndex={0}
                onClick={() => { if (s.id !== activeIdRef.current) selectSession(s.id); }}
                onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); if (s.id !== activeIdRef.current) selectSession(s.id); } }}
              >
                <div className="rail-title">{s.title || 'Untitled session'}</div>
                <div className="rail-meta">
                  {s.id === activeId && running ? <span className="live-dot" /> : null}
                  <span className="truncate">{shortModel(s.model)}</span>
                  <span>·</span>
                  <span>{timeAgo(s.updated_at)}</span>
                </div>
              </div>
            ))
          )}
        </div>
      </aside>

      <section className="chat-main">
        <div className="chat-head">
          <div className="chat-head-title">
            <span className="chat-head-icon"><Sparkles size={16} /></span>
            <div>
              <div className="chat-title">{active?.session.title || 'New research session'}</div>
              <div className="chat-sub">
                {running ? (runningTool ? `Working: ${runningTool.summary || 'tool'}` : 'Analyst is thinking…') : 'Research & design analyst — writes documents, never code'}
              </div>
            </div>
          </div>
          <div className="chat-head-actions">
            <div className="model-picker" title={selectValue ? `Model: ${selectValue}` : 'Select a model'}>
              <select
                className="select select-sm model-select"
                value={selectValue}
                disabled={running || modelsLoading || models.length === 0}
                onChange={(e) => void changeModel(e.target.value)}
              >
                {!selectValue ? <option value="">{modelsLoading ? 'Loading models…' : 'No model'}</option> : null}
                {selectOptions.map((g) => (
                  <optgroup key={g.provider} label={g.provider === 'unavailable' ? 'Unavailable' : providerLabel(g.provider)}>
                    {g.models.map((m) => (
                      <option key={m.ref} value={m.ref}>
                        {m.name || m.id}{m.context_length ? ` · ${fmtContext(m.context_length)}` : ''}
                      </option>
                    ))}
                  </optgroup>
                ))}
              </select>
            </div>
            <button className="btn btn-ghost btn-sm new-session-btn" title="New session" onClick={() => void newSession()} disabled={models.length === 0 || running}>
              <Plus size={15} /> <span className="new-session-label">New</span>
            </button>
            {active ? (
              <button className="icon-btn" title="Delete session" disabled={running} onClick={() => void deleteSession(active.session.id)}>
                <Trash2 size={15} />
              </button>
            ) : null}
          </div>
        </div>

        <div className="chat-scroll" ref={scrollRef}>
          {loadingActive ? (
            <div className="list-state"><Loader2 size={20} className="spin" /><div>Loading session…</div></div>
          ) : !active && !running ? (
            <EmptyState hasModels={models.length > 0} onOpenSettings={onOpenSettings} onPick={pickSuggestion} hasActive={false} />
          ) : (
            <div className="messages">
              {!hasConversation && !running && !loadingActive ? (
                <EmptyState hasModels={models.length > 0} onOpenSettings={onOpenSettings} onPick={pickSuggestion} hasActive />
              ) : null}
              {messages.map((m) => {
                if (m.role === 'tool') return null;
                if (m.role === 'user') {
                  return (
                    <div key={m.id} className="msg user-msg">
                      <div className="msg-body user-bubble">{m.content}</div>
                    </div>
                  );
                }
                if (m.role !== 'assistant') return null;
                const calls = m.tool_calls || [];
                const hasText = !!(m.content && m.content.trim());
                if (!hasText && calls.length === 0 && !m.reasoning) return null;
                return (
                  <div key={m.id} className="msg assistant-msg">
                    <div className="msg-avatar"><Sparkles size={15} /></div>
                    <div className="msg-body">
                      {m.reasoning ? <ReasoningBlock text={m.reasoning} /> : null}
                      {hasText ? <Markdown text={m.content || ''} /> : null}
                      {calls.map((tc) => (
                        <ToolCard key={tc.id} call={tc} result={toolResults.get(tc.id)} live={toolLive[tc.id]} />
                      ))}
                      {m.usage && m.usage.total_tokens > 0 ? (
                        <div className="msg-usage">
                          {fmtNum(m.usage.total_tokens)} tokens{m.usage.cost ? ` · $${m.usage.cost.toFixed(4)}` : ''}
                        </div>
                      ) : null}
                    </div>
                  </div>
                );
              })}

              {running || stream.content || stream.reasoning ? (
                <div className="msg assistant-msg">
                  <div className="msg-avatar live"><Sparkles size={15} /></div>
                  <div className="msg-body">
                    {stream.reasoning ? <ReasoningBlock text={stream.reasoning} live /> : null}
                    {stream.content ? <Markdown text={stream.content} /> : null}
                    {running && !stream.content ? (
                      <div className="thinking-row">
                        <Loader2 size={14} className="spin" />
                        {runningTool ? runningTool.summary || 'Running tool…' : 'Reviewing the literature and planning the next step…'}
                      </div>
                    ) : null}
                    {running && stream.content ? <span className="stream-caret" /> : null}
                  </div>
                </div>
              ) : null}
              <div ref={endRef} />
            </div>
          )}
        </div>

        <div className="composer-wrap">
          {errorBanner ? (
            <div className="notice notice-error composer-notice">
              <AlertTriangle size={15} />
              <div className="grow">{errorBanner}</div>
              <button className="icon-btn" onClick={() => setErrorBanner('')} title="Dismiss"><X size={14} /></button>
            </div>
          ) : null}
          {models.length === 0 && !modelsLoading ? (
            <div className="notice notice-warn composer-notice">
              <AlertTriangle size={15} />
              <div className="grow">
                No cloud provider configured yet. Add an OpenCode Go, OpenRouter or MiMo Token Plan API key in Settings.
              </div>
              <button className="btn btn-primary btn-sm" onClick={onOpenSettings}>Open Settings</button>
            </div>
          ) : null}
          <div className="composer">
            <textarea
              ref={textareaRef}
              className="composer-input"
              rows={1}
              value={input}
              onChange={(e) => setInput(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                  e.preventDefault();
                  void send();
                }
              }}
              placeholder={running ? 'The analyst is working…' : 'Ask the analyst to investigate, compare approaches, or draft a plan, design doc or paper…'}
              disabled={running || loadingActive}
            />
            <div className="composer-actions">
              {running ? (
                <button className="btn btn-danger" onClick={() => void interrupt()} disabled={stopping}>
                  {stopping ? <Loader2 size={15} className="spin" /> : <Square size={14} />} {stopping ? 'Stopping…' : 'Stop'}
                </button>
              ) : (
                <button className="btn btn-primary" onClick={() => void send()} disabled={!input.trim() || sending || loadingActive || loadingSessions}>
                  {sending ? <Loader2 size={15} className="spin" /> : <Send size={15} />} Send
                </button>
              )}
            </div>
          </div>
          <div className="composer-hint">
            <span>Enter to send · Shift+Enter for a new line</span>
            <span>
              {configuredCount > 0 ? `${configuredCount} provider${configuredCount === 1 ? '' : 's'} ready` : 'No providers ready'}
              {active?.session.model ? ` · ${active.session.model}` : ''}
            </span>
          </div>
        </div>
      </section>
    </div>
  );
}


