import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  BookOpen,
  BookmarkCheck,
  Compass,
  Library,
  Loader2,
  RefreshCw,
  Search,
  X,
} from 'lucide-react';
import { api, errorMessage } from '../api';
import type { LibraryItem, Paper, Project, SearchResult } from '../types';
import PaperDetail from './PaperDetail';
import { STATUS_LABEL, authorsLine, fmtNum, samePaper, sourceLabel, timeAgo } from '../utils';

interface Props {
  project: Project;
  onToast: (text: string, kind?: 'success' | 'error' | 'info') => void;
}

const SOURCE_OPTIONS = [
  { id: 's2', label: 'Semantic Scholar' },
  { id: 'openalex', label: 'OpenAlex' },
  { id: 'arxiv', label: 'arXiv' },
];

const EXAMPLES = [
  'retrieval augmented generation for code',
  'speculative decoding',
  'state space models for sequence modeling',
  'agentic workflows verification and reliability',
  'memory architectures for long-horizon LLM agents',
];

function SavedMark() {
  return (
    <span className="saved-mark" title="In project library">
      <BookmarkCheck size={13} />
    </span>
  );
}

function PaperRow({ paper, saved, active, onClick }: { paper: Paper; saved: boolean; active: boolean; onClick: () => void }) {
  const meta: string[] = [];
  if (paper.year) meta.push(String(paper.year));
  if (paper.venue) meta.push(paper.venue);
  if (paper.citation_count) meta.push(`${fmtNum(paper.citation_count)} cites`);
  return (
    <button className={`paper-row ${active ? 'active' : ''}`} onClick={onClick}>
      <div className="paper-row-top">
        <div className="paper-row-title">{paper.title}</div>
        {saved ? <SavedMark /> : null}
      </div>
      <div className="paper-row-authors">{authorsLine(paper) || paper.id}</div>
      <div className="paper-row-meta">
        <span className="truncate">{meta.join(' · ')}</span>
        <span className="paper-row-sources">
          {(paper.sources || []).slice(0, 3).map((s) => (
            <span key={s} className="src-tag">{sourceLabel(s)}</span>
          ))}
        </span>
      </div>
    </button>
  );
}

