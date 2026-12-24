import { authHeaders } from './api';
import type { RndEvent } from './types';

type Listener = (ev: RndEvent) => void;

const listeners = new Set<Listener>();
let started = false;

function dispatch(ev: RndEvent) {
  listeners.forEach((fn) => {
    try {
      fn(ev);
    } catch (err) {
      console.error('event handler failed', err);
    }
  });
}

async function loop(signal: AbortSignal) {
  while (!signal.aborted) {
    try {
      const res = await fetch('/api/events', {
        headers: { Accept: 'text/event-stream', ...authHeaders() },
        cache: 'no-store',
        signal,
      });
      if (!res.ok || !res.body) throw new Error(`event stream failed (${res.status})`);
      const reader = res.body.getReader();
      const decoder = new TextDecoder();
      let buf = '';
      while (!signal.aborted) {
        const { value, done } = await reader.read();
        if (done) break;
        buf += decoder.decode(value, { stream: true });
        let idx: number;
        while ((idx = buf.indexOf('\n\n')) >= 0) {
          const block = buf.slice(0, idx);
          buf = buf.slice(idx + 2);
          let data = '';
          for (const line of block.split('\n')) {
            if (line.startsWith('data:')) data += line.slice(5).trimStart();
          }
          if (!data) continue;
          try {
            dispatch(JSON.parse(data) as RndEvent);
          } catch {
            /* ignore malformed event */
          }
        }
      }
    } catch {
      if (signal.aborted) break;
    }
    // Reconnect after a short delay.
    await new Promise<void>((resolve) => {
      const t = setTimeout(resolve, 1500);
      signal.addEventListener('abort', () => {
        clearTimeout(t);
        resolve();
      });
    });
  }
}

/** Subscribes to the server-sent event stream. Returns an unsubscribe function. */
export function onRndEvent(fn: Listener): () => void {
  listeners.add(fn);
  if (!started) {
    started = true;
    const ac = new AbortController();
    void loop(ac.signal);
  }
  return () => {
    listeners.delete(fn);
  };
}
