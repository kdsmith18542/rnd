# Development

See [CONTRIBUTING.md](../CONTRIBUTING.md) for the contribution workflow, branch
policy and coding guidelines.

## Build commands

```bash
make build          # UI + release binary for the host OS -> bin/rnd
make build-dev      # Go only (no embedded UI; serves a placeholder page)
make test           # go test ./...
make cover          # go test with coverage, then per-function summary (coverage.out)
make vet            # go vet ./...
make install        # build + install to ~/.local/bin/rnd
```

Requirements: Go 1.26+, Node.js 22+ with npm. Optional: `pdftotext` (poppler-utils,
better PDF layout; a built-in pure-Go reader is the fallback), `rg` (ripgrep), `git`.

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

Tests run without network access, using fake servers where needed. They cover:

- **Research:** identifier normalization (with fuzz targets), merging, caching,
  source fallbacks and page-aware excerpts.
- **Storage:** paper aliases, schema migration, full-text indexing and search,
  and project isolation.
- **Analyst:** tools, prompt selection, read-only confinement, compaction,
  interruption and GitHub project context.
- **Providers:** the streaming client, including tool calls, reasoning, retries
  and error responses.
- **CLI and MCP:** output modes, filters, query validation, `RND_PROJECT`
  precedence, `doctor`, `backup`/`restore`, exports and the MCP protocol.
- **HTTP API:** authentication, `Origin` checks (with a fuzz target), security
  headers, key masking, git inspection, sessions and SSE.
- **Other:** configuration and file permissions, the events hub, and BibTeX/RIS
  export.

## Research data and repository hygiene

`rnd` keeps runtime state outside the repository (on Linux, `~/.config/rnd` for
configuration and `~/.local/share/rnd` for SQLite and cached full text) and only
writes into a project when you explicitly export a document
(`<project>/rnd-docs/`). This repository ignores `rnd-docs/`, SQLite databases, and
`.env*` files. Keep API keys in environment variables or in rnd's config file
(mode `0600`); never commit them or generated research data.

## Third-party notices

`THIRD_PARTY_NOTICES.md` reproduces the license texts of Go build dependencies
and production npm packages bundled in the web UI. Regenerate it after changing
dependencies:

```bash
cd web && npm ci
cd .. && node scripts/gen-third-party-notices.mjs
```

## Releases

Pushing a `vX.Y.Z` tag triggers `.github/workflows/release.yml`, which runs the CI
checks on the tagged commit and:

1. builds the web UI and static Linux, macOS and Windows binaries for `amd64`
   and `arm64` with the version injected into `internal/version`;
2. packages each binary with `LICENSE`, `NOTICE`, `README.md` and
   `THIRD_PARTY_NOTICES.md` as `.tar.gz` (Linux/macOS) or `.zip` (Windows), and
   writes `checksums.txt` (SHA-256);
3. generates an SPDX SBOM with `anchore/sbom-action`;
4. creates GitHub build-provenance attestations for the archives;
5. publishes a GitHub Release with the archives, checksums and SBOM.

The web UI, the binaries and the release are separate jobs. Steps 1 to 3 have
read-only access. Steps 4 and 5 run in the only job that can publish or sign, and only
after all checks have passed.

Update `CHANGELOG.md` before tagging. Verify a release artifact with:

```bash
sha256sum -c checksums.txt
gh attestation verify rnd_X.Y.Z_linux_amd64.tar.gz --repo kdsmith18542/rnd
```
