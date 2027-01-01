# Architecture

```
┌──────────────────────── GUI (React/TypeScript, embedded) ────────────────────────┐
│ Sidebar     projects                                                             │
│ Research    search · library · paper detail · notes                              │
│ Analyst     sessions · streaming chat · tool cards                               │
│ Documents   deliverables · Markdown reader · export                              │
└────────────────────────────────────────┬─────────────────────────────────────────┘
                                         │ localhost HTTP + SSE, per-run bearer token
┌────────────────────────────────────────▼─────────────────────────────────────────┐
│ Go core: one static binary (cmd/rnd + internal/*)                                │
│                                                                                  │
│ research    Semantic Scholar · OpenAlex · arXiv · Unpaywall fallback             │
│             merge/dedupe · rate limits · retry/backoff · SQLite cache            │
│ llm         OpenAI-compatible SSE client · providers · model catalog             │
│             usage meters · offline mock provider                                 │
│ agent       analyst loop · tools · compaction · system prompt builder            │
│ github      read-only GitHub client for project context                          │
│ source      linked folders: change detection, passages, secret-file rules        │
│ mcp         MCP stdio server for external agent harnesses                        │
│ server      HTTP API · SSE · static assets · token auth · export                 │
│ store       SQLite: papers, cache, projects, library, notes, sessions,           │
│             messages, documents, FTS5 search indexes                             │
│ cite        BibTeX and RIS export                                                │
│ cli         command-line interface                                               │
└──────────────────┬────────────────────────────────────────┬──────────────────────┘
                   │ OpenAI-compatible streaming APIs       │ MCP stdio / CLI
   OpenCode Go · OpenRouter · MiMo Token Plan         OpenCode, Claude Code, Codex, …
```

## Data locations

| | Linux | macOS |
|---|---|---|
| Config (mode `0600`) | `~/.config/rnd/config.json` | `~/Library/Application Support/rnd/config.json` |
| Data | `~/.local/share/rnd/` | `~/.local/share/rnd/` |

The data directory holds `rnd.db` (SQLite, WAL mode), `pdfs/` and `fulltext/`.
`XDG_DATA_HOME` is respected on both systems, and `XDG_CONFIG_HOME` on Linux.

`RND_CONFIG_DIR`, `RND_DATA_DIR`, `RND_CONFIG` and `RND_DB` override these paths.

## Local HTTP API

The server binds to `127.0.0.1` by default. `/api/*` requires a per-run bearer
token (or `?token=` for SSE) unless `--no-auth` is passed. Requests with an
unrecognized `Host` or foreign `Origin` are rejected.

Responses never contain raw API keys.

| Area | Endpoints |
|---|---|
| Status and settings | `GET /api/health`, `GET\|PUT /api/config`, `GET /api/providers`, `GET /api/models`, `GET /api/usage` |
| Projects | `GET\|POST /api/projects`, `PATCH\|DELETE /api/projects/{id}`, `GET /api/projects/{id}/git` |
| Research | `GET /api/research/{search,paper,citations,references,recommend}`, `POST /api/research/fulltext` |
| Library | `GET\|POST\|PATCH\|DELETE /api/projects/{id}/library` (`?q=` searches full text), `GET /api/projects/{id}/library/export`, `POST /api/projects/{id}/library/notes` |
| Documents | `GET /api/projects/{id}/documents` (`?q=` searches full text), `GET\|DELETE /api/documents/{id}`, `GET /api/documents/{id}/download`, `POST /api/documents/{id}/export` |
| Document versions | `GET /api/documents/{id}/versions`, `GET /api/documents/{id}/versions/{n}`, `POST /api/documents/{id}/versions/{n}/restore` |
| Sessions | `GET\|POST /api/projects/{id}/sessions`, `GET\|PATCH\|DELETE /api/sessions/{id}`, `POST /api/sessions/{id}/{prompt,interrupt}` |
| Events | `GET /api/events` (SSE) |

## Web security headers

HTML responses carry a per-response nonce-based Content-Security-Policy
(`default-src 'self'`; the bootstrap token script uses the nonce; inline styles
are allowed for the React UI), plus `X-Content-Type-Options: nosniff`,
`Referrer-Policy: no-referrer`, `X-Frame-Options: DENY`,
`Cross-Origin-Opener-Policy: same-origin`,
`Cross-Origin-Resource-Policy: same-origin` and a restrictive
`Permissions-Policy`.
