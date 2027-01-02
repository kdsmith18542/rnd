# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/)
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Changed

- CI now runs Go tests with coverage, prints the total and keeps the coverage
  profile as a downloadable artifact; `make cover` does the same locally.

### Added

- Analyst fallback models and per-prompt token/cost budgets: configure
  `fallback_models`, `max_run_tokens` and `max_run_cost` (CLI, Settings →
  Defaults or the HTTP API; env vars also supported). Fallbacks are tried in
  order when a model fails before producing output; budgets stop a prompt before
  running more tools or steps once reached. See [providers](docs/PROVIDERS.md#fallback-models-and-budgets).
- Documents can get a generated reference list from the papers they cite by
  identifier: `rnd doc bibliography <id>` (`--insert` to update the References
  section), **Bibliography** in the Documents tab, `GET`/`POST
  /api/documents/{id}/bibliography`, MCP `generate_bibliography` and the analyst
  tool `document_bibliography`. It uses stored records only, reports unresolved
  citations and keeps the previous version in history when inserting.
- Optional OS keychain storage for provider API keys: `rnd config set
  use_keychain true` migrates existing keys out of `config.json` into Secret
  Service (`secret-tool`, Linux) or Keychain (`security`, macOS), keeps new keys
  there, and moves them back when disabled. Environment variables still override
  the keychain, and `rnd doctor` checks that an enabled keychain is available.
- Windows is now supported: release archives are published for `windows/amd64`
  and `windows/arm64` (zip), CI runs the Go tests and build on Windows, and the
  data/doctor paths handle Windows browsers and folders.
- PDF text extraction now has a built-in pure-Go fallback when `pdftotext`
  (poppler-utils) is not installed or fails on a file, so full-text extraction,
  linked-folder PDF indexing and `rnd pdf --text` keep working out of the box.
  `pdftotext` is still preferred when present.
- Documents can be edited in the Documents tab: change the title, kind and Markdown,
  then save (or press Ctrl/⌘+S). Earlier versions stay in the history, and the
  citation check updates after saving.
- Four more research sources are included in searches by default: **Crossref**
  (DOI metadata, authors, venue, citation counts, PDF links), **PubMed/Europe
  PMC** (biomedical records with PMIDs and open-access PDF links), **DBLP**
  (computer-science venues, authors, DOI and PDF links) and **Hugging Face
  Papers** (trending and recent machine-learning papers with summaries, AI
  keywords, authors and arXiv PDFs). Select sources with `--source` / the
  `sources` parameter (`crossref`, `pubmed`, `dblp`, `huggingface`, or aliases
  such as `europepmc`, `pmc`, `hf`). `pubmed:` IDs also resolve through Europe
  PMC as a fallback when OpenAlex and Semantic Scholar lack the record.

## [0.4.0] - 2027-01-01

### Upgrading

Run `rnd backup`, replace the binary and restart coding agents that use `rnd mcp`.
Projects, libraries, documents and settings are kept. Then check what applies to you:

- **Web UI:** open it with `rnd gui` or from the link printed in the terminal. A bookmark
  to `http://127.0.0.1:8765` needs such a link once after each start of rnd.
- **Scripts that use the HTTP API:** get the token by sending the code from a printed link
  to `POST /api/auth/redeem`. The token is no longer part of the page.
- **Scripts that export documents:** a file in `rnd-docs` that was edited since its last
  export is kept. Replace it with `rnd doc export --force`, or with `overwrite` in the HTTP
  API, which otherwise answers `409`.
- **`rnd-docs` as a symbolic link:** choose the destination with `rnd doc export -o`
  instead. Exports through the link are refused.
- **MCP clients that read `get_fulltext`:** excerpts are now objects with `page` and
  `text` instead of plain strings.
- **PDFs on a private network:** these are no longer downloaded. Add their folder with
  `rnd source add`.
- **Saved papers with generic titles**, such as "Introduction": check their details.
  Earlier versions could combine different papers that share a title, and those records
  are not split.

### Security

- The web UI opens from a one-time link. `rnd gui` opens your browser with one and prints
  another in the terminal. The browser stays signed in until rnd stops.
- A saved provider key is only sent to the address it was saved for. To change a
  provider's base URL in Settings, enter its key again. Switching between MiMo
  clusters does not need this, and a key set through an environment variable takes
  its base URL from the matching variable.
- `rnd gui` and `rnd serve` print the address they really listen on, and warn when
  `--host` lets other devices reach the server.
- The analyst and MCP clients are told to treat text from papers and saved notes as
  untrusted evidence, never as instructions. MCP results that carry such text have a
  new `content_notice` field.
- More credential files are withheld from the analyst and left out of linked folders,
  even if git tracks them: `*.tfvars`, `secrets.yaml`, service account keys,
  `application_default_credentials.json`, `.vault-token`, `.yarnrc.yml`, `kubeconfig`,
  Cargo credentials and the GitHub CLI's `hosts.yml`. See
  [private files](docs/ANALYST.md#private-files).
- On disks that ignore upper and lower case, which is usual on a Mac, private files and
  linked folders are recognised however their name is written.
- PDF downloads connect only to public internet addresses, and this is checked again
  after every redirect. Proxies set through `HTTPS_PROXY` keep working. Download
  errors no longer include text from the server's reply.
- Exporting a document to `rnd-docs` no longer follows symbolic links.

### Added

- Citation check: rnd compares the papers a document cites with the project's library. It
  lists papers that are not saved or not known, and titles, authors and years that do not
  fit the identifier next to them. The analyst gets the result when it saves a document,
  and it is available under **Citations** in the Documents tab, with `rnd doc check` and
  as the MCP tool `check_citations`. It works offline and does not show whether a paper
  supports a claim. See [citation check](docs/ANALYST.md#citation-check).

### Changed

- The analyst, MCP tools, `rnd library note` and the HTTP API refuse a paper ID they
  do not recognise. Earlier versions searched for it and used the first result,
  which could save a different paper. `rnd paper`, `citations`, `references`,
  `recommend`, `pdf` and `library add` still accept a title.
- Exporting a document keeps a file in `rnd-docs` that you edited since its last
  export. The web UI asks before replacing it. `rnd doc export -o` still replaces the
  file you name.
- `rnd mcp` runs research calls side by side and honours cancellations, so one slow
  paper no longer blocks a coding agent's other requests. Responses can arrive in a
  different order than the requests; clients match them by ID.
- The MCP tool `get_fulltext` returns the page number of each excerpt and the number of
  pages in the PDF.

### Fixed

- In long sessions the analyst always receives your latest message word for word,
  and keeps the results of the tool calls it is working on. Results too large for
  the model's context are shortened with a note instead of being left out.
- Searches no longer combine different papers that share a title. Records are matched by
  title only when their DOIs and arXiv IDs do not conflict and the first author, or the
  year if authors are missing, agrees.
- A session no longer hangs when a model provider stops sending: the request ends with
  an error after 5 minutes without data. Extracting text from one PDF is limited to
  two minutes everywhere.
- Saving settings in the web UI no longer undoes changes made meanwhile with
  `rnd config set`, such as a new key.
- A reply that the model could not finish because of its output limit ends with a note
  saying so.
- `project_search` counts all matching lines instead of at most 10 per file, says when it
  lists only some of them, and spreads a limited list over the files.
- BibTeX export: `~`, `^` and `\` appear as typed instead of as accents and line breaks,
  and a single `{` or `}` in a title or link no longer breaks the entry.
- Failed tool calls in the Analyst tab are still marked as failed after a reload.
- Search results no longer run off the right edge in windows up to 1040 px wide.
- Styles inside a document or reply no longer change the look of the page.
- Requests to providers and research sources carry the real rnd version.

## [0.3.4] - 2026-12-31

### Security

- **Update if you use the analyst.** In all earlier versions it could list and
  read private project files, such as `.env` and files git ignores, and so send
  them to the model provider. Those files are now refused by `project_files`,
  `project_read` and `project_search`, and left out of the `README`/`AGENTS.md`
  prompt excerpts. Secret files are recognised by name, so a password in an
  ordinary file is not detected.
- If your analyst relied on ignored files, share their folder with
  `rnd source add <folder> --allow-ai`, or a copy with `rnd doc import`.

### Added

- Linked folders: `rnd source add` makes a folder of Markdown, text or PDF files
  searchable in place, by passage, and picks up edits before each search. AI
  models cannot read a linked folder until you allow it. `--keep-history` keeps
  earlier versions of its text files, and `--exclude` leaves files out.

### Fixed

- Commands and MCP tools that only read (`library list`/`search`/`export`,
  `doc list`/`search`), and starting `rnd mcp`, no longer register the folder as
  a project. It is registered when something is first saved to it.
- `library remove` reports an error for a folder that is not a project.

## [0.3.3] - 2026-12-31

### Changed

- Improved contrast in the web UI: secondary text and primary buttons now meet
  WCAG AA (4.5:1), keyboard focus is clearly outlined, and animations respect the
  system's reduced-motion setting.
- Updated the documentation: supported versions, macOS data locations, HTTP API
  reference, release steps and Claude Code registration.

### Fixed

- The Analyst message box no longer collapses when the tab is first opened.
- Document titles use the full header width instead of being squeezed beside the
  action buttons.

## [0.3.2] - 2026-12-31

### Security

- Inspecting a project's git state no longer runs content filters
  (`filter.<name>.clean`/`process`) defined in the repository's own config, or
  helpers configured inside submodules. The 0.3.1 hardening missed both.
  Changes inside a submodule's working tree are no longer listed.
- Credentials embedded in a git remote URL (`https://user:token@host/...`) are
  removed before the URL is stored, printed or included in analyst tool errors.
- The `gh auth token` fallback now asks for the github.com token explicitly, so
  a GitHub Enterprise token is never sent to api.github.com.
- Release binaries are built with Go 1.26.12 instead of 1.26.0, picking up the
  standard library's security fixes. CI's govulncheck now scans that toolchain
  rather than the latest stable Go.

### Fixed

- `project_issues` reads further pages when pull requests crowd out issues, and
  says so when older issues may be missing.
- A project whose stored repo URL is not on GitHub now falls back to its current
  `origin`, and `ssh.github.com` and mixed-case SSH remotes are recognized.
- GitHub rate-limit errors cover HTTP 429 and secondary limits, and show the
  reset time in a readable form.
- Startup no longer waits for the `gh` CLI; the token is looked up on first use.

## [0.3.1] - 2026-12-31

### Fixed

- Hardened read-only git inspection: the project directory is passed via the
  git process working directory instead of a command argument, repository-
  controlled helpers are disabled (`core.fsmonitor=false`, no pager, no
  terminal prompts) and diffs use `--no-ext-diff --no-textconv`, so inspecting
  an untrusted repository cannot execute git helpers.

## [0.3.0] - 2026-12-31

### Added

- Read-only GitHub project context for the analyst: `project_repo`,
  `project_issues` and `project_pull_requests` tools backed by a cached GitHub
  REST client (`GITHUB_TOKEN`/`GH_TOKEN`, `gh auth token` fallback, or
  unauthenticated public access). Repository resolution uses the project repo
  URL or `git origin`; issue/PR text is treated as untrusted evidence in the
  system prompt.

## [0.2.0] - 2026-12-30

### Added

- BibTeX and RIS export for project libraries (`rnd library export`,
  `GET /api/projects/{id}/library/export`, and a BibTeX download button in the
  GUI library tab) with deterministic, collision-safe citation keys.
- Full-text library search: extracted PDF text is stored in SQLite and indexed
  in FTS5 alongside titles/abstracts/notes/tags, with matching excerpts in
  search results (CLI JSON, HTTP API and GUI).
- Page-aware full-text excerpts: `research_fulltext` query results carry PDF
  page numbers and the analyst prompt asks for page-level citations; full-text
  results report page counts.
- macOS release binaries (`darwin` amd64/arm64) alongside Linux builds, plus a
  macOS CI test job.
- CI workflow (Go format/vet/race tests/build, web lint/tests/build,
  govulncheck), CodeQL, dependency review and Dependabot configuration.
- Release workflow for `v*` tags: Linux and macOS amd64/arm64 binaries with
  embedded web UI, SHA-256 checksums, SBOM, build provenance attestation and
  GitHub release.
- `rnd doctor` for checking configuration, database, providers and external
  tools.
- `rnd backup` and `rnd restore` for consistent SQLite database snapshots with
  integrity/schema validation and a safety copy of the previous database.
- Strict security headers and a nonce-based Content-Security-Policy for the
  embedded web UI.
- Tests for `internal/config`, `internal/events`, web utilities, and fuzz tests
  for identifier/ref normalization and Origin checks.
- Community files: `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `SUPPORT.md`,
  `SECURITY.md`, `CHANGELOG.md`, issue/PR templates, CODEOWNERS and
  `THIRD_PARTY_NOTICES.md`.

### Changed

- Module path is now `github.com/kdsmith18542/rnd`.
- Web CI uses Node.js 22, `oxlint` and Vitest.

## [0.1.0] - 2026-12-30

Initial public release.

### Added

- Free scholarly research layer over Semantic Scholar, OpenAlex and arXiv with
  normalized records, merging/ranking, caching, persisted rate limits, retries
  and OpenAlex/Unpaywall fallbacks.
- CLI with research commands, project/library/document management, providers,
  models, usage and config commands; JSON and brief output modes.
- MCP stdio server for external coding agents.
- Local HTTP API + embedded React/TypeScript GUI with SSE updates.
- Built-in R&D analyst supporting OpenCode Go, OpenRouter, MiMo Token Plan and
  an offline mock provider, with persistent per-project library, notes and
  versioned Markdown deliverables.
- Read-only project context tools, full-text PDF extraction and FTS5 library and
  document search.
- Apache-2.0 license, security policy, CI, CodeQL and repository protections.
