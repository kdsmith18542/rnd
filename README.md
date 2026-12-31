# rnd — an R&D workbench for research-driven coding projects

[![CI](https://github.com/kdsmith18542/rnd/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/kdsmith18542/rnd/actions/workflows/ci.yml)
[![CodeQL](https://github.com/kdsmith18542/rnd/actions/workflows/codeql.yml/badge.svg?branch=main)](https://github.com/kdsmith18542/rnd/actions/workflows/codeql.yml)
[![Go Version](https://img.shields.io/github/go-mod/go-version/kdsmith18542/rnd)](go.mod)
[![License: Apache 2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Security Policy](https://img.shields.io/badge/Security-Policy-green.svg)](SECURITY.md)

`rnd` is a local-first tool for doing **literature-grounded R&D** on software
projects. It combines three things that normally live in separate tools:

1. **A free scholarly research layer** — Semantic Scholar, OpenAlex and arXiv
   behind one normalised, cached, rate-limited service.
2. **A CLI + MCP server for coding agents** — external harnesses (OpenCode,
   Claude Code, Codex, Goose, Cline, …) can search papers, follow citations,
   read open-access full text and record findings in a project research library.
3. **A GUI R&D workbench with a built-in analyst** — you pick a coding project
   and a cloud model (OpenCode Go, OpenRouter or MiMo Token Plan), and the
   analyst researches the question, compounds findings into the project library
   and writes **Markdown deliverables**: plans, engineering design documents,
   literature reviews and research papers. It **never edits code or runs shell
   commands**.

> **Platform:** Linux only for now (v0.1). Built with Go 1.26 (single static
> binary) and a React/TypeScript UI embedded in the binary.

---

## Quick start

Requirements: Go 1.26+, Node.js 20+ with npm (for building the UI), optionally
`pdftotext` (poppler-utils) for full-text extraction, `rg` (ripgrep) for faster
project search, and `git` for repository metadata.

```bash
make build            # builds web/ and embeds it into bin/rnd (static Linux binary)
./bin/rnd gui         # starts the local server and opens the workbench in your browser
```

`rnd gui` serves on `http://127.0.0.1:8765` by default and falls back to a free
port if 8765 is busy. It injects a per-run local API token into the UI page;
every `/api/*` request needs that token, and requests with an unknown `Host` or
a foreign `Origin` are refused, so web pages cannot drive the app (pass
`--allow-host NAME` when serving behind a reverse proxy). The token is not a
barrier against other programs on the same machine: they can load the UI page
and read it.

First steps in the GUI:

1. **Add a project** — the folder of the coding project you are doing R&D for.
   rnd reads its `AGENTS.md`, `README` and (read-only) files as context; it never
   modifies anything in the project unless you explicitly export a document.
2. **Open Settings** — add an API key for one or more cloud providers, and
   optionally a free Semantic Scholar API key.
3. **Research tab** — search papers across the three sources, inspect
   citations/references/related work, extract open-access full text, and save
   papers with statuses, tags and notes.
4. **Analyst tab** — start a session and ask for an investigation or a
   deliverable. The analyst calls the same research tools, saves papers and
   notes, and writes documents.
5. **Documents tab** — read, download, copy or **Export to project** (writes
   `<project>/rnd-docs/<filename>.md`).

For a no-key demo, enable the offline mock provider (Settings → Defaults →
"Enable the offline mock provider", or `RND_ENABLE_MOCK=1`). Models
`mock/echo` and `mock/analyst` exercise the full tool/document pipeline without
any network calls.

---

## Providers (cloud models for the analyst)

All three providers are called directly from rnd over OpenAI-compatible APIs.
Configure one or several; bring whichever keys or subscriptions you have.

| Provider | Key | Endpoint | Notes |
|---|---|---|---|
| **OpenCode Go** | personal API key from the OpenCode Console | `https://opencode.ai/inference/go/v1` | Sends `x-opencode-session` per conversation; `/v1/usage` exposes 5-hour, weekly and monthly limit meters in Settings |
| **OpenRouter** | `sk-or-v1-…` | `https://openrouter.ai/api/v1` | Model list is fetched live (tool-capable text models); `/credits` and `/key` populate usage meters |
| **MiMo Token Plan** | `tp-…` | `https://token-plan-sgp.xiaomimimo.com/v1` (or `-ams`, `-cn`) | Set the cluster base URL shown on your Token Plan page; extra model IDs can be added in Settings |

Keys are stored in `~/.config/rnd/config.json` with mode `0600` (or supplied
through environment variables, which override the file without being written to
it). The HTTP API never returns raw keys – only `*_set` flags and masked hints.

Environment overrides: `OPENCODE_API_KEY`, `OPENROUTER_API_KEY`, `MIMO_API_KEY`,
`RND_MIMO_BASE_URL`, `RND_OPENCODE_BASE_URL`, `RND_OPENROUTER_BASE_URL`,
`SEMANTIC_SCHOLAR_API_KEY` / `RND_S2_API_KEY`,
`OPENALEX_API_KEY` / `RND_OPENALEX_API_KEY`, `RND_OPENALEX_EMAIL` (Unpaywall),
`RND_DEFAULT_MODEL`, `RND_ENABLE_MOCK=1`, `RND_CONFIG_DIR`, `RND_DATA_DIR`,
`RND_DB`, `RND_CONFIG`. `RND_PROJECT` (project ID or path) picks the project
for CLI commands when `-p/--project` is omitted, and is the default project for
`rnd mcp`; otherwise the configured `default_project_id` or the current
directory is used.

---

## Research sources

| Source | Auth | What it provides |
|---|---|---|
| **Semantic Scholar Graph API** | optional free key | search, paper details, citations (with contexts), references, recommendations, TLDRs. Without a key the shared unauthenticated pool frequently returns HTTP 429; a free key raises your limit to 1 request/second |
| **OpenAlex** | optional free key, recommended | broad open metadata, abstract reconstruction, OA PDF links, citations/related works fallbacks. OpenAlex retired the `mailto` polite pool in February 2026; without a [free key](https://openalex.org/settings/api) only a small daily budget is available |
| **arXiv** | none | freshest preprints, PDFs |

Search merges and de-duplicates results by DOI / arXiv ID / S2 ID / OpenAlex ID
/ normalised title, re-ranks them with weighted reciprocal-rank scores and
warns (without failing) when one source is unavailable. Responses are cached in
SQLite (`search` 24 h, papers 7 d, citation lists 72 h); `--fresh` bypasses the
cache. Rate limits are enforced per source and **persisted in SQLite**, so
repeated CLI invocations (including agent scripts) share one pacing instead of
each starting with a fresh burst: S2 at 1 req/s with a key, arXiv at one
request per 3 s, OpenAlex at 10 req/s. Without an S2 key, each search makes a
single quick S2 attempt and falls back to the other sources immediately when it
is rate-limited. arXiv queries drop stopwords and fall back from a strict AND
to an OR form when the strict query has no hits. When a Semantic Scholar key is
configured it is preferred for citations/recommendations; otherwise OpenAlex
answers first and S2 is the fallback.

Full text: `research_fulltext` / `rnd pdf --text` downloads the open-access PDF
(the listed link first, then arXiv, OpenAlex and, when an email is set,
Unpaywall if that link does not yield a PDF), stores it under
`~/.local/share/rnd/`, extracts text with `pdftotext` and can return the
passages that best match a query.

---

## CLI

```bash
rnd search "speculative decoding" --source arxiv,openalex --limit 10 [--json] [--fresh]
rnd paper arxiv:2401.00001            # or DOI, OpenAlex W…, S2 hash, CorpusId, PMID, or a title query
rnd citations <ref> --limit 20 [--offset N]
rnd references <ref> --limit 20 [--offset N]
rnd recommend <ref> --limit 10
rnd pdf <ref> [-o out.pdf] [--text]
rnd project add <path> [--name N] | rnd project list | rnd project remove <id-or-path>
rnd library add <ref> -p <id|path> --status reading --tags "rag,memory" --note "why it matters"
rnd library list [-p <project>] [--status S] [--json] [--brief]
rnd library search <query...> [-p <project>] [--status S] [--tag T] [--limit 10] [--json] [--brief]
rnd library note <paper_id> "finding to remember"
rnd library remove <paper_id>
rnd doc list [-p <project>] [--kind K] [--json]
rnd doc search <query...> [-p <project>] [--kind K] [--limit 10] [--json]
rnd doc show <document-id> [--version N] [--json]  # print Markdown to stdout (alias: read, cat)
rnd doc history <document-id> [--json]            # earlier versions, kept on every revision
rnd doc restore <document-id> <version>           # make one current again (undoable)
rnd doc import brief.md --kind literature_review [--title T] [-p <project>]
rnd doc update <document-id> brief.md             # replace the text, keep the old version
rnd doc export <document-id> [-o out.md|-]        # default: <project>/rnd-docs/<filename>; - = stdout
rnd providers | rnd models [--provider P] | rnd usage
rnd config path | show | get <key> [--reveal] | set <key> <value> | clear-cache
rnd run [-p <path>] -m provider/model "Ask the analyst…"   # synchronous analyst in the terminal
rnd mcp [--project <id|path>]                              # MCP stdio server for agent harnesses
rnd serve [--port 8765] [--no-auth]                        # local API + UI server (no browser)
rnd gui [--port 8765] [--no-open]                          # same, opens the browser
```

`--json` output is machine-friendly JSON on stdout; warnings go to stderr.
Add `--brief` to trim it for agent harnesses: `rnd search`, `rnd paper`,
`rnd citations`, `rnd references`, `rnd recommend`, `rnd library list` and
`rnd library search` drop abstracts (and long author lists) and return flat,
compact records; `rnd library … --brief` also trims notes to 500 characters.
`rnd doc list/search` accept `--kind` (`research_paper`, `design_doc`, `plan`,
`literature_review`, `memo`, plus aliases like `review`). Blank, stopword-only
or punctuation-only search queries are rejected with an explicit error.
`rnd search` with no `--source` queries all three sources.

### Using rnd from coding agent harnesses

`rnd mcp` is a stdio MCP server (newline-delimited JSON-RPC 2.0) exposing:

`search_papers`, `get_paper`, `get_citations`, `get_references`,
`get_recommendations`, `get_fulltext`, `save_to_library`, `list_library`,
`search_library`, `add_library_note`, `list_documents`, `search_documents`,
`get_document`.

Register it with your harness, for example in OpenCode:

```bash
opencode mcp add rnd --global -- rnd mcp
```

The default project for library and document tools is the directory the server
is started in; pass `--project` to pin one, and include `"project"` in a tool
call to override it. Any MCP client can launch `rnd mcp`; harnesses that only
shell out can use the CLI directly: set `RND_PROJECT` (or pass `-p`) once,
prefer `--json --brief` for lists/searches to keep tool output small, use
`rnd doc search` + `rnd doc show <id>` to recall prior deliverables, and
`rnd library search --json --brief` to search saved papers and notes without
loading the whole library. Make sure `rnd` is on the harness's `PATH`
(e.g. `make install`).

---

## The built-in R&D analyst

The Analyst tab (and `rnd run`) drives a tool-calling loop against the provider
and model you pick. Its system prompt and tool set are deliberately scoped to
**research and design**:

| Tool group | Tools |
|---|---|
| Scholarly research | `research_search`, `research_paper`, `research_citations`, `research_references`, `research_recommend`, `research_fulltext` |
| Compounding memory | `library_save`, `library_list`, `library_search`, `library_note` (persistent per-project papers, statuses, tags, notes; SQLite FTS5 full-text search) |
| Read-only project context | `project_files`, `project_read`, `project_search` (confined to the project root; heavy/build dirs skipped) |
| Deliverables | `write_document`, `read_document`, `list_documents`, `search_documents` — Markdown documents of kind `research_paper`, `design_doc`, `plan`, `literature_review`, `memo` |

There are **no shell or code-editing tools**. Documents live in rnd's SQLite
database (not in the project folder) until you export them. Every revision keeps
the previous version, which you can read and restore from the Documents tab or
with `rnd doc history`; deleting a document deletes its history. The project's
README/AGENTS.md, library and documents are part of every session, so research
compounds across sessions. SQLite FTS5 indexes library titles, abstracts,
TLDRs, tags and notes plus document titles and content: the system prompt
surfaces saved papers and documents **matching the latest user request** first
(then recent additions) instead of always listing the newest 30/15, and
`library_search` / `search_documents` (CLI, MCP and GUI too) retrieve older
material by full text without pulling the whole library into context. Papers
matching every query term rank first, followed by remaining any-term matches
in bm25 relevance order.
Conversations are compacted automatically as they approach the model's context
window. Streaming text, reasoning, tool activity, usage and document updates
arrive in the GUI over SSE.

HTTPS details: streaming SSE is used for chat completions, with graceful retry
without `stream_options` and a fallback for non-streaming JSON responses. An
interrupted run leaves the prompt in history; the Stop button cancels the
in-flight request.

---

## Architecture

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

Data locations (Linux):

- Config: `~/.config/rnd/config.json` (0600)
- Data: `~/.local/share/rnd/` — `rnd.db` (SQLite, WAL), `pdfs/`, `fulltext/`

Default secret-free HTTP API surface (all under `/api/`, bearer token required):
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

---

## Development

```bash
make build          # UI + release binary -> bin/rnd
make build-dev      # Go only (no embedded UI; serves a placeholder page)
make test           # go test ./...
make vet            # go vet ./...
make install        # build + install to ~/.local/bin/rnd
```

Frontend dev loop: run `./bin/rnd serve --no-auth --port 8765` in one terminal
and `cd web && npm run dev` in another (Vite proxies `/api` to port 8765). The
production bundle is written to `internal/webui/dist/` and embedded with the
`release` build tag (`internal/webui/embed_release.go`); a normal `go build`
uses `embed_default.go` so tests and CLI/API development work without Node.

Tests cover identifier normalisation, store/paper alias merging and library
docs, SQLite FTS5 library/document search (incremental reindex, backfill,
project isolation), research merging/caching/fallbacks with fake source
servers, the OpenAI-compatible streaming client (tool calls, reasoning, retries,
error envelopes), the analyst loop (documents, research and search tools,
query-relevant system prompt selection, read-only confinement, compaction,
interruption), the CLI (`doc show`, stdout export, `--brief` JSON, kind/status
filters, query validation, `RND_PROJECT` precedence), the MCP protocol
(including search tools), and the HTTP API (auth, masking, projects,
library/document search, documents, sessions with the offline mock provider,
SSE).

### Research data and repository hygiene

`rnd` keeps runtime state outside the repository (`~/.config/rnd` for
configuration, `~/.local/share/rnd` for SQLite and cached full text) and only
writes into a project when you explicitly export a document
(`<project>/rnd-docs/`). This repository ignores `rnd-docs/`, the local-only
`private/` directory, SQLite databases, and `.env*` files. Keep API keys in
environment variables or `~/.config/rnd/config.json` (mode `0600`); never commit
them or generated research data.

---

## Related projects

Most individual components already exist as open source projects:

- **Research CLI/MCP for agents:** [openags/paper-search-mcp](https://github.com/openags/paper-search-mcp)
  (MCP + CLI + skill, 20+ sources), [MCPServings/paper-mcp](https://github.com/MCPServings/paper-mcp)
  (multi-source fusion), [ourresearch/openalex-mcp-server](https://github.com/ourresearch/openalex-mcp-server),
  several Semantic Scholar/arXiv MCP servers.
- **GUI coding agents (multi-provider, MCP):** [OpenCode Desktop](https://opencode.ai/desktop),
  [Goose](https://github.com/aaif-goose/goose), [Cline](https://github.com/cline/cline),
  [Kilo Code](https://github.com/Kilo-Org/kilocode), [OpenHands](https://github.com/OpenHands/OpenHands).
- **Research notebook GUIs:** Open Notebook, SurfSense, Zotero.

`rnd` is not a coding agent. It exists for the combined workflow those tools do
not ship as one app: project-scoped research library + notes shared between a
CLI/MCP layer and a GUI analyst, direct OpenCode Go / OpenRouter / MiMo Token
Plan support with quota meters, and deliverables-only document authoring with
no code-editing capability.

---

## Limitations & roadmap

- Linux only; the UI is designed for desktop browser widths (it adapts down to
  narrow windows).
- Semantic Scholar citations/recommendations need a free API key for reliable
  use (OpenAlex fallbacks are used otherwise).
- MiMo Token Plan usage is shown in MiMo's console, not fetched by rnd.
- No GitHub integration yet. Planned next: import repo metadata and issues as
  read-only project context, and link documents to issues/PRs.
- Possible later work: BibTeX export, Zotero import, PDF annotation, additional
  sources (PubMed/Europe PMC, Crossref, Hugging Face), multi-user/remote mode.

---

## License

Released under the [Apache License, Version 2.0](LICENSE). See [NOTICE](NOTICE)
for copyright information.
