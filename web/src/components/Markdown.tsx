import { useMemo } from 'react';
import { marked } from 'marked';
import DOMPurify from 'dompurify';

let hookInstalled = false;
function ensureHook() {
  if (hookInstalled) return;
  hookInstalled = true;
  DOMPurify.addHook('afterSanitizeAttributes', (node) => {
    if (node.tagName === 'A') {
      const el = node as Element;
      const href = el.getAttribute('href') || '';
      if (href.startsWith('http://') || href.startsWith('https://') || href.startsWith('mailto:')) {
        el.setAttribute('target', '_blank');
        el.setAttribute('rel', 'noopener noreferrer');
      }
    }
  });
}

// Documents and replies must not restyle the page around them.
const SANITIZE = { FORBID_TAGS: ['style'], FORBID_ATTR: ['style'] };

marked.setOptions({ gfm: true, breaks: true });

export default function Markdown({ text, className = '' }: { text: string; className?: string }) {
  const html = useMemo(() => {
    ensureHook();
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    const raw = marked.parse(text || '', { async: false }) as any as string;
    return DOMPurify.sanitize(raw, SANITIZE);
  }, [text]);
  return <div className={`md ${className}`} dangerouslySetInnerHTML={{ __html: html }} />;
}
