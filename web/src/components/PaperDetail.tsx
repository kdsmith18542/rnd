import { useEffect, useRef, useState } from 'react';
import {
  AlertTriangle,
  ArrowLeft,
  ArrowUpRight,
  Bookmark,
  BookmarkCheck,
  Check,
  Clock,
  Copy,
  ExternalLink,
  FileText,
  Loader2,
  Quote,
  ScrollText,
  Sparkles,
  Trash2,
  X,
} from 'lucide-react';
import { api, errorMessage } from '../api';
import type { Citation, FulltextResult, LibraryItem, Paper, RecommendResult, RelatedResult } from '../types';
import { STATUSES, STATUS_LABEL, authorsLine, fmtNum, timeAgo } from '../utils';

interface Props {
  paper: Paper;
  item: LibraryItem | null;
  projectId: string;
  onLibraryChanged: () => Promise<void> | void;
  onOpenRef: (ref: string) => void;
  onBack?: () => void;
  onToast: (text: string, kind?: 'success' | 'error' | 'info') => void;
}

type RelTab = 'citations' | 'references' | 'recommend';

function splitTags(s: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of s.split(',')) {
    const t = part.trim();
    if (!t) continue;
    const k = t.toLowerCase();
    if (seen.has(k)) continue;
    seen.add(k);
    out.push(t);
  }
  return out;
}

function MiniPaper({ paper, contexts, onOpen, influential }: { paper: Paper; contexts?: string[]; onOpen: (ref: string) => void; influential?: boolean }) {
  return (
    <div className="related-item">
      <button className="related-title" onClick={() => onOpen(paper.id)} title="Open paper">
        {paper.title}
      </button>
      <div className="related-meta">
        {paper.year ? <span>{paper.year}</span> : null}
        {paper.venue ? <span className="truncate">{paper.venue}</span> : null}
        {paper.citation_count ? <span>{fmtNum(paper.citation_count)} cites</span> : null}
        {influential ? <span className="badge badge-accent">influential</span> : null}
        <span className="mono faint">{paper.id}</span>
      </div>
      {contexts && contexts.length > 0 ? (
        <div className="related-context">
          <Quote size={12} />
          <span>{contexts[0]}</span>
        </div>
      ) : null}
    </div>
  );
}

