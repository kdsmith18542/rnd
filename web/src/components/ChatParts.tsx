import { useState } from 'react';
import { AlertTriangle, Check, ChevronDown, ChevronRight, Feather, FlaskConical, Loader2, Plus, Sparkles } from 'lucide-react';
import type { Message, Session, ToolCall } from '../types';
import { shortModel, timeAgo, toolResultStatus } from '../utils';

export interface LiveTool {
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

export function SessionRail({ sessions, activeId, running, loadingSessions, onSelect, onNew, newDisabled }: {
  sessions: Session[];
  activeId: string;
  running: boolean;
  loadingSessions: boolean;
  onSelect: (id: string) => void;
  onNew: () => void;
  newDisabled: boolean;
}) {
  return (
    <aside className="session-rail">
      <div className="rail-head">
        <span>Sessions</span>
        <button className="icon-btn" title="New session" onClick={onNew} disabled={newDisabled}>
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
              onClick={() => { if (s.id !== activeId) onSelect(s.id); }}
              onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); if (s.id !== activeId) onSelect(s.id); } }}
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
  );
}

export function ToolCard({ call, result, live }: { call: ToolCall; result?: Message; live?: LiveTool }) {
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

export function ReasoningBlock({ text, live = false }: { text: string; live?: boolean }) {
  return (
    <details className="reasoning" open={live ? true : undefined}>
      <summary>
        <Sparkles size={12} /> {live ? 'Thinking…' : 'Reasoning'}
      </summary>
      <div className="reasoning-text">{text}</div>
    </details>
  );
}

export function EmptyState({ hasModels, onOpenSettings, onPick, hasActive }: { hasModels: boolean; onOpenSettings: () => void; onPick: (text: string) => void; hasActive: boolean }) {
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

