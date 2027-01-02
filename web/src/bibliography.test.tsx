import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import BibliographyPanel from './components/BibliographyPanel';
import type { Bibliography } from './types';

const render = (bib: Bibliography, inserting = false) =>
  renderToStaticMarkup(<BibliographyPanel bib={bib} inserting={inserting} onInsert={() => {}} />);

describe('BibliographyPanel', () => {
  it('lists generated references and unresolved citations', () => {
    const html = render({
      entries: [
        {
          paper_id: 'arxiv:1706.03762',
          ref: 'arxiv:1706.03762',
          title: 'Attention Is All You Need',
          text: 'Ashish Vaswani (2017). Attention Is All You Need. arXiv. https://arxiv.org/abs/1706.03762',
        },
      ],
      unresolved: ['arxiv:2499.99999'],
    });
    expect(html).toContain('1 reference generated');
    expect(html).toContain('Ashish Vaswani (2017). Attention Is All You Need.');
    expect(html).toContain('Unresolved citations');
    expect(html).toContain('arxiv:2499.99999');
    expect(html).toContain('Insert into document');
  });

  it('disables insertion when nothing could be resolved', () => {
    const html = render({ entries: [], unresolved: ['Missing et al., 2020'] });
    expect(html).toContain('No cited papers could be resolved.');
    expect(html).toContain('Nothing to insert');
    expect(html).toMatch(/<button[^>]*disabled/);
  });
});
