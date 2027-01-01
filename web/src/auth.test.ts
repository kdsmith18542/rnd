import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

function setup(hash: string, saved = '') {
  const store = new Map<string, string>(saved ? [['rnd.token', saved]] : []);
  const listeners: Record<string, () => void> = {};
  const win = {
    location: { hash, pathname: '/', search: '', reload: vi.fn() },
    history: { replaceState: vi.fn() },
    localStorage: { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => store.set(k, v) },
    addEventListener: (type: string, fn: () => void) => {
      listeners[type] = fn;
    },
  };
  vi.stubGlobal('window', win);
  return { win, store, listeners };
}

describe('initAuth', () => {
  beforeEach(() => vi.resetModules());
  afterEach(() => vi.unstubAllGlobals());

  it('exchanges the code of an access link and removes it from the address', async () => {
    const { win, store } = setup('#code=abc');
    const fetchMock = vi.fn(async () => new Response(JSON.stringify({ token: 'fresh' })));
    vi.stubGlobal('fetch', fetchMock);
    const auth = await import('./auth');
    await auth.initAuth();
    expect(fetchMock).toHaveBeenCalledWith('/api/auth/redeem', expect.objectContaining({ method: 'POST', body: '{"code":"abc"}' }));
    expect(auth.authToken()).toBe('fresh');
    expect(store.get('rnd.token')).toBe('fresh');
    expect(win.history.replaceState).toHaveBeenCalledWith(null, '', '/');
    const { apiURL, authHeaders } = await import('./api');
    expect(authHeaders()).toEqual({ Authorization: 'Bearer fresh' });
    expect(apiURL('/x?a=1')).toBe('/x?a=1&token=fresh');
  });

  it('keeps the saved token when the link was already used', async () => {
    setup('#code=old', 'saved');
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 401 })));
    const auth = await import('./auth');
    await auth.initAuth();
    expect(auth.authToken()).toBe('saved');
  });

  it('uses the saved token without a request, and reloads when a link is pasted', async () => {
    const { win, listeners } = setup('', 'saved');
    const fetchMock = vi.fn();
    vi.stubGlobal('fetch', fetchMock);
    const auth = await import('./auth');
    await auth.initAuth();
    expect(fetchMock).not.toHaveBeenCalled();
    expect(auth.authToken()).toBe('saved');
    win.location.hash = '#code=new';
    listeners.hashchange();
    expect(win.location.reload).toHaveBeenCalled();
  });
});