export default function PaperDetail({ paper, item, projectId, onLibraryChanged, onOpenRef, onBack, onToast }: Props) {
  const [relTab, setRelTab] = useState<RelTab>('citations');
  const [relLoading, setRelLoading] = useState(false);
  const [relError, setRelError] = useState('');
  const [relData, setRelData] = useState<{ citations?: Citation[]; papers?: Paper[]; source?: string; warnings?: string[] } | null>(null);
  const relCache = useRef<Map<string, { citations?: Citation[]; papers?: Paper[]; source?: string; warnings?: string[] }>>(new Map());

  const [fulltextOpen, setFulltextOpen] = useState(false);
  const [fulltextLoading, setFulltextLoading] = useState(false);
  const [fulltextError, setFulltextError] = useState('');
  const [fulltext, setFulltext] = useState<FulltextResult | null>(null);

  const [status, setStatus] = useState(item?.status || 'inbox');
  const [tagsInput, setTagsInput] = useState((item?.tags || []).join(', '));
  const [noteInput, setNoteInput] = useState('');
  const [saving, setSaving] = useState(false);
  const [noteSaving, setNoteSaving] = useState(false);
  const [copied, setCopied] = useState(false);

  // Reset per-paper local UI state.
  useEffect(() => {
    setRelTab('citations');
    setRelData(null);
    setRelError('');
    setFulltextOpen(false);
    setFulltext(null);
    setFulltextError('');
    setNoteInput('');
    setCopied(false);
  }, [paper.id]);

  // Sync library form when the item changes.
  useEffect(() => {
    setStatus(item?.status || 'inbox');
    setTagsInput((item?.tags || []).join(', '));
  }, [item?.paper.id, item?.status, (item?.tags || []).join(',')]);

  // Load citation/reference/recommendation data for the active tab.
  useEffect(() => {
    if (fulltextOpen) setFulltextOpen(false);
    const key = `${paper.id}|${relTab}`;
    const cached = relCache.current.get(key);
    if (cached) {
      setRelData(cached);
      setRelError('');
      setRelLoading(false);
      return;
    }
    let cancelled = false;
    setRelLoading(true);
    setRelError('');
    setRelData(null);
    const ref = encodeURIComponent(paper.id);
    let url = '';
    if (relTab === 'citations') url = `/api/research/citations?ref=${ref}&limit=20`;
    else if (relTab === 'references') url = `/api/research/references?ref=${ref}&limit=20`;
    else url = `/api/research/recommend?ref=${ref}&limit=15`;
    (async () => {
      try {
        if (relTab === 'recommend') {
          const res = await api<RecommendResult>(url);
          const data = { papers: res.papers || [], source: res.source, warnings: res.warnings };
          relCache.current.set(key, data);
          if (!cancelled) setRelData(data);
        } else {
          const res = await api<RelatedResult>(url);
          const data = { citations: res.items || [], source: res.source, warnings: res.warnings };
          relCache.current.set(key, data);
          if (!cancelled) setRelData(data);
        }
      } catch (err) {
        if (!cancelled) setRelError(errorMessage(err));
      } finally {
        if (!cancelled) setRelLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [paper.id, relTab]);

  async function saveNew() {
    setSaving(true);
    try {
      await api(`/api/projects/${projectId}/library`, {
        method: 'POST',
        body: {
          ref: paper.id,
          status,
          tags: splitTags(tagsInput),
          note: noteInput.trim() || undefined,
        },
      });
      setNoteInput('');
      await onLibraryChanged();
      onToast('Saved to project library', 'success');
    } catch (err) {
      onToast(errorMessage(err), 'error');
    } finally {
      setSaving(false);
    }
  }

  async function saveChanges() {
    setSaving(true);
    try {
      await api(`/api/projects/${projectId}/library`, {
        method: 'PATCH',
        body: { paper_id: paper.id, status, tags: splitTags(tagsInput) },
      });
      await onLibraryChanged();
      onToast('Library entry updated', 'success');
    } catch (err) {
      onToast(errorMessage(err), 'error');
    } finally {
      setSaving(false);
    }
  }

  async function addNote() {
    const body = noteInput.trim();
    if (!body) return;
    setNoteSaving(true);
    try {
      await api(`/api/projects/${projectId}/library/notes`, { method: 'POST', body: { paper_id: paper.id, body } });
      setNoteInput('');
      await onLibraryChanged();
      onToast('Note added', 'success');
    } catch (err) {
      onToast(errorMessage(err), 'error');
    } finally {
      setNoteSaving(false);
    }
  }

  async function removeFromLibrary() {
    if (!confirm('Remove this paper and its notes from the project library?')) return;
    try {
      await api(`/api/projects/${projectId}/library?paper_id=${encodeURIComponent(paper.id)}`, { method: 'DELETE' });
      await onLibraryChanged();
      onToast('Removed from library', 'info');
    } catch (err) {
      onToast(errorMessage(err), 'error');
    }
  }

  async function loadFulltext() {
    if (fulltext) {
      setFulltextOpen((v) => !v);
      return;
    }
    setFulltextOpen(true);
    setFulltextLoading(true);
    setFulltextError('');
    try {
      const res = await api<FulltextResult>('/api/research/fulltext', { method: 'POST', body: { ref: paper.id, max_chars: 20000 } });
      setFulltext(res);
    } catch (err) {
      setFulltextError(errorMessage(err));
    } finally {
      setFulltextLoading(false);
    }
  }

  async function copyID() {
    try {
      await navigator.clipboard.writeText(paper.id);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
    } catch {
      onToast('Could not copy to clipboard', 'error');
    }
  }

  const dirty = item ? status !== item.status || tagsInput.trim() !== (item.tags || []).join(', ').trim() : false;
  const canFulltext = !!(paper.pdf_url || paper.arxiv_id || paper.doi);

  return (
    <div className="paper-detail">
      <div className="pd-head">
        {onBack ? (
          <button className="btn btn-ghost btn-sm pd-back" onClick={onBack}>
            <ArrowLeft size={14} /> Back to results
          </button>
        ) : null}
        <div className="pd-badges">
          {(paper.sources || []).map((s) => (
            <span key={s} className="badge badge-muted">{s === 's2' ? 'Semantic Scholar' : s === 'openalex' ? 'OpenAlex' : s === 'arxiv' ? 'arXiv' : s}</span>
          ))}
          {item ? (
            <span className="badge badge-ok">
              <BookmarkCheck size={12} /> In library · {STATUS_LABEL[item.status] || item.status}
            </span>
          ) : null}
        </div>
        <h2 className="pd-title">{paper.title}</h2>
        {paper.authors && paper.authors.length > 0 ? <div className="pd-authors">{authorsLine(paper)}</div> : null}
        <div className="pd-meta">
          {paper.year ? <span className="chip">{paper.year}</span> : null}
          {paper.venue ? <span className="chip truncate" title={paper.venue}>{paper.venue}</span> : null}
          {paper.citation_count ? <span className="chip">{fmtNum(paper.citation_count)} citations</span> : null}
          {paper.influential_citation_count ? <span className="chip">{fmtNum(paper.influential_citation_count)} influential</span> : null}
          {paper.reference_count ? <span className="chip">{fmtNum(paper.reference_count)} references</span> : null}
          {paper.publication_date ? <span className="chip">{paper.publication_date}</span> : null}
        </div>
        <div className="pd-links">
          <button className="mono id-chip" onClick={() => void copyID()} title="Copy paper ID">
            {paper.id} {copied ? <Check size={12} /> : <Copy size={12} />}
          </button>
          {paper.doi ? (
            <a className="link-chip" href={`https://doi.org/${paper.doi}`} target="_blank" rel="noreferrer">
              DOI <ArrowUpRight size={13} />
            </a>
          ) : null}
          {paper.arxiv_id ? (
            <a className="link-chip" href={`https://arxiv.org/abs/${paper.arxiv_id}`} target="_blank" rel="noreferrer">
              arXiv <ArrowUpRight size={13} />
            </a>
          ) : null}
          {paper.s2_id ? (
            <a className="link-chip" href={`https://www.semanticscholar.org/paper/${paper.s2_id}`} target="_blank" rel="noreferrer">
              Semantic Scholar <ArrowUpRight size={13} />
            </a>
          ) : null}
          {paper.openalex_id ? (
            <a className="link-chip" href={`https://openalex.org/${paper.openalex_id}`} target="_blank" rel="noreferrer">
              OpenAlex <ArrowUpRight size={13} />
            </a>
          ) : null}
          {paper.pdf_url ? (
            <a className="link-chip link-chip-accent" href={paper.pdf_url} target="_blank" rel="noreferrer">
              <FileText size={13} /> Open PDF <ExternalLink size={12} />
            </a>
          ) : null}
          {canFulltext ? (
            <button className="link-chip link-chip-accent" onClick={() => void loadFulltext()}>
              <ScrollText size={13} /> {fulltextOpen ? 'Hide extracted text' : 'Extract full text'}
            </button>
          ) : null}
        </div>
        {paper.fields_of_study && paper.fields_of_study.length > 0 ? (
          <div className="pd-fields">
            {paper.fields_of_study.slice(0, 6).map((f, i) => (
              <span key={i} className="tag-soft">{f}</span>
            ))}
          </div>
        ) : null}
      </div>

      {fulltextOpen ? (
        <div className="pd-section fulltext-box">
          <div className="section-head">
            <h3><ScrollText size={15} /> Extracted full text</h3>
            <button className="icon-btn" onClick={() => setFulltextOpen(false)} title="Close"><X size={15} /></button>
          </div>
          {fulltextLoading ? (
            <div className="hint-row"><Loader2 size={14} className="spin" /> Downloading open-access PDF and extracting text…</div>
          ) : fulltextError ? (
            <div className="notice notice-error"><AlertTriangle size={14} /> {fulltextError}</div>
          ) : fulltext ? (
            <>
              <div className="hint-row">
                <FileText size={13} /> {fmtNum(fulltext.chars)} characters extracted from the open-access PDF
                {fulltext.pages ? ` · ${fulltext.pages} page${fulltext.pages === 1 ? '' : 's'}` : ''}
                {fulltext.truncated ? ' (preview truncated)' : ''}
                {fulltext.pdf_url ? (
                  <a href={fulltext.pdf_url} target="_blank" rel="noreferrer" className="inline-link">source PDF <ExternalLink size={11} /></a>
                ) : null}
              </div>
              <pre className="fulltext-pre">{fulltext.text}</pre>
            </>
          ) : null}
        </div>
      ) : null}

      {paper.tldr ? (
        <div className="tldr-box">
          <Sparkles size={15} />
          <div>
            <div className="tldr-label">TLDR</div>
            <div>{paper.tldr}</div>
          </div>
        </div>
      ) : null}

      {paper.abstract ? (
        <section className="pd-section">
          <h3>Abstract</h3>
          <p className="abstract-text">{paper.abstract}</p>
        </section>
      ) : (
        <div className="hint-row muted">No abstract available from the sources.</div>
      )}

      {/* Library / notes */}
      <section className="pd-section library-box">
        <div className="section-head">
          <h3>{item ? <BookmarkCheck size={15} /> : <Bookmark size={15} />} {item ? 'In project library' : 'Save to project library'}</h3>
          {item ? <button className="btn btn-ghost btn-sm danger-text" onClick={() => void removeFromLibrary()}><Trash2 size={13} /> Remove</button> : null}
        </div>
        <div className="lib-form">
          <label className="field-inline">
            <span>Status</span>
            <select className="select select-sm" value={status} onChange={(e) => setStatus(e.target.value)}>
              {STATUSES.map((s) => (
                <option key={s} value={s}>{STATUS_LABEL[s]}</option>
              ))}
            </select>
          </label>
          <label className="field-inline grow">
            <span>Tags</span>
            <input className="input input-sm" value={tagsInput} onChange={(e) => setTagsInput(e.target.value)} placeholder="e.g. rag, retrieval, baseline" />
          </label>
          {item ? (
            <button className="btn btn-primary btn-sm" disabled={!dirty || saving} onClick={() => void saveChanges()}>
              {saving ? <Loader2 size={13} className="spin" /> : <Check size={13} />} Update
            </button>
          ) : null}
        </div>
        {!item ? (
          <div className="lib-form">
            <label className="field-inline grow">
              <span>Note</span>
              <input className="input input-sm" value={noteInput} onChange={(e) => setNoteInput(e.target.value)} placeholder="Why does this paper matter for the project?"
                onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); void saveNew(); } }} />
            </label>
            <button className="btn btn-primary btn-sm" disabled={saving} onClick={() => void saveNew()}>
              {saving ? <Loader2 size={13} className="spin" /> : <Bookmark size={13} />} Save paper
            </button>
          </div>
        ) : (
          <>
            {item.notes && item.notes.length > 0 ? (
              <div className="notes-list">
                {item.notes.map((n) => (
                  <div key={n.id} className="note-item">
                    <div className="note-body">{n.body}</div>
                    <div className="note-time"><Clock size={11} /> {timeAgo(n.created_at)}</div>
                  </div>
                ))}
              </div>
            ) : null}
            <div className="lib-form">
              <label className="field-inline grow">
                <span>Add note</span>
                <input className="input input-sm" value={noteInput} onChange={(e) => setNoteInput(e.target.value)} placeholder="Record a finding, method detail or limitation for later sessions…"
                  onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); void addNote(); } }} />
              </label>
              <button className="btn btn-sm" disabled={!noteInput.trim() || noteSaving} onClick={() => void addNote()}>
                {noteSaving ? <Loader2 size={13} className="spin" /> : <Quote size={13} />} Add note
              </button>
            </div>
          </>
        )}
        <div className="hint-row muted small">Papers and notes saved here are shown to the R&amp;D analyst in every future session for this project.</div>
      </section>

      {/* Citation trail */}
      <section className="pd-section">
        <div className="rel-tabs">
          {(['citations', 'references', 'recommend'] as RelTab[]).map((t) => (
            <button key={t} className={`rel-tab ${relTab === t ? 'active' : ''}`} onClick={() => setRelTab(t)}>
              {t === 'citations' ? 'Cited by' : t === 'references' ? 'References' : 'Related work'}
            </button>
          ))}
          {relData?.source ? <span className="rel-source">via {relData.source === 's2' ? 'Semantic Scholar' : relData.source}</span> : null}
        </div>
        {relData?.warnings && relData.warnings.length > 0 ? (
          <div className="notice notice-warn small">{relData.warnings[0]}</div>
        ) : null}
        {relLoading ? (
          <div className="hint-row"><Loader2 size={14} className="spin" /> Loading {relTab === 'citations' ? 'citing papers' : relTab === 'references' ? 'references' : 'related work'}…</div>
        ) : relError ? (
          <div className="notice notice-error"><AlertTriangle size={14} /> {relError}</div>
        ) : relTab === 'recommend' ? (
          relData?.papers && relData.papers.length > 0 ? (
            <div className="related-list">
              {relData.papers.map((p) => (
                <MiniPaper key={p.id} paper={p} onOpen={onOpenRef} />
              ))}
            </div>
          ) : (
            <div className="hint-row muted">No related-work recommendations found.</div>
          )
        ) : relData?.citations && relData.citations.length > 0 ? (
          <div className="related-list">
            {relData.citations.map((c) => (
              <MiniPaper key={c.paper.id} paper={c.paper} contexts={c.contexts} influential={c.is_influential} onOpen={onOpenRef} />
            ))}
          </div>
        ) : (
          <div className="hint-row muted">Nothing returned for this tab.</div>
        )}
      </section>
    </div>
  );
}
