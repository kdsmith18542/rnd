const STORAGE_KEY = 'rnd.token';

let token = '';

/** API token of this browser ('' before sign-in and when the server runs with --no-auth). */
export function authToken(): string {
  return token;
}

function codeInURL(): string {
  return new URLSearchParams(window.location.hash.slice(1)).get('code') || '';
}

/**
 * Loads the token saved in this browser. When the page was opened from an access
 * link, exchanges the link's one-time code for the token first.
 */
export async function initAuth(): Promise<void> {
  token = window.localStorage.getItem(STORAGE_KEY) || '';
  // Pasting a new link into an open tab only changes the fragment.
  window.addEventListener('hashchange', () => {
    if (codeInURL()) window.location.reload();
  });
  const code = codeInURL();
  if (!code) return;
  window.history.replaceState(null, '', window.location.pathname + window.location.search);
  try {
    const res = await fetch('/api/auth/redeem', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ code }),
    });
    if (!res.ok) return; // a used link; the saved token may still be valid
    const data = (await res.json()) as { token: string };
    token = data.token;
    window.localStorage.setItem(STORAGE_KEY, token);
  } catch {
    /* the app reports an unreachable server itself */
  }
}
