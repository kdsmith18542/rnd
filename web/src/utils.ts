import type { CitationReport, CitedPaper, Paper } from './types';

export const STATUSES = ['inbox', 'reading', 'used', 'cited', 'discarded'] as const;

export const STATUS_LABEL: Record<string, string> = {
  inbox: 'Inbox',
  reading: 'Reading',
  used: 'Used',
  cited: 'Cited',
  discarded: 'Discarded',
};

export const KIND_LABEL: Record<string, string> = {
  research_paper: 'Research paper',
  design_doc: 'Design doc',
  plan: 'Plan',
  literature_review: 'Literature review',
  memo: 'Memo',
};

export function timeAgo(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  const t = d.getTime();
  if (Number.isNaN(t)) return '';
  const s = Math.max(0, (Date.now() - t) / 1000);
  if (s < 45) return 'just now';
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  if (s < 86400 * 7) return `${Math.floor(s / 86400)}d ago`;
  return d.toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' });
}

export function fmtBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return '0 B';
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

export function fmtNum(n?: number): string {
  if (!n) return '0';
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 10_000) return `${(n / 1000).toFixed(1)}k`;
  return n.toLocaleString();
}

export function fmtContext(n?: number): string {
  if (!n) return '';
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1000) return `${Math.round(n / 1000)}K`;
  return `${n}`;
}

export function providerLabel(id: string): string {
  switch (id) {
    case 'opencode-go':
      return 'OpenCode Go';
    case 'openrouter':
      return 'OpenRouter';
    case 'mimo':
      return 'MiMo Token Plan';
    case 'mock':
      return 'Mock (offline)';
    default:
      return id;
  }
}

export function shortModel(ref?: string): string {
  if (!ref) return 'No model';
  const i = ref.indexOf('/');
  return i >= 0 ? ref.slice(i + 1) : ref;
}

export function providerOf(ref?: string): string {
  if (!ref) return '';
  return ref.split('/')[0] || '';
}

export function authorsLine(p: Paper): string {
  const a = p.authors || [];
  if (!a.length) return '';
  const names = a.slice(0, 4).map((x) => x.name);
  return names.join(', ') + (a.length > 4 ? ' et al.' : '');
}

/** Outcome of a stored tool result. The analyst stores a failed call as "Error: ...". */
export function toolResultStatus(content: string): 'done' | 'error' {
  return content.startsWith('Error: ') ? 'error' : 'done';
}

export function samePaper(a: Paper, b: Paper): boolean {
  if (a.id === b.id) return true;
  const eq = (x?: string, y?: string) => !!x && !!y && x.toLowerCase() === y.toLowerCase();
  return eq(a.doi, b.doi) || eq(a.arxiv_id, b.arxiv_id) || eq(a.s2_id, b.s2_id) || eq(a.openalex_id, b.openalex_id);
}

/** Cited papers that need attention, by reason. */
export function citationGroups(r: CitationReport): { title: string; papers: CitedPaper[] }[] {
  const differs = (p: CitedPaper) => (p.differences || []).length > 0;
  return [
    { title: 'Details that do not fit the identifier', papers: r.papers.filter(differs) },
    { title: 'Unknown to rnd', papers: r.papers.filter((p) => p.status === 'unknown') },
    { title: 'Not saved in this project', papers: r.papers.filter((p) => p.status === 'not_saved' && !differs(p)) },
  ].filter((g) => g.papers.length > 0);
}

export function citationIssues(r: CitationReport): number {
  return citationGroups(r).reduce((n, g) => n + g.papers.length, r.unmatched.length);
}

export function lineList(lines: number[]): string {
  const shown = lines.slice(0, 5).join(', ') + (lines.length > 5 ? ` and ${lines.length - 5} more` : '');
  return `${lines.length === 1 ? 'line' : 'lines'} ${shown}`;
}

export function sourceLabel(src: string): string {
  switch (src) {
    case 's2':
      return 'S2';
    case 'openalex':
      return 'OpenAlex';
    case 'arxiv':
      return 'arXiv';
    default:
      return src;
  }
}
