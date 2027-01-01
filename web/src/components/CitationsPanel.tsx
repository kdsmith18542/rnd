import { useState } from 'react';
import { AlertTriangle, BookmarkPlus, Check, Loader2 } from 'lucide-react';
import type { CitationReport, CitedPaper } from '../types';
import { citationGroups, lineList } from '../utils';

interface Props {
  report: CitationReport;
  onSave: (ref: string) => Promise<void>;
}

/** What needs attention in a document's citations. */
export default function CitationsPanel({ report, onSave }: Props) {
  const [saving, setSaving] = useState('');
  const groups = citationGroups(report);
  const { papers, saved } = report.summary;

  async function save(p: CitedPaper) {
    setSaving(p.ref);
    try {
      await onSave(p.ref);
    } finally {
      setSaving('');
    }
  }

  return (
    <section className="citations-panel" aria-label="Citation check">
      <p className="citations-summary">
        {papers > 0 ? `${saved} of ${papers} cited paper${papers === 1 ? '' : 's'} with an identifier ${saved === 1 ? 'is' : 'are'} in the library.` : 'No papers are cited by identifier.'}{' '}
        <span className="faint">
          This compares citations with what rnd has stored. It does not show whether a paper supports the text.
        </span>
      </p>
      {groups.length === 0 && report.unmatched.length === 0 ? (
        <p className="citations-ok"><Check size={14} /> Nothing needs attention.</p>
      ) : null}
      {groups.map((g) => (
        <div key={g.title} className="citations-group">
          <h3>{g.title}</h3>
          <ul>
            {g.papers.map((p) => (
              <li key={p.ref}>
                <div className="citation-main">
                  <span className="mono">{p.ref}</span> <span className="faint">{lineList(p.lines)}</span>
                  {p.title ? <div>{p.title}{p.author_year ? <span className="faint"> ({p.author_year})</span> : null}</div> : null}
                  {(p.differences || []).map((d) => (
                    <div key={`${d.field}-${d.line}-${d.written}`} className="citation-difference">
                      <AlertTriangle size={13} />
                      <span>Line {d.line}, {d.field}: “{d.written}”, but the record says “{d.recorded}”</span>
                    </div>
                  ))}
                </div>
                {p.status === 'saved' ? null : (
                  <button
                    className="btn btn-sm"
                    onClick={() => void save(p)}
                    disabled={saving !== ''}
                    title={p.status === 'unknown' ? 'Look this identifier up online and save the paper to the library' : 'Save this paper to the library'}
                  >
                    {saving === p.ref ? <Loader2 size={14} className="spin" /> : <BookmarkPlus size={14} />}{' '}
                    {p.status === 'unknown' ? 'Look up and save' : 'Save'}
                  </button>
                )}
              </li>
            ))}
          </ul>
        </div>
      ))}
      {report.unmatched.length > 0 ? (
        <div className="citations-group">
          <h3>No identifier, and no matching paper found</h3>
          <ul>
            {report.unmatched.map((u) => (
              <li key={u.text}>
                <div className="citation-main">{u.text} <span className="faint">{lineList(u.lines)}</span></div>
              </li>
            ))}
          </ul>
        </div>
      ) : null}
    </section>
  );
}
