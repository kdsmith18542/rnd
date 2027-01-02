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
│ research    Semantic Scholar · OpenAlex · arXiv · Crossref · PubMed · DBLP · HF  │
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

| | Linux | macOS | Windows |
|---|---|---|---|
| Config (mode `0600`) | `~/.config/rnd/config.json` | `~/Library/Application Support/rnd/config.json` | `%AppData%\rnd\config.json` |
| Data | `~/.local/share/rnd/` | `~/Library/Application Support/rnd/` | `%LocalAppData%\rnd\` |

The data directory holds `rnd.db` (SQLite, WAL mode), `pdfs/` and `fulltext/`.
`XDG_DATA_HOME` is respected on Linux and macOS, and `XDG_CONFIG_HOME` on Linux.

`RND_CONFIG_DIR`, `RND_DATA_DIR`, `RND_CONFIG` and `RND_DB` override these paths.

## Local HTTP API

The server binds to `127.0.0.1` by default. `/api/*` requires a per-run bearer
token (or `?token=` for SSE and downloads) unless `--no-auth` is passed. rnd prints
links of the form `http://127.0.0.1:8765/#code=<code>`. Each code works once:
`POST /api/auth/redeem` with `{"code": "<code>"}` returns `{"token": "..."}`, which
the web UI keeps in the browser's local storage. Requests with an
unrecognized `Host` or foreign `Origin` are rejected.

Responses never contain raw API keys. `PUT /api/config` refuses to change a
provider's base URL while a key is saved for it, unless the request also sets that
key or both addresses belong to the provider. If the key comes from an environment
variable, the base URL must too.

`POST /api/documents/{id}/export` answers `409` when the exported file was edited in
the project. Send `{"overwrite": true}` to replace it.

`PATCH /api/documents/{id}` changes any of `title`, `kind` and `content`; omitted
fields keep their value. An edit that changes one of them keeps the previous state
as a version, just like an analyst revision or `rnd doc update`.

| Area | Endpoints |
|---|---|
| Sign-in | `POST /api/auth/redeem` (no token needed) |
| Status and settings | `GET /api/health`, `GET\|PUT /api/config`, `GET /api/providers`, `GET /api/models`, `GET /api/usage` |
| Projects | `GET\|POST /api/projects`, `PATCH\|DELETE /api/projects/{id}`, `GET /api/projects/{id}/git` |
| Research | `GET /api/research/{search,paper,citations,references,recommend}`, `POST /api/research/fulltext` |
| Library | `GET\|POST\|PATCH\|DELETE /api/projects/{id}/library` (`?q=` searches full text), `GET /api/projects/{id}/library/export`, `POST /api/projects/{id}/library/notes` |
| Documents | `GET /api/projects/{id}/documents` (`?q=` searches full text), `GET\|PATCH\|DELETE /api/documents/{id}`, `GET /api/documents/{id}/download`, `GET /api/documents/{id}/citations`, `GET\|POST /api/documents/{id}/bibliography`, `POST /api/documents/{id}/export` |
| Document versions | `GET /api/documents/{id}/versions`, `GET /api/documents/{id}/versions/{n}`, `POST /api/documents/{id}/versions/{n}/restore` |
| Sessions | `GET\|POST /api/projects/{id}/sessions`, `GET\|PATCH\|DELETE /api/sessions/{id}`, `POST /api/sessions/{id}/{prompt,interrupt}` |
| Events | `GET /api/events` (SSE) |

## Web security headers

HTML responses carry a Content-Security-Policy (`default-src 'self'`; no inline
scripts; inline styles are allowed for the React UI), plus `X-Content-Type-Options: nosniff`,
`Referrer-Policy: no-referrer`, `X-Frame-Options: DENY`,
`Cross-Origin-Opener-Policy: same-origin`,
`Cross-Origin-Resource-Policy: same-origin` and a restrictive
`Permissions-Policy`.
