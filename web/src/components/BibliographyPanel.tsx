import { BookPlus, Loader2 } from 'lucide-react';
import type { Bibliography } from '../types';

interface Props {
  bib: Bibliography;
  inserting: boolean;
  onInsert: () => void;
}

/** Preview of references generated from a document's citations. */
export default function BibliographyPanel({ bib, inserting, onInsert }: Props) {
  const entries = bib.entries || [];
  const unresolved = bib.unresolved || [];
  return (
    <section className="citations-panel bibliography-panel" aria-label="Bibliography">
      <p className="citations-summary">
        {entries.length > 0
          ? `${entries.length} reference${entries.length === 1 ? '' : 's'} generated from the papers this document cites.`
          : 'No cited papers could be resolved.'}{' '}
        <span className="faint">
          Uses stored records only. Inserting replaces or appends the References section and keeps the previous version.
        </span>
      </p>
      {entries.length > 0 ? (
        <ol className="bibliography-list">
          {entries.map((e) => (
            <li key={e.paper_id || e.text}>{e.text}</li>
          ))}
        </ol>
      ) : null}
      {unresolved.length > 0 ? (
        <div className="citations-group">
          <h3>Unresolved citations (left out)</h3>
          <ul>
            {unresolved.map((u, i) => (
              <li key={`${u}-${i}`}>
                <div className="citation-main mono">{u}</div>
              </li>
            ))}
          </ul>
        </div>
      ) : null}
      <div className="bibliography-actions">
        <button
          className="btn btn-primary btn-sm"
          onClick={onInsert}
          disabled={inserting || entries.length === 0}
          title="Insert or replace the document's References section"
        >
          {inserting ? <Loader2 size={14} className="spin" /> : <BookPlus size={14} />}{' '}
          {entries.length === 0 ? 'Nothing to insert' : 'Insert into document'}
        </button>
      </div>
    </section>
  );
}
