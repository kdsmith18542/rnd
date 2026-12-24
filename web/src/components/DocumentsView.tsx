import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  Check,
  Copy,
  Download,
  Feather,
  FileText,
  FolderDown,
  Loader2,
  RefreshCw,
  Search,
  Trash2,
} from 'lucide-react';
import { api, apiURL, errorMessage } from '../api';
import type { DocumentFull, DocumentSummary, Project } from '../types';
import Markdown from './Markdown';
import { KIND_LABEL, fmtBytes, timeAgo } from '../utils';

interface Props {
  project: Project;
  version: number;
  onToast: (text: string, kind?: 'success' | 'error' | 'info') => void;
}

const KINDS = ['all', 'research_paper', 'design_doc', 'plan', 'literature_review', 'memo'];

export default function DocumentsView({ project, version, onToast }: Props) {
  const [docs, setDocs] = useState<DocumentSummary[]>([]);
  const [loading, setLoading] = useState(true);
  const [err, setErr] = useState('');
  const [filter, setFilter] = useState('');
  const [kind, setKind] = useState('all');
  const [selectedId, setSelectedId] = useState('');
  const [doc, setDoc] = useState<DocumentFull | null>(null);
  const [docLoading, setDocLoading] = useState(false);
  const [docErr, setDocErr] = useState('');
  const [exporting, setExporting] = useState(false);
  const [exportedPath, setExportedPath] = useState('');
  const [copied, setCopied] = useState(false);
  const selectedRef = useRef('');

  const loadDocs = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api<{ documents: DocumentSummary[] | null }>(`/api/projects/${project.id}/documents`);
      const list = res.documents || [];
      setDocs(list);
      setErr('');
      setSelectedId((prev) => {
        const next = list.some((d) => d.id === prev) ? prev : list[0]?.id || '';
        selectedRef.current = next;
        return next;
      });
    } catch (e) {
      setErr(errorMessage(e));
    } finally {
      setLoading(false);
    }
  }, [project.id]);

  useEffect(() => {
    setSelectedId('');
    setDoc(null);
    setExportedPath('');
    void loadDocs();
  }, [project.id, version, loadDocs]);

  useEffect(() => {
    selectedRef.current = selectedId;
    setExportedPath('');
    setCopied(false);
    if (!selectedId) {
      setDoc(null);
      setDocErr('');
      return;
    }
    let cancelled = false;
    setDocLoading(true);
    setDocErr('');
    void (async () => {
      try {
        const res = await api<{ document: DocumentFull }>(`/api/documents/${selectedId}`);
        if (!cancelled) setDoc(res.document);
      } catch (e) {
        if (!cancelled) {
          setDoc(null);
          setDocErr(errorMessage(e));
        }
      } finally {
        if (!cancelled) setDocLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [selectedId]);

  async function exportDoc() {
    if (!doc) return;
    setExporting(true);
    try {
      const res = await api<{ path: string; bytes: number }>(`/api/documents/${doc.id}/export`, { method: 'POST' });
      setExportedPath(res.path);
      onToast(`Exported to ${res.path}`, 'success');
    } catch (e) {
      onToast(errorMessage(e), 'error');
    } finally {
      setExporting(false);
    }
  }

  async function copyMarkdown() {
    if (!doc) return;
    try {
      await navigator.clipboard.writeText(doc.content);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    } catch {
      onToast('Could not copy to clipboard', 'error');
    }
  }

  async function deleteDoc(d: DocumentFull | DocumentSummary) {
    if (!confirm(`Delete “${d.title}”? This does not affect files already exported to the project folder.`)) return;
    try {
      await api(`/api/documents/${d.id}`, { method: 'DELETE' });
      setDocs((prev) => {
        const next = prev.filter((x) => x.id !== d.id);
        setSelectedId((cur) => (cur === d.id ? next[0]?.id || '' : cur));
        return next;
      });
      onToast('Document deleted', 'info');
    } catch (e) {
      onToast(errorMessage(e), 'error');
    }
  }

  const filtered = useMemo(() => {
    const f = filter.trim().toLowerCase();
    return docs.filter((d) => {
      if (kind !== 'all' && d.kind !== kind) return false;
      if (!f) return true;
      return `${d.title} ${d.filename} ${KIND_LABEL[d.kind] || d.kind}`.toLowerCase().includes(f);
    });
  }, [docs, filter, kind]);

  const kindCounts = useMemo(() => {
    const m: Record<string, number> = { all: docs.length };
    for (const d of docs) m[d.kind] = (m[d.kind] || 0) + 1;
    return m;
  }, [docs]);

  return (
    <div className="docs-view">
      <aside className="docs-list-col">
        <div className="docs-list-head">
          <div className="docs-list-title">
            <FileText size={15} /> Deliverables {docs.length > 0 ? <span className="count-badge">{docs.length}</span> : null}
          </div>
          <button className="icon-btn" title="Refresh" onClick={() => void loadDocs()} disabled={loading}>
            {loading ? <Loader2 size={15} className="spin" /> : <RefreshCw size={15} />}
          </button>
        </div>
        <div className="docs-filter">
          <div className="search-input-wrap">
            <Search size={14} className="search-icon" />
            <input className="input input-sm search-input" value={filter} onChange={(e) => setFilter(e.target.value)} placeholder="Filter documents…" />
          </div>
          <div className="kind-chips">
            {KINDS.filter((k) => k === 'all' || kindCounts[k]).map((k) => (
              <button key={k} className={`kind-chip ${kind === k ? 'on' : ''}`} onClick={() => setKind(k)}>
                {k === 'all' ? 'All' : KIND_LABEL[k]}
                {kindCounts[k] ? <span className="chip-count">{kindCounts[k]}</span> : null}
              </button>
            ))}
          </div>
        </div>
        <div className="docs-list">
          {err ? (
            <div className="notice notice-error"><AlertTriangle size={15} /> <div>{err}</div></div>
          ) : loading && docs.length === 0 ? (
            <div className="list-state"><Loader2 size={18} className="spin" /><div>Loading documents…</div></div>
          ) : docs.length === 0 ? (
            <div className="list-state small muted">No documents yet.</div>
          ) : filtered.length === 0 ? (
            <div className="list-state small muted">No documents match the filter.</div>
          ) : (
            filtered.map((d) => (
              <div
                key={d.id}
                className={`doc-row ${d.id === selectedId ? 'active' : ''}`}
                role="button"
                tabIndex={0}
                onClick={() => setSelectedId(d.id)}
                onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setSelectedId(d.id); } }}
              >
                <div className="doc-row-top">
                  <span className={`kind-badge kind-${d.kind}`}>{KIND_LABEL[d.kind] || d.kind}</span>
                  <span className="faint small">{timeAgo(d.updated_at)}</span>
                </div>
                <div className="doc-row-title">{d.title}</div>
                <div className="doc-row-meta">
                  <span className="mono">{d.filename}</span>
                  <span>·</span>
                  <span>{fmtBytes(d.bytes)}</span>
                </div>
              </div>
            ))
          )}
        </div>
      </aside>

      <section className="doc-view-col">
        {docs.length === 0 && !loading ? (
          <div className="detail-empty">
            <div className="detail-empty-icon"><Feather size={26} /></div>
            <h3>No deliverables yet</h3>
            <p>
              When you ask the analyst for a plan, engineering design doc, literature review or research paper, it saves the Markdown
              document here. From this tab you can read it, export it into your project's <span className="mono">rnd-docs/</span> folder, download or copy it.
            </p>
          </div>
        ) : docLoading && !doc ? (
          <div className="detail-empty"><Loader2 size={22} className="spin" /><p>Loading document…</p></div>
        ) : docErr ? (
          <div className="detail-empty"><div className="notice notice-error"><AlertTriangle size={15} /> {docErr}</div></div>
        ) : !doc ? (
          <div className="detail-empty">
            <div className="detail-empty-icon"><FileText size={26} /></div>
            <h3>Select a document</h3>
            <p>Pick a deliverable from the list to read it.</p>
          </div>
        ) : (
          <>
            <div className="doc-header">
              <div className="doc-header-main">
                <div className="doc-header-badges">
                  <span className={`kind-badge kind-${doc.kind}`}>{KIND_LABEL[doc.kind] || doc.kind}</span>
                  <span className="mono faint small">{doc.filename}</span>
                  <span className="faint small">· {fmtBytes(doc.content.length)}</span>
                  <span className="faint small">· updated {timeAgo(doc.updated_at)}</span>
                </div>
                <h1 className="doc-title">{doc.title}</h1>
              </div>
              <div className="doc-actions">
                <button className="btn btn-primary btn-sm" onClick={() => void exportDoc()} disabled={exporting} title="Write the Markdown file into <project>/rnd-docs/">
                  {exporting ? <Loader2 size={14} className="spin" /> : <FolderDown size={14} />} Export to project
                </button>
                <a className="btn btn-sm" href={apiURL(`/api/documents/${doc.id}/download`)} title="Download the Markdown file">
                  <Download size={14} /> Download
                </a>
                <button className="btn btn-sm" onClick={() => void copyMarkdown()} title="Copy Markdown">
                  {copied ? <Check size={14} /> : <Copy size={14} />} {copied ? 'Copied' : 'Copy'}
                </button>
                <button className="icon-btn danger-text" onClick={() => void deleteDoc(doc)} title="Delete document">
                  <Trash2 size={15} />
                </button>
              </div>
            </div>
            {exportedPath ? (
              <div className="export-note"><Check size={14} /> Exported to <span className="mono">{exportedPath}</span></div>
            ) : null}
            <div className="doc-scroll">
              <article className="doc-article">
                <Markdown text={doc.content} className="md-doc" />
              </article>
            </div>
          </>
        )}
      </section>
    </div>
  );
}
