# Development

See [CONTRIBUTING.md](../CONTRIBUTING.md) for the contribution workflow, branch
policy and coding guidelines.

## Build commands

```bash
make build          # UI + release binary for the host OS -> bin/rnd
make build-dev      # Go only (no embedded UI; serves a placeholder page)
make test           # go test ./...
make vet            # go vet ./...
make install        # build + install to ~/.local/bin/rnd
```

Requirements: Go 1.26+, Node.js 22+ with npm. Optional: `pdftotext`
(poppler-utils), `rg` (ripgrep), `git`.

`make build` builds the production UI bundle into `internal/webui/dist/` and
embeds it with the `release` build tag (`internal/webui/embed_release.go`). A
normal `go build` uses `embed_default.go`, so tests and CLI/API development work
without Node. A plain `go install` therefore produces a binary with the
placeholder UI; use a release artifact or `make build` for the embedded UI.

## Frontend dev loop

Run the API server and Vite in separate terminals:

```bash
./bin/rnd serve --no-auth --port 8765
cd web && npm ci && npm run dev
```

Vite proxies `/api` to port 8765. Frontend checks:

```bash
cd web
npm run lint        # oxlint
npm test            # vitest
npm run build       # tsc --noEmit + vite build
```

## Test coverage

Tests cover identifier normalisation, store/paper alias merging and library
docs, SQLite FTS5 library/document search (incremental reindex, backfill,
project isolation), research merging/caching/fallbacks with fake source
servers, the OpenAI-compatible streaming client (tool calls, reasoning, retries,
error envelopes), the analyst loop (documents, research and search tools,
query-relevant system prompt selection, read-only confinement, compaction,
interruption), configuration and permissions, the events hub, fuzz targets for
identifier normalisation and Origin checks, BibTeX/RIS citation export,
full-text library indexing and schema migration, page-aware excerpts, the
read-only GitHub project-context client and agent tools (fake GitHub API
server), the CLI (`doc show`, stdout export, `--brief` JSON, kind/status
filters, query validation, `RND_PROJECT` precedence, `doctor`,
`backup`/`restore`, library export), the MCP protocol (including search tools),
and the HTTP API (auth,
security headers/CSP, masking, projects, library/document search and export,
documents, sessions with the offline mock provider, SSE).

## Research data and repository hygiene

`rnd` keeps runtime state outside the repository (`~/.config/rnd` for
configuration, `~/.local/share/rnd` for SQLite and cached full text) and only
writes into a project when you explicitly export a document
(`<project>/rnd-docs/`). This repository ignores `rnd-docs/`, the local-only
`private/` directory, SQLite databases, and `.env*` files. Keep API keys in
environment variables or `~/.config/rnd/config.json` (mode `0600`); never commit
them or generated research data.

## Third-party notices

`THIRD_PARTY_NOTICES.md` reproduces the license texts of Go build dependencies
and production npm packages bundled in the web UI. Regenerate it after changing
dependencies:

```bash
cd web && npm ci
cd .. && node scripts/gen-third-party-notices.mjs
```

## Releases

Pushing a `vX.Y.Z` tag triggers `.github/workflows/release.yml`, which:

1. builds the web UI and static Linux and macOS binaries for `amd64` and
   `arm64` with the version injected into `internal/version`;
2. packages each binary with `LICENSE`, `NOTICE`, `README.md` and
   `THIRD_PARTY_NOTICES.md`, and writes `checksums.txt` (SHA-256);
3. generates an SPDX SBOM with `anchore/sbom-action`;
4. creates GitHub build-provenance attestations for the tarballs;
5. publishes a GitHub Release with the tarballs, checksums and SBOM.

Update `CHANGELOG.md` before tagging. Verify a release artifact with:

```bash
sha256sum -c checksums.txt
gh attestation verify rnd_X.Y.Z_linux_amd64.tar.gz --repo kdsmith18542/rnd
```