export default function ResearchView({ project, onToast }: Props) {
  const [mode, setMode] = useState<'search' | 'library'>('search');
  const [query, setQuery] = useState('');
  const [sources, setSources] = useState<string[]>(['s2', 'openalex', 'arxiv']);
  const [result, setResult] = useState<SearchResult | null>(null);
  const [searching, setSearching] = useState(false);
  const [searchErr, setSearchErr] = useState('');

  const [libItems, setLibItems] = useState<LibraryItem[]>([]);
  const [libLoading, setLibLoading] = useState(false);
  const [libErr, setLibErr] = useState('');
  const [libFilter, setLibFilter] = useState('');

  const [selected, setSelected] = useState<Paper | null>(null);
  const [openingRef, setOpeningRef] = useState(false);

  const refreshLibrary = useCallback(async () => {
    setLibLoading(true);
    try {
      const res = await api<{ items: LibraryItem[] | null }>(`/api/projects/${project.id}/library`);
      setLibItems(res.items || []);
      setLibErr('');
    } catch (err) {
      setLibErr(errorMessage(err));
    } finally {
      setLibLoading(false);
    }
  }, [project.id]);

  useEffect(() => {
    setSelected(null);
    setResult(null);
    setSearchErr('');
    setMode('search');
    void refreshLibrary();
  }, [project.id, refreshLibrary]);

  const selectedItem = useMemo(() => {
    if (!selected) return null;
    return libItems.find((it) => samePaper(it.paper, selected)) || null;
  }, [selected, libItems]);

  async function runSearch(overrideQuery?: string) {
    const q = (overrideQuery ?? query).trim();
    if (!q) return;
    if (overrideQuery) setQuery(overrideQuery);
    setSearching(true);
    setSearchErr('');
    setMode('search');
    try {
      const params = new URLSearchParams({ q, limit: '12' });
      if (sources.length > 0 && sources.length < SOURCE_OPTIONS.length) params.set('sources', sources.join(','));
      const res = await api<SearchResult>(`/api/research/search?${params.toString()}`);
      setResult(res);
    } catch (err) {
      setSearchErr(errorMessage(err));
      setResult(null);
    } finally {
      setSearching(false);
    }
  }

  async function openRef(ref: string) {
    setOpeningRef(true);
    try {
      const res = await api<{ paper: Paper }>(`/api/research/paper?ref=${encodeURIComponent(ref)}`);
      setSelected(res.paper);
    } catch (err) {
      onToast(errorMessage(err), 'error');
    } finally {
      setOpeningRef(false);
    }
  }

  function toggleSource(id: string) {
    setSources((prev) => {
      if (prev.includes(id)) {
        if (prev.length === 1) return prev; // keep at least one source selected
        return prev.filter((s) => s !== id);
      }
      return [...prev, id];
    });
  }

  const filteredLibrary = useMemo(() => {
    const f = libFilter.trim().toLowerCase();
    if (!f) return libItems;
    return libItems.filter((it) => {
      const hay = `${it.paper.title} ${(it.paper.authors || []).map((a) => a.name).join(' ')} ${(it.tags || []).join(' ')} ${(it.notes || []).map((n) => n.body).join(' ')} ${it.paper.id}`.toLowerCase();
      return hay.includes(f);
    });
  }, [libItems, libFilter]);

  const isSaved = (p: Paper) => libItems.some((it) => samePaper(it.paper, p));

  return (
    <div className={`research-view ${selected ? 'has-selection' : ''}`}>
      <div className="result-col">
        <div className="research-toolbar">
          <div className="segmented">
            <button className={mode === 'search' ? 'active' : ''} onClick={() => setMode('search')}>
              <Search size={14} /> Search
            </button>
            <button className={mode === 'library' ? 'active' : ''} onClick={() => { setMode('library'); void refreshLibrary(); }}>
              <Library size={14} /> Library{libItems.length > 0 ? ` (${libItems.length})` : ''}
            </button>
          </div>

          {mode === 'search' ? (
            <form className="search-form" onSubmit={(e) => { e.preventDefault(); void runSearch(); }}>
              <div className="search-line">
                <div className="search-input-wrap">
                  <Search size={15} className="search-icon" />
                  <input
                    className="input search-input"
                    value={query}
                    onChange={(e) => setQuery(e.target.value)}
                    placeholder="Search papers, methods, authors…"
                    autoFocus
                  />
                  {query ? (
                    <button type="button" className="icon-btn search-clear" onClick={() => setQuery('')} title="Clear">
                      <X size={14} />
                    </button>
                  ) : null}
                </div>
                <button type="submit" className="btn btn-primary btn-sm search-submit" disabled={searching || !query.trim()}>
                  {searching ? <Loader2 size={14} className="spin" /> : <Search size={14} />} Search
                </button>
              </div>
              <div className="source-row">
                <span className="source-label">Sources</span>
                <div className="source-toggle">
                  {SOURCE_OPTIONS.map((s) => (
                    <button
                      type="button"
                      key={s.id}
                      className={`source-chip ${sources.includes(s.id) ? 'on' : ''}`}
                      onClick={() => toggleSource(s.id)}
                      title={sources.includes(s.id) ? `Searching ${s.label}` : `${s.label} disabled`}
                    >
                      {s.label}
                    </button>
                  ))}
                </div>
              </div>
            </form>
          ) : (
            <div className="search-form">
              <div className="search-input-wrap">
                <Search size={15} className="search-icon" />
                <input className="input search-input" value={libFilter} onChange={(e) => setLibFilter(e.target.value)} placeholder="Filter library by title, tag or note…" />
              </div>
            </div>
          )}
        </div>

        <div className="result-list">
          {mode === 'search' ? (
            <>
              {searchErr ? (
                <div className="notice notice-error"><AlertTriangle size={15} /> <div>{searchErr}</div></div>
              ) : null}
              {searching ? (
                <div className="list-state">
                  <Loader2 size={20} className="spin" />
                  <div>Querying Semantic Scholar, OpenAlex and arXiv…</div>
                  <div className="muted small">Results are merged, de-duplicated and cached locally.</div>
                </div>
              ) : result ? (
                <>
                  {result.warnings && result.warnings.length > 0 ? (
                    <div className="notice notice-warn">
                      <AlertTriangle size={15} />
                      <div>
                        {result.warnings.map((w, i) => (
                          <div key={i}>{w}</div>
                        ))}
                      </div>
                    </div>
                  ) : null}
                  <div className="result-summary">
                    <span>
                      {result.papers.length} result{result.papers.length === 1 ? '' : 's'} for “{result.query}”
                    </span>
                    {result.per_source ? (
                      <span className="faint small">
                        {Object.entries(result.per_source).map(([k, v]) => `${sourceLabel(k)} ${v}`).join(' · ')}
                      </span>
                    ) : null}
                  </div>
                  {result.papers.length === 0 ? (
                    <div className="list-state">
                      <div>No papers matched. Try broader or differently phrased terms.</div>
                    </div>
                  ) : (
                    result.papers.map((p) => (
                      <PaperRow key={p.id} paper={p} saved={isSaved(p)} active={selected?.id === p.id} onClick={() => setSelected(p)} />
                    ))
                  )}
                </>
              ) : (
                <div className="examples">
                  <div className="examples-title"><Compass size={16} /> Start exploring</div>
                  <div className="muted small">Search scholarly literature across three free sources. Pick an example or type your own question.</div>
                  <div className="example-list">
                    {EXAMPLES.map((ex) => (
                      <button key={ex} className="example-chip" onClick={() => void runSearch(ex)}>
                        {ex}
                      </button>
                    ))}
                  </div>
                  <div className="hint-card">
                    <strong>Tip:</strong> saving a paper to the library (with a note) makes it part of this project's persistent research memory — the R&amp;D analyst reads it in every future session.
                  </div>
                </div>
              )}
            </>
          ) : (
            <>
              {libErr ? <div className="notice notice-error"><AlertTriangle size={15} /> <div>{libErr}</div></div> : null}
              {libLoading && libItems.length === 0 ? (
                <div className="list-state"><Loader2 size={20} className="spin" /><div>Loading library…</div></div>
              ) : libItems.length === 0 ? (
                <div className="list-state">
                  <BookOpen size={22} />
                  <div>No papers saved yet.</div>
                  <div className="muted small">Search and save papers, or let the Analyst save them with notes while it researches.</div>
                </div>
              ) : filteredLibrary.length === 0 ? (
                <div className="list-state"><div>No library papers match “{libFilter}”.</div></div>
              ) : (
                filteredLibrary.map((it) => (
                  <button key={it.paper.id} className={`lib-row ${selected?.id === it.paper.id ? 'active' : ''}`} onClick={() => setSelected(it.paper)}>
                    <div className="lib-row-top">
                      <span className={`status-chip status-${it.status}`}>{STATUS_LABEL[it.status] || it.status}</span>
                      <span className="faint small">{timeAgo(it.added_at)}</span>
                    </div>
                    <div className="paper-row-title">{it.paper.title}</div>
                    <div className="paper-row-authors">{authorsLine(it.paper) || it.paper.id}</div>
                    {it.tags && it.tags.length > 0 ? (
                      <div className="tag-row">
                        {it.tags.map((t) => (
                          <span key={t} className="tag-soft">#{t}</span>
                        ))}
                      </div>
                    ) : null}
                    {it.notes && it.notes.length > 0 ? (
                      <div className="lib-note-preview">{it.notes[it.notes.length - 1].body}</div>
                    ) : null}
                  </button>
                ))
              )}
            </>
          )}
          {openingRef ? <div className="opening-hint"><Loader2 size={13} className="spin" /> Opening paper…</div> : null}
        </div>
      </div>

      <div className="detail-col">
        {selected ? (
          <PaperDetail
            key={selected.id}
            paper={selected}
            item={selectedItem}
            projectId={project.id}
            onLibraryChanged={refreshLibrary}
            onOpenRef={(ref) => void openRef(ref)}
            onBack={() => setSelected(null)}
            onToast={onToast}
          />
        ) : (
          <div className="detail-empty">
            <div className="detail-empty-icon"><BookOpen size={26} /></div>
            <h3>Read something</h3>
            <p>Select a paper to inspect its abstract, TLDR, citation trail, open-access full text and project notes.</p>
          </div>
        )}
      </div>
    </div>
  );
}
