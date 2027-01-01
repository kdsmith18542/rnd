import { afterEach, describe, expect, it, vi } from 'vitest';
import type { CitationReport, Paper } from './types';
import {
  STATUSES,
  STATUS_LABEL,
  KIND_LABEL,
  authorsLine,
  citationGroups,
  citationIssues,
  fmtBytes,
  fmtContext,
  fmtNum,
  lineList,
  providerLabel,
  providerOf,
  samePaper,
  shortModel,
  sourceLabel,
  timeAgo,
  toolResultStatus,
} from './utils';

function paper(overrides: Partial<Paper> = {}): Paper {
  return { id: 'p1', title: 'A Paper', ...overrides };
}

describe('timeAgo', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('returns empty string for missing or invalid dates', () => {
    expect(timeAgo()).toBe('');
    expect(timeAgo('not-a-date')).toBe('');
  });

  it('formats recent timestamps', () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-06-15T12:00:00Z'));
    expect(timeAgo('2026-06-15T11:59:30Z')).toBe('just now');
    expect(timeAgo('2026-06-15T11:45:00Z')).toBe('15m ago');
    expect(timeAgo('2026-06-15T09:00:00Z')).toBe('3h ago');
    expect(timeAgo('2026-06-13T12:00:00Z')).toBe('2d ago');
    // Older than a week falls back to a localized date, not a relative label.
    expect(timeAgo('2026-01-02T12:00:00Z')).toMatch(/2026/);
  });

  it('clamps future timestamps to just now', () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-06-15T12:00:00Z'));
    expect(timeAgo('2026-06-15T12:05:00Z')).toBe('just now');
  });
});

describe('number formatters', () => {
  it('formats byte sizes', () => {
    expect(fmtBytes(0)).toBe('0 B');
    expect(fmtBytes(-5)).toBe('0 B');
    expect(fmtBytes(Number.NaN)).toBe('0 B');
    expect(fmtBytes(512)).toBe('512 B');
    expect(fmtBytes(1536)).toBe('1.5 KB');
    expect(fmtBytes(2 * 1024 * 1024)).toBe('2.0 MB');
  });

  it('formats counts and context windows', () => {
    expect(fmtNum()).toBe('0');
    expect(fmtNum(999)).toBe('999');
    expect(fmtNum(12_345)).toBe('12.3k');
    expect(fmtNum(2_500_000)).toBe('2.5M');
    expect(fmtContext()).toBe('');
    expect(fmtContext(0)).toBe('');
    expect(fmtContext(512)).toBe('512');
    expect(fmtContext(128_000)).toBe('128K');
    expect(fmtContext(1_200_000)).toBe('1.2M');
  });
});

describe('labels', () => {
  it('maps provider IDs to labels', () => {
    expect(providerLabel('opencode-go')).toBe('OpenCode Go');
    expect(providerLabel('openrouter')).toBe('OpenRouter');
    expect(providerLabel('mimo')).toBe('MiMo Token Plan');
    expect(providerLabel('mock')).toBe('Mock (offline)');
    expect(providerLabel('custom')).toBe('custom');
  });

  it('maps source IDs', () => {
    expect(sourceLabel('s2')).toBe('S2');
    expect(sourceLabel('openalex')).toBe('OpenAlex');
    expect(sourceLabel('arxiv')).toBe('arXiv');
    expect(sourceLabel('other')).toBe('other');
  });

  it('splits model refs', () => {
    expect(shortModel('openrouter/anthropic/claude')).toBe('anthropic/claude');
    expect(shortModel('mock/echo')).toBe('echo');
    expect(shortModel()).toBe('No model');
    expect(providerOf('openrouter/anthropic/claude')).toBe('openrouter');
    expect(providerOf()).toBe('');
  });

  it('exposes status and document kind labels', () => {
    expect(STATUSES).toContain('reading');
    expect(STATUS_LABEL.cited).toBe('Cited');
    expect(KIND_LABEL.research_paper).toBe('Research paper');
  });
});

describe('paper helpers', () => {
  it('formats author lines with et al.', () => {
    expect(authorsLine(paper())).toBe('');
    expect(authorsLine(paper({ authors: [{ name: 'Ada' }, { name: 'Grace' }] }))).toBe('Ada, Grace');
    expect(
      authorsLine(paper({ authors: [{ name: 'A' }, { name: 'B' }, { name: 'C' }, { name: 'D' }, { name: 'E' }] })),
    ).toBe('A, B, C, D et al.');
  });

  it('detects the same paper by any strong identifier', () => {
    expect(samePaper(paper(), paper())).toBe(true);
    expect(samePaper(paper({ doi: '10.1/ABC' }), paper({ doi: '10.1/abc' }))).toBe(true);
    expect(samePaper(paper({ arxiv_id: '2401.00001' }), paper({ arxiv_id: '2401.00001' }))).toBe(true);
    expect(samePaper(paper({ s2_id: 'abc' }), paper({ s2_id: 'ABC' }))).toBe(true);
    expect(samePaper(paper({ openalex_id: 'W123' }), paper({ openalex_id: 'w123' }))).toBe(true);
    expect(samePaper(paper({ id: 'a', doi: '10.1/a' }), paper({ id: 'b', doi: '10.1/b' }))).toBe(false);
    expect(samePaper(paper({ id: 'a', doi: '' }), paper({ id: 'b', doi: '' }))).toBe(false);
  });
});

describe('toolResultStatus', () => {
  it('recognises failed calls by their stored text', () => {
    expect(toolResultStatus('Error: paper not found')).toBe('error');
    expect(toolResultStatus('{"note":"Error: in a quote"}')).toBe('done');
    expect(toolResultStatus('Errors.md (lines 1-2 of 2)')).toBe('done');
    expect(toolResultStatus('')).toBe('done');
  });
});

describe('citations', () => {
  const report: CitationReport = {
    papers: [
      { ref: 'arxiv:1', status: 'not_saved', lines: [1], differences: [{ line: 1, field: 'year', written: '2024', recorded: '2017' }] },
      { ref: 'arxiv:2', status: 'unknown', lines: [2] },
      { ref: 'arxiv:3', status: 'not_saved', lines: [3] },
      { ref: 'arxiv:4', status: 'saved', lines: [4] },
    ],
    unmatched: [{ text: 'Nobody et al., 2021', lines: [5] }],
    matched: 0,
    summary: { papers: 4, saved: 1, not_saved: 2, unknown: 1, differs: 1, unmatched: 1 },
  };

  it('lists each paper that needs attention once', () => {
    expect(citationGroups(report).map((g) => g.papers.map((p) => p.ref))).toEqual([['arxiv:1'], ['arxiv:2'], ['arxiv:3']]);
    expect(citationIssues(report)).toBe(4);
  });

  it('names lines', () => {
    expect(lineList([3])).toBe('line 3');
    expect(lineList([1, 2, 3, 4, 5, 6, 7])).toBe('lines 1, 2, 3, 4, 5 and 2 more');
  });
});
