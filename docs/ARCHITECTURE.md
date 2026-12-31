# Architecture

```
┌──────────────────────────── GUI (React/TS, embedded) ───────────────────────────┐
│  Sidebar: projects      Research: search · library · paper detail · notes       │
│                         Analyst: sessions · streaming chat · tool cards         │
│                         Documents: deliverables · Markdown reader · export      │
└───────────────────────────────────┬──────────────────────────────────────────────┘
                                    │ localhost HTTP + SSE, per-run bearer token
┌───────────────────────────────────▼──────────────────────────────────────────────┐
│ Go core — one static binary (cmd/rnd + internal/*)                                │
│                                                                                  │
│  internal/research   Semantic Scholar · OpenAlex · arXiv · OpenAlex fallbacks    │
│                      merge/dedupe · rate limits · retry/backoff · SQLite cache   │
│  internal/llm        OpenAI-compatible SSE client · providers · model catalog    │
│                      usage meters · offline mock provider                         │
│  internal/agent      analyst loop · tools · compaction · system prompt builder   │
│  internal/mcp        MCP stdio server for external agent harnesses               │
│  internal/server     HTTP API, SSE hub, static assets, token auth, export        │
│  internal/store      SQLite (papers, aliases, cache, projects, library, notes,   │
│                      sessions, messages, documents, FTS5 search indexes)         │
│  internal/cli        cobra commands                                               │
└───────────┬──────────────────────────────────────────────────────┬───────────────┘
            │ OpenAI-compatible streaming APIs                     │ MCP stdio / CLI
   OpenCode Go · OpenRouter · MiMo Token Plan              OpenCode, Claude Code, Codex, …
```

## Data locations (Linux)

- Config: `~/.config/rnd/config.json` (mode `0600`)
- Data: `~/.local/share/rnd/` — `rnd.db` (SQLite, WAL), `pdfs/`, `fulltext/`

`RND_CONFIG_DIR`, `RND_DATA_DIR`, `RND_CONFIG` and `RND_DB` override these paths.

## Local HTTP API

The server binds to `127.0.0.1` by default. `/api/*` requires a per-run bearer
token (or `?token=` for SSE) unless `--no-auth` is passed. Requests with an
unrecognised `Host` or foreign `Origin` are rejected.

Default secret-free HTTP API surface:

`GET /api/health`, `GET|PUT /api/config`, `GET /api/providers`, `GET /api/models`,
`GET /api/usage`, `GET|POST /api/projects`, `PATCH|DELETE /api/projects/{id}`,
`GET /api/projects/{id}/git`, `GET /api/research/{search,paper,citations,references,recommend}`,
`POST /api/research/fulltext`, `GET|POST|PATCH|DELETE /api/projects/{id}/library`
(`?q=` runs full-text library search), `POST /api/projects/{id}/library/notes`,
`GET /api/projects/{id}/documents` (`?q=` runs full-text document search with
snippets), `GET|DELETE /api/documents/{id}`, `GET /api/documents/{id}/versions[/{n}]`,
`POST /api/documents/{id}/versions/{n}/restore`, `POST /api/documents/{id}/export`,
`GET /api/documents/{id}/download`, `GET|POST /api/projects/{id}/sessions`,
`GET|PATCH|DELETE /api/sessions/{id}`, `POST /api/sessions/{id}/{prompt,interrupt}`,
`GET /api/events` (SSE).

## Web security headers

HTML responses carry a per-response nonce-based Content-Security-Policy
(`default-src 'self'`; the bootstrap token script uses the nonce; inline styles
are allowed for the React UI), plus `X-Content-Type-Options: nosniff`,
`Referrer-Policy: no-referrer`, `X-Frame-Options: DENY`,
`Cross-Origin-Opener-Policy: same-origin`,
`Cross-Origin-Resource-Policy: same-origin` and a restrictive
`Permissions-Policy`.
