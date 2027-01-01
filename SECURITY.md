# Security Policy

## Supported Versions

`rnd` is in early development. Security fixes are provided for the latest release
and the `main` branch; please upgrade before reporting an issue.

| Version | Supported          |
| ------- | ------------------ |
| 0.4.x   | :white_check_mark: |
| < 0.4   | :x:                |

## Reporting a Vulnerability

Please do **not** report security vulnerabilities through public GitHub issues,
discussions, or pull requests.

Use GitHub's private vulnerability reporting:

<https://github.com/kdsmith18542/rnd/security/advisories/new>

Include as much of the following as possible:

- a description of the vulnerability and the affected component, version, or commit;
- steps to reproduce or a proof of concept;
- the potential impact (confidentiality, integrity, availability);
- any suggested fix or mitigation.

## What to Expect

- Initial acknowledgement within 3 business days.
- An assessment and follow-up within 7 days.
- Coordinated disclosure: a fix is released and a security advisory is published
  once patched. Reporters are credited unless they prefer to remain anonymous.
- Please allow up to 90 days before publicly disclosing the issue.

## Scope

`rnd` is a local-first desktop tool: it binds its HTTP server to `127.0.0.1` by
default, authenticates `/api/*` with a per-run token, and checks `Host` and
`Origin` headers.

In scope:

- authentication or authorization bypass in the local HTTP API, token handling,
  or `Host`/`Origin` checks;
- path traversal, symlink escapes, or writes outside the selected project root
  in project file tools, document import/export, or full-text/PDF handling;
- command injection, SQL injection, or injection through untrusted paper
  metadata, abstracts, or extracted full text;
- cross-site scripting or Markdown rendering vulnerabilities in the GUI;
- exposure or leakage of API keys or other secrets in configuration, HTTP API
  responses, logs, exports, or error messages;
- vulnerabilities in CI workflows or the dependency supply chain.

Out of scope:

- attacks that require an already-compromised local account or process able to
  read `~/.config/rnd` or `~/.local/share/rnd`;
- `--no-auth` mode, or exposing the local server to untrusted networks or a
  reverse proxy, unless a documented `Host`/`Origin`/token protection is bypassed;
- vulnerabilities in third-party services (OpenCode Go, OpenRouter, MiMo Token
  Plan, Semantic Scholar, OpenAlex, arXiv, Unpaywall) — report those upstream;
- missing hardening headers or rate-limiting best practices without a concrete
  exploit;
- spam, social engineering, and upstream provider terms-of-service issues.
