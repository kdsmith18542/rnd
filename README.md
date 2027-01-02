# rnd — an R&D workbench for research-driven coding projects

[![CI](https://github.com/kdsmith18542/rnd/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/kdsmith18542/rnd/actions/workflows/ci.yml)
[![CodeQL](https://github.com/kdsmith18542/rnd/actions/workflows/codeql.yml/badge.svg?branch=main)](https://github.com/kdsmith18542/rnd/actions/workflows/codeql.yml)
[![Release](https://img.shields.io/github/v/release/kdsmith18542/rnd?display_name=tag&sort=semver)](https://github.com/kdsmith18542/rnd/releases)
[![Go Version](https://img.shields.io/github/go-mod/go-version/kdsmith18542/rnd)](go.mod)
[![License: Apache 2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Security Policy](https://img.shields.io/badge/Security-Policy-green.svg)](SECURITY.md)

`rnd` is a local-first tool for doing **literature-grounded R&D** on software
projects. It combines three things that normally live in separate tools:

1. **A free scholarly research layer** — Semantic Scholar, OpenAlex, arXiv,
   Crossref, PubMed/Europe PMC, DBLP and Hugging Face Papers behind one
   normalized, cached, rate-limited service.
2. **A CLI + MCP server for coding agents** — external harnesses (OpenCode,
   Claude Code, Codex, Goose, Cline, …) can search papers, follow citations,
   read open-access full text and record findings in a project research library.
3. **A GUI R&D workbench with a built-in analyst** — you pick a coding project
   and a cloud model (OpenCode Go, OpenRouter or MiMo Token Plan), and the
   analyst researches the question, compounds findings into the project library
   and writes **Markdown deliverables**: plans, engineering design documents,
   literature reviews and research papers. It **never edits code or runs shell
   commands**.

You can also link folders of your own notes, plans and PDFs and search them in
place ([linked folders](docs/CLI.md#linked-folders)). AI models cannot read a
linked folder until you allow it.

> **Platform:** Prebuilt binaries are provided for Linux, macOS and Windows
> (`amd64` / `arm64`); the UI is a React/TypeScript bundle embedded in a single
> Go 1.26 binary.

## Screenshots

![rnd Research library](docs/screenshots/library.png)

![rnd Documents view](docs/screenshots/documents.png)

## Quick start

### Install a prebuilt release

Download the latest Linux, macOS or Windows binary (`amd64` or `arm64`) from
[GitHub Releases](https://github.com/kdsmith18542/rnd/releases), together with
`checksums.txt`. Check the download, then run it:

```bash
sha256sum --ignore-missing -c checksums.txt   # on macOS: shasum -a 256 --ignore-missing -c checksums.txt
tar -xzf rnd_0.4.0_linux_amd64.tar.gz   # macOS/Linux; choose your OS/arch
cd rnd_0.4.0_linux_amd64
./rnd gui
```

On Windows, unpack `rnd_0.4.0_windows_amd64.zip` (or `arm64`) and run
`rnd.exe gui` in PowerShell or Command Prompt.

With the GitHub CLI you can also verify that the file was built by this repository:
`gh attestation verify rnd_0.4.0_linux_amd64.tar.gz --repo kdsmith18542/rnd`.

`rnd gui` opens the workbench in your browser. It also prints a link that signs in
one other browser; a new link is printed after each use.

Optional tools improve the experience: `pdftotext` (poppler-utils) for better
PDF full-text extraction (a built-in pure-Go reader is used when it is missing),
`rg` (ripgrep) for faster project search, and `git` for repository metadata.
`rnd doctor` checks your setup.

To upgrade, run `rnd backup` first (available since v0.2.0), then replace the
binary. Restart any coding agents that use `rnd mcp` so they pick up the new
version. `CHANGELOG.md` lists what changed in each release.

### Build from source

Requirements: Go 1.26+, Node.js 22+ with npm.

```bash
make build            # builds web/ and embeds it into bin/rnd (static host-OS binary)
./bin/rnd gui         # starts the local server and opens the workbench in your browser
```

### Zero-key demo

Try the full analyst/document pipeline without any network calls or API keys:

```bash
RND_ENABLE_MOCK=1 ./bin/rnd gui
```

Enable the offline mock provider in Settings (or via `RND_ENABLE_MOCK=1`), add a
project, then choose `mock/echo` or `mock/analyst` in the Analyst tab. The mock
models exercise the research tools, library and document pipeline offline.

### First steps in the GUI

1. **Add a project** — the folder of the coding project you are doing R&D for.
   `rnd` reads its `AGENTS.md`, `README` and (read-only) files as context; it
   never modifies anything in the project unless you explicitly export a
   document.
2. **Open Settings** — add an API key for one or more cloud providers, and
   optionally free Semantic Scholar / OpenAlex API keys.
3. **Research tab** — search papers across all sources, inspect
   citations/references/related work, extract open-access full text, and save
   papers with statuses, tags and notes.
4. **Analyst tab** — start a session and ask for an investigation or a
   deliverable. The analyst calls the same research tools, saves papers and
   notes, and writes documents. You can configure fallback models and per-prompt
   token/cost budgets in Settings → Defaults.
5. **Documents tab** — read, edit, download, copy or **Export to project** (writes
   `<project>/rnd-docs/<filename>.md`). **Citations** compares the papers a document
   cites with your library ([citation check](docs/ANALYST.md#citation-check)), and
   **Bibliography** generates and inserts a reference list from those citations.

## Security and local-first design

- `rnd gui` serves on `http://127.0.0.1:8765` by default and falls back to a free
  port if 8765 is busy.
- Every `/api/*` request needs a per-run token (use `--no-auth` only for local
  development). A browser gets it from a one-time link that rnd opens or prints in
  its terminal, and keeps it until rnd stops. Requests with an unknown `Host` or
  foreign `Origin` are refused, and HTML responses carry a strict
  Content-Security-Policy.
- With any other `--host`, devices on your network can reach the server. They still
  need a link to sign in, but traffic is not encrypted, so use this only on a
  network you trust.
- API keys are stored in `~/.config/rnd/config.json` with mode `0600` (or
  supplied through environment variables, which override the file without being
  written to it). **Optional:** `rnd config set use_keychain true` stores the
  provider keys in the OS keychain instead (`secret-tool` on Linux, `security`
  on macOS; see [providers](docs/PROVIDERS.md#key-storage)). The HTTP API returns only `*_set` flags and masked hints, never
  raw keys. A saved key is only sent to the address it was saved for: changing a
  provider's base URL in Settings asks for the key again.
- Runtime data stays on your computer, under `~/.local/share/rnd/` on Linux,
  `~/Library/Application Support/rnd/` on macOS and `%LocalAppData%\rnd\` on
  Windows (see
  [data locations](docs/ARCHITECTURE.md#data-locations)). rnd connects only to the
  research sources, the model providers you configure, the sites that host the PDFs
  you or an agent open, Unpaywall and Crossref if you set a contact email, and GitHub when the
  analyst looks up the project's repository. No telemetry.
- The analyst cannot read secret files such as `.env`, or files git ignores (see
  [private files](docs/ANALYST.md#private-files)).
- The token does not protect against programs running under your own user account:
  they can read the config file and your browser's data.

Please report security issues privately — see [SECURITY.md](SECURITY.md).

## Documentation

| Guide | Contents |
|---|---|
| [CLI reference](docs/CLI.md) | All commands, output modes, `doctor`, `backup`/`restore` |
| [MCP & agent integration](docs/MCP.md) | MCP tools, harness registration, shell-out tips |
| [Providers](docs/PROVIDERS.md) | OpenCode Go, OpenRouter, MiMo Token Plan, keys and env vars |
| [Research sources](docs/RESEARCH.md) | Semantic Scholar, OpenAlex, arXiv, Crossref, PubMed/Europe PMC, DBLP, Hugging Face Papers, caching and rate limits |
| [Built-in analyst](docs/ANALYST.md) | Tool set, library memory, documents, compaction, streaming |
| [Architecture](docs/ARCHITECTURE.md) | Components, data locations, HTTP API, security headers |
| [Development](docs/DEVELOPMENT.md) | Build/test commands, frontend loop, notices, release process |
| [Contributing](CONTRIBUTING.md) | Workflow, branch policy, coding guidelines |
| [Changelog](CHANGELOG.md) | Release history |
| [Support](SUPPORT.md) | Where to ask questions and report bugs |
| [Third-party notices](THIRD_PARTY_NOTICES.md) | Licenses of bundled Go and npm dependencies |

## Limitations & roadmap

- Linux, macOS and Windows are supported. The UI is designed for desktop browser
  widths (it adapts down to narrow windows).
- Semantic Scholar citations/recommendations need a free API key for reliable
  use (OpenAlex fallbacks are used otherwise).
- The [citation check](docs/ANALYST.md#citation-check) shows whether a cited paper is
  known to rnd and described correctly, not whether it supports the claim it is cited
  for.
- MiMo Token Plan usage is shown in MiMo's console, not fetched by rnd.
- GitHub integration is read-only: the analyst can inspect repository metadata,
  issues and pull requests via `GITHUB_TOKEN`/`GH_TOKEN` (or `gh auth`), and
  cite issue/PR links. Linking documents to issues/PRs is not implemented yet.
- Possible later work: Zotero import, PDF annotation, checking claims against the
  papers they cite, multi-user/remote mode.

## Related projects

Several open source projects cover parts of this workflow:

- **Research CLI/MCP for agents:** [openags/paper-search-mcp](https://github.com/openags/paper-search-mcp)
  (MCP + CLI + skill, 20+ sources), [MCPServings/paper-mcp](https://github.com/MCPServings/paper-mcp)
  (multi-source fusion), [ourresearch/openalex-mcp-server](https://github.com/ourresearch/openalex-mcp-server),
  several Semantic Scholar/arXiv MCP servers.
- **GUI coding agents (multi-provider, MCP):** [OpenCode Desktop](https://opencode.ai/desktop),
  [Goose](https://github.com/aaif-goose/goose), [Cline](https://github.com/cline/cline),
  [Kilo Code](https://github.com/Kilo-Org/kilocode), [OpenHands](https://github.com/OpenHands/OpenHands).
- **Research notebook GUIs:** Open Notebook, SurfSense, Zotero.

`rnd` is not a coding agent. It combines a per-project research library, shared
between the CLI, the MCP server and the GUI analyst, with direct support for
OpenCode Go, OpenRouter and MiMo Token Plan. The analyst writes documents only
and cannot edit code.

## License and disclaimer

Released under the [Apache License, Version 2.0](LICENSE). See [NOTICE](NOTICE)
for copyright information and [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)
for bundled dependency licenses.

`rnd` is an independent project and is not affiliated with or endorsed by
Semantic Scholar, OpenAlex, arXiv, Unpaywall, OpenCode, OpenRouter, or Xiaomi
MiMo.
