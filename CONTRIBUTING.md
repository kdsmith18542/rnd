# Contributing to rnd

Bug reports, documentation fixes, tests and focused feature pull requests are
welcome. Please read this guide before you start.

## Ground rules

- Be respectful — see [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).
- Report security issues privately via [SECURITY.md](SECURITY.md), not public
  issues or PRs.
- Use issues for bugs, ideas and questions (see [SUPPORT.md](SUPPORT.md)).
- Keep changes focused; one logical change per PR is easiest to review.
- By submitting a PR you agree that your contribution is licensed under the
  project's [Apache License 2.0](LICENSE).

## Development setup

Requirements:

- Go 1.26+
- Node.js 22+ with npm
- Optional: `pdftotext` (poppler-utils) for PDF full-text extraction, `rg`
  (ripgrep) for faster project search, `git` for repository metadata.

```bash
git clone https://github.com/kdsmith18542/rnd.git
cd rnd
make build        # builds the web UI and embeds it in bin/rnd (static, host OS)
make test         # go test ./...
make vet          # go vet ./...
```

Frontend dev loop (two terminals):

```bash
./bin/rnd serve --no-auth --port 8765     # API on :8765
cd web && npm ci && npm run dev           # Vite on :5173, proxies /api
```

Useful backend commands:

```bash
go test -race -count=1 ./...
gofmt -l ./cmd ./internal
go test -fuzz=FuzzNormalizeRef -fuzztime=10s ./internal/model
```

Useful frontend commands:

```bash
cd web
npm run lint        # oxlint
npm test            # vitest
npm run build       # tsc --noEmit + vite build -> internal/webui/dist
```

## Branching and pull requests

`main` is protected: all changes go through a pull request and required checks
must pass. Direct pushes, force pushes and deletions are blocked even for the
maintainer.

1. Create a topic branch from `main`, e.g. `feat/bibtex-export`,
   `fix/graph-race`, `docs/mcp-guide`.
2. Make your change with tests and docs where relevant.
3. Run the checks locally (see the checklist in `.github/pull_request_template.md`).
4. Open a PR using the template. Keep the description focused on **what** and
   **why**; link the issue it closes.
5. CI must pass (`go`, `web`, `govulncheck`, `dependency-review`, CodeQL) and
   the branch must be up to date. Merge commits are disabled (linear history);
   squash/rebase as appropriate.

Commit messages: short imperative subject (`fix(search): ...`,
`feat(docs): ...`, `chore(ci): ...`), body explains the motivation when needed.

## Coding guidelines

- **Go:** standard `gofmt`; keep packages cohesive under `internal/`; propagate
  contexts and return wrapped errors (`fmt.Errorf("...: %w", err)`); tests should
  not depend on network access (use the patterns in `internal/research` and
  `internal/server` tests); new external dependencies should be justified and
  permissively licensed.
- **TypeScript/React:** strict TypeScript, functional components + hooks, keep
  styles in `web/src/styles.css`; `npm run lint` and `npm test` must pass.
- **Data & secrets:** never commit API keys, `.env*`, `rnd.db*`, exported
  research (`rnd-docs/`), or your local `private/` directory. Tests must use
  `t.TempDir()` / temporary env dirs, never the real user config or data dirs.
- **Dependencies:** update `THIRD_PARTY_NOTICES.md` by running
  `node scripts/gen-third-party-notices.mjs` after changing Go or npm
  dependencies.
- **Generated files:** `internal/webui/dist/` and `bin/` are build outputs and
  are gitignored; do not commit them.

## Adding a provider, research source or tool

- Research sources live in `internal/research/` and implement the existing
  `Service` patterns; add fake-server tests.
- LLM providers live in `internal/llm/` and use the OpenAI-compatible client.
- Agent tools are registered in `internal/agent/tools.go`; keep them
  read-only/research-scoped unless the change is explicitly about documents.
- MCP/CLI/HTTP surfaces should stay in sync when adding user-facing features.

## Releases (maintainers)

1. In a pull request, move the `Unreleased` entries in `CHANGELOG.md` under the
   new version and update the version in `internal/version/version.go`,
   `Makefile`, `web/package.json`, `web/package-lock.json` and the README install
   commands.
2. After it is merged, tag that commit `vX.Y.Z` and push the tag. The `Release`
   workflow builds the Linux and macOS binaries and publishes the release; see
   [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md#releases) for details.
3. Verify the release assets and notes.
