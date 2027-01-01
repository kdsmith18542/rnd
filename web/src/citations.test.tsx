import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import CitationsPanel from './components/CitationsPanel';
import type { CitationReport } from './types';

const clean: CitationReport = {
  papers: [{ ref: 'arxiv:1706.03762', status: 'saved', lines: [3], title: 'Attention Is All You Need' }],
  unmatched: [],
  matched: 0,
  summary: { papers: 1, saved: 1, not_saved: 0, unknown: 0, differs: 0, unmatched: 0 },
};

const render = (report: CitationReport) => renderToStaticMarkup(<CitationsPanel report={report} onSave={async () => {}} />);

describe('CitationsPanel', () => {
  it('says when nothing needs attention', () => {
    const html = render(clean);
    expect(html).toContain('1 of 1 cited paper with an identifier is in the library.');
    expect(html).toContain('Nothing needs attention.');
  });

  it('shows what differs and offers to look up unknown papers', () => {
    const html = render({
      ...clean,
      papers: [
        { ...clean.papers[0], differences: [{ line: 3, field: 'author', written: 'Smith et al.', recorded: 'Ashish Vaswani' }] },
        { ref: 'arxiv:2499.99999', status: 'unknown', lines: [5, 9] },
      ],
      unmatched: [{ text: '<b>Nobody</b> et al., 2021', lines: [7] }],
      summary: { papers: 2, saved: 1, not_saved: 0, unknown: 1, differs: 1, unmatched: 1 },
    });
    expect(html).toContain('Line 3, author: “Smith et al.”, but the record says “Ashish Vaswani”');
    expect(html).toContain('lines 5, 9');
    expect(html.match(/<button/g)).toHaveLength(1);
    expect(html).toContain('Look up and save');
    expect(html).toContain('&lt;b&gt;Nobody');
  });
});
