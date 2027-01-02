import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  BookPlus,
  Check,
  Copy,
  Download,
  Feather,
  FileText,
  FolderDown,
  History,
  Loader2,
  Pencil,
  Quote,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  Trash2,
  X,
} from 'lucide-react';
import { ApiError, api, apiURL, errorMessage } from '../api';
import type { Bibliography, CitationReport, DocumentFull, DocumentSummary, DocumentVersion, LibraryItem, Project } from '../types';
import BibliographyPanel from './BibliographyPanel';
import CitationsPanel from './CitationsPanel';
import Markdown from './Markdown';
import { KIND_LABEL, citationIssues, fmtBytes, timeAgo } from '../utils';

interface Props {
  project: Project;
  version: number;
  onToast: (text: string, kind?: 'success' | 'error' | 'info') => void;
}

const KINDS = ['all', 'research_paper', 'design_doc', 'plan', 'literature_review', 'memo'];
const DOC_KINDS = KINDS.slice(1);

export default function DocumentsView({ project, version, onToast }: Props) {
  const [docs, setDocs] = useState<DocumentSummary[]>([]);
  const [loading, setLoading] = useState(true);
  const [err, setErr] = useState('');
  const [filter, setFilter] = useState('');
  const [searchDocs, setSearchDocs] = useState<DocumentSummary[]>([]);
  const [searching, setSearching] = useState(false);
  const [searchErr, setSearchErr] = useState('');
  const searchSeq = useRef(0);
  const [kind, setKind] = useState('all');
  const [selectedId, setSelectedId] = useState('');
  const [doc, setDoc] = useState<DocumentFull | null>(null);
  const [docLoading, setDocLoading] = useState(false);
  const [docErr, setDocErr] = useState('');
  const [exporting, setExporting] = useState(false);
  const [exportedPath, setExportedPath] = useState('');
  const [copied, setCopied] = useState(false);
  const selectedRef = useRef('');
  const [versions, setVersions] = useState<DocumentVersion[]>([]);
  const [historyOpen, setHistoryOpen] = useState(false);
  const [viewing, setViewing] = useState<DocumentVersion | null>(null);
  const [restoring, setRestoring] = useState(false);
  const [citations, setCitations] = useState<CitationReport | null>(null);
  const [citationsOpen, setCitationsOpen] = useState(false);
  const [bib, setBib] = useState<Bibliography | null>(null);
  const [bibOpen, setBibOpen] = useState(false);
  const [bibLoading, setBibLoading] = useState(false);
  const [bibInserting, setBibInserting] = useState(false);
  const [editing, setEditing] = useState(false);
  const [draftTitle, setDraftTitle] = useState('');
  const [draftKind, setDraftKind] = useState('memo');
  const [draftContent, setDraftContent] = useState('');
  const [saving, setSaving] = useState(false);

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

  const runSearch = useCallback(
    async (q: string) => {
      const seq = ++searchSeq.current;
      const text = q.trim();
      if (!text) {
        setSearchDocs([]);
        setSearching(false);
        setSearchErr('');
        return;
      }
      setSearching(true);
      try {
        const res = await api<{ documents: DocumentSummary[] | null }>(
          `/api/projects/${project.id}/documents?q=${encodeURIComponent(text)}&limit=25`,
        );
        if (seq !== searchSeq.current) return;
        setSearchDocs(res.documents || []);
        setSearchErr('');
      } catch (e) {
        if (seq !== searchSeq.current) return;
        setSearchDocs([]);
        setSearchErr(errorMessage(e));
      } finally {
        if (seq === searchSeq.current) setSearching(false);
      }
    },
    [project.id],
  );

  useEffect(() => {
    setSelectedId('');
    setDoc(null);
    setExportedPath('');
    setBib(null);
    setBibOpen(false);
    setEditing(false);
    void loadDocs();
  }, [project.id, version, loadDocs]);

  // Full-text search over document content (SQLite FTS5), debounced while typing.
  useEffect(() => {
    const q = filter.trim();
    if (!q) {
      searchSeq.current++;
      setSearchDocs([]);
      setSearching(false);
      setSearchErr('');
      return;
    }
    setSearching(true);
    const timer = window.setTimeout(() => void runSearch(q), 150);
    return () => window.clearTimeout(timer);
  }, [filter, runSearch, version]);

  const refreshAll = useCallback(() => {
    void loadDocs();
    if (filter.trim()) void runSearch(filter);
  }, [filter, loadDocs, runSearch]);

  useEffect(() => {
    selectedRef.current = selectedId;
    setExportedPath('');
    setCopied(false);
    setVersions([]);
    setHistoryOpen(false);
    setViewing(null);
    setCitations(null);
    setCitationsOpen(false);
    setBib(null);
    setBibOpen(false);
    setBibLoading(false);
    setEditing(false);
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
        const [res, hist] = await Promise.all([
          api<{ document: DocumentFull }>(`/api/documents/${selectedId}`),
          api<{ versions: DocumentVersion[] | null }>(`/api/documents/${selectedId}/versions`),
        ]);
        if (!cancelled) {
          setDoc(res.document);
          setVersions(hist.versions || []);
        }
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

  const checkCitations = useCallback(async (id: string) => {
    const res = await api<{ citations: CitationReport }>(`/api/documents/${id}/citations`);
    if (selectedRef.current === id) setCitations(res.citations);
  }, []);

  // The check is local. If it fails, the document can still be read.
  useEffect(() => {
    if (doc) void checkCitations(doc.id).catch(() => undefined);
  }, [doc, checkCitations]);

  function toggleCitations() {
    setCitationsOpen((v) => !v);
    // The library may have changed since the document was opened.
    if (doc && !citationsOpen) void checkCitations(doc.id).catch((e) => onToast(errorMessage(e), 'error'));
  }

  async function toggleBibliography() {
    if (!doc) return;
    const open = !bibOpen;
    setBibOpen(open);
    if (!open) return;
    setBibLoading(true);
    try {
      const res = await api<{ bibliography: Bibliography }>(`/api/documents/${doc.id}/bibliography`);
      if (selectedRef.current === doc.id) setBib(res.bibliography);
    } catch (e) {
      setBibOpen(false);
      onToast(errorMessage(e), 'error');
    } finally {
      setBibLoading(false);
    }
  }

  async function insertBibliography() {
    if (!doc) return;
    setBibInserting(true);
    try {
      const res = await api<{ document: DocumentFull; bibliography: Bibliography }>(`/api/documents/${doc.id}/bibliography`, { method: 'POST' });
      if (selectedRef.current === doc.id) {
        setDoc(res.document);
        setBib(res.bibliography);
        setExportedPath('');
        const hist = await api<{ versions: DocumentVersion[] | null }>(`/api/documents/${doc.id}/versions`);
        if (selectedRef.current === doc.id) setVersions(hist.versions || []);
      }
      onToast('References inserted into the document', 'success');
      refreshAll();
    } catch (e) {
      onToast(errorMessage(e), 'error');
    } finally {
      setBibInserting(false);
    }
  }

  async function saveCited(ref: string) {
    if (!doc) return;
    try {
      const res = await api<{ item: LibraryItem }>(`/api/projects/${project.id}/library`, { method: 'POST', body: { ref } });
      onToast(`Saved “${res.item.paper.title}” to the library`, 'success');
      await checkCitations(doc.id);
    } catch (e) {
      onToast(errorMessage(e), 'error');
    }
  }

  async function viewVersion(v: DocumentVersion) {
    try {
      const res = await api<{ version: DocumentVersion }>(`/api/documents/${v.document_id}/versions/${v.version}`);
      if (selectedRef.current === v.document_id) setViewing(res.version);
    } catch (e) {
      onToast(errorMessage(e), 'error');
    }
  }

  async function restoreVersion(v: DocumentVersion) {
    setRestoring(true);
    try {
      const res = await api<{ document: DocumentFull }>(`/api/documents/${v.document_id}/versions/${v.version}/restore`, { method: 'POST' });
      onToast(`Restored version ${v.version}. The text it replaced is in the history.`, 'success');
      const hist = await api<{ versions: DocumentVersion[] | null }>(`/api/documents/${v.document_id}/versions`);
      if (selectedRef.current === v.document_id) {
        setDoc(res.document);
        setVersions(hist.versions || []);
        setViewing(null);
        setExportedPath('');
        setBib(null);
        setBibOpen(false);
      }
      refreshAll();
    } catch (e) {
      onToast(errorMessage(e), 'error');
    } finally {
      setRestoring(false);
    }
  }

  async function exportDoc() {
    if (!doc) return;
    setExporting(true);
    try {
      const send = (overwrite: boolean) =>
        api<{ path: string; bytes: number }>(`/api/documents/${doc.id}/export`, { method: 'POST', body: { overwrite } });
      let res;
      try {
        res = await send(false);
      } catch (e) {
        // 409: the file in the project was edited since the last export.
        if (!(e instanceof ApiError) || e.status !== 409) throw e;
        if (!confirm(`${e.message}.\n\nReplace it with the version in rnd? The changes in the file will be lost.`)) return;
        res = await send(true);
      }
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

  function startEdit() {
    if (!doc) return;
    setViewing(null);
    setHistoryOpen(false);
    setDraftTitle(doc.title);
    setDraftKind(doc.kind);
    setDraftContent(doc.content);
    setEditing(true);
  }

  function cancelEdit() {
    if (!doc) return;
    const dirty = draftTitle.trim() !== doc.title || draftKind !== doc.kind || draftContent !== doc.content;
    if (dirty && !confirm('Discard your unsaved changes?')) return;
    setEditing(false);
  }

  async function saveEdit() {
    if (!doc || saving) return;
    const title = draftTitle.trim();
    if (!title) {
      onToast('A document needs a title', 'error');
      return;
    }
    setSaving(true);
    try {
      const res = await api<{ document: DocumentFull }>(`/api/documents/${doc.id}`, {
        method: 'PATCH',
        body: { title, kind: draftKind, content: draftContent },
      });
      if (selectedRef.current === doc.id) {
        setDoc(res.document);
        setEditing(false);
        setExportedPath('');
        setBib(null);
        setBibOpen(false);
        const hist = await api<{ versions: DocumentVersion[] | null }>(`/api/documents/${doc.id}/versions`);
        if (selectedRef.current === doc.id) setVersions(hist.versions || []);
      }
      onToast('Document saved', 'success');
      refreshAll();
    } catch (e) {
      onToast(errorMessage(e), 'error');
    } finally {
      setSaving(false);
    }
  }

  async function deleteDoc(d: DocumentFull | DocumentSummary) {
    if (!confirm(`Delete “${d.title}”? Its earlier versions are deleted too. This does not affect files already exported to the project folder.`)) return;
    try {
      await api(`/api/documents/${d.id}`, { method: 'DELETE' });
      setDocs((prev) => {
        const next = prev.filter((x) => x.id !== d.id);
        setSelectedId((cur) => (cur === d.id ? next[0]?.id || '' : cur));
        return next;
      });
      setSearchDocs((prev) => prev.filter((x) => x.id !== d.id));
      onToast('Document deleted', 'info');
    } catch (e) {
      onToast(errorMessage(e), 'error');
    }
  }

  const hasCitations = !!citations && citations.summary.papers + citations.matched + citations.unmatched.length > 0;
  const issues = citations ? citationIssues(citations) : 0;
  const filterText = filter.trim();
  const searchingActive = filterText !== '';
  const listBase = searchingActive ? searchDocs : docs;
  const filtered = useMemo(
    () => listBase.filter((d) => kind === 'all' || d.kind === kind),
    [listBase, kind],
  );

  const kindCounts = useMemo(() => {
    const m: Record<string, number> = { all: listBase.length };
    for (const d of listBase) m[d.kind] = (m[d.kind] || 0) + 1;
    return m;
  }, [listBase]);

  return (
    <div className="docs-view">
      <aside className="docs-list-col">
        <div className="docs-list-head">
          <div className="docs-list-title">
            <FileText size={15} /> Deliverables {docs.length > 0 ? <span className="count-badge">{docs.length}</span> : null}
          </div>
          <button className="icon-btn" title="Refresh" onClick={refreshAll} disabled={loading || searching}>
            {loading || searching ? <Loader2 size={15} className="spin" /> : <RefreshCw size={15} />}
          </button>
        </div>
        <div className="docs-filter">
          <div className="search-input-wrap">
            <Search size={14} className="search-icon" />
            <input
              className="input input-sm search-input"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              placeholder="Search titles, files and content…"
              aria-label="Search document titles and content"
            />
            {filter ? (
              <button type="button" className="icon-btn search-clear" title="Clear search" onClick={() => setFilter('')}>
                <X size={13} />
              </button>
            ) : null}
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
          ) : searchErr ? (
            <div className="notice notice-error"><AlertTriangle size={15} /> <div>{searchErr}</div></div>
          ) : filtered.length === 0 && searchingActive && searching ? (
            <div className="list-state"><Loader2 size={18} className="spin" /><div>Searching document contents…</div></div>
          ) : filtered.length === 0 ? (
            <div className="list-state small muted">
              {searchingActive ? <>No documents match “{filterText}”.</> : 'No documents match the filter.'}
            </div>
          ) : (
            <>
              {searchingActive ? (
                <div className="result-summary">
                  <span>
                    {searching
                      ? `Searching “${filterText}”…`
                      : `${filtered.length} match${filtered.length === 1 ? '' : 'es'} for “${filterText}”`}
                  </span>
                </div>
              ) : null}
              {filtered.map((d) => (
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
                  {searchingActive && d.snippet ? <div className="doc-row-snippet">{d.snippet}</div> : null}
                </div>
              ))}
            </>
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
                  {editing ? (
                    <select
                      className="input input-sm doc-kind-select"
                      value={draftKind}
                      onChange={(e) => setDraftKind(e.target.value)}
                      aria-label="Document kind"
                    >
                      {DOC_KINDS.map((k) => (
                        <option key={k} value={k}>{KIND_LABEL[k] || k}</option>
                      ))}
                    </select>
                  ) : (
                    <span className={`kind-badge kind-${doc.kind}`}>{KIND_LABEL[doc.kind] || doc.kind}</span>
                  )}
                  <span className="mono faint small">{doc.filename}</span>
                  <span className="faint small">{fmtBytes(editing ? draftContent.length : doc.content.length)}</span>
                  {editing ? (
                    <span className="faint small">Editing</span>
                  ) : (
                    <span className="faint small">Updated {timeAgo(doc.updated_at)}</span>
                  )}
                </div>
                {editing ? (
                  <input
                    className="input doc-title-input"
                    value={draftTitle}
                    onChange={(e) => setDraftTitle(e.target.value)}
                    aria-label="Document title"
                    placeholder="Document title"
                  />
                ) : (
                  <h1 className="doc-title">{viewing ? viewing.title : doc.title}</h1>
                )}
              </div>
              <div className="doc-actions">
                {editing ? (
                  <>
                    <button className="btn btn-sm" onClick={cancelEdit} disabled={saving}>Cancel</button>
                    <button className="btn btn-primary btn-sm" onClick={() => void saveEdit()} disabled={saving} title="Save (Ctrl/⌘+S)">
                      {saving ? <Loader2 size={14} className="spin" /> : <Save size={14} />} Save
                    </button>
                  </>
                ) : (
                  <>
                    <button className="btn btn-sm" onClick={startEdit} title="Edit title, kind and Markdown">
                      <Pencil size={14} /> Edit
                    </button>
                    {versions.length > 0 ? (
                      <button className="btn btn-sm" onClick={() => setHistoryOpen((v) => !v)} aria-expanded={historyOpen} title="Show earlier versions">
                        <History size={14} /> History ({versions.length})
                      </button>
                    ) : null}
                    {hasCitations && !viewing ? (
                      <button
                        className={`btn btn-sm ${issues > 0 ? 'btn-attention' : ''}`}
                        onClick={toggleCitations}
                        aria-expanded={citationsOpen}
                        title={issues > 0 ? `${issues} citation${issues === 1 ? '' : 's'} need${issues === 1 ? 's' : ''} attention` : 'Show the citation check'}
                      >
                        {issues > 0 ? <AlertTriangle size={14} /> : <Quote size={14} />} Citations{issues > 0 ? ` (${issues})` : ''}
                      </button>
                    ) : null}
                    {!viewing ? (
                      <button
                        className="btn btn-sm"
                        onClick={() => void toggleBibliography()}
                        aria-expanded={bibOpen}
                        disabled={bibLoading}
                        title="Generate references for the papers this document cites"
                      >
                        {bibLoading ? <Loader2 size={14} className="spin" /> : <BookPlus size={14} />} Bibliography
                      </button>
                    ) : null}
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
                  </>
                )}
              </div>
            </div>
            {historyOpen && !editing ? (
              <div className="doc-history">
                <button className={`version-chip ${viewing ? '' : 'on'}`} onClick={() => setViewing(null)}>
                  Current <span className="faint">{timeAgo(doc.updated_at)}</span>
                </button>
                {versions.map((v) => (
                  <button
                    key={v.version}
                    className={`version-chip ${viewing?.version === v.version ? 'on' : ''}`}
                    onClick={() => void viewVersion(v)}
                    title={`${v.title} · ${new Date(v.saved_at).toLocaleString()}`}
                  >
                    Version {v.version} <span className="faint">{timeAgo(v.saved_at)} · {fmtBytes(v.bytes)}</span>
                  </button>
                ))}
              </div>
            ) : null}
            {viewing ? (
              <div className="version-note">
                <span>You are reading version {viewing.version}, saved {new Date(viewing.saved_at).toLocaleString()}. Export, download and copy use the current version.</span>
                <button className="btn btn-sm" onClick={() => setViewing(null)}>Back to current</button>
                <button className="btn btn-primary btn-sm" onClick={() => void restoreVersion(viewing)} disabled={restoring}>
                  {restoring ? <Loader2 size={14} className="spin" /> : <RotateCcw size={14} />} Restore this version
                </button>
              </div>
            ) : null}
            {citationsOpen && hasCitations && citations && !viewing && !editing ? <CitationsPanel report={citations} onSave={saveCited} /> : null}
            {bibOpen && bib && !viewing && !editing ? (
              <BibliographyPanel bib={bib} inserting={bibInserting} onInsert={() => void insertBibliography()} />
            ) : null}
            {exportedPath && !editing ? (
              <div className="export-note"><Check size={14} /> Exported to <span className="mono">{exportedPath}</span></div>
            ) : null}
            {editing ? (
              <div className="doc-scroll">
                <div className="doc-editor-wrap">
                  <textarea
                    className="doc-editor"
                    value={draftContent}
                    onChange={(e) => setDraftContent(e.target.value)}
                    onKeyDown={(e) => {
                      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
                        e.preventDefault();
                        void saveEdit();
                      }
                    }}
                    aria-label="Document Markdown"
                    spellCheck={false}
                  />
                  <div className="doc-editor-hint">Markdown · Ctrl/⌘+S to save · Saving keeps the previous version in History.</div>
                </div>
              </div>
            ) : (
              <div className="doc-scroll">
                <article className="doc-article">
                  <Markdown text={viewing ? viewing.content || '' : doc.content} className="md-doc" />
                </article>
              </div>
            )}
          </>
        )}
      </section>
    </div>
  );
}
