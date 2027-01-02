# Cloud providers

`rnd` calls all three cloud providers directly over OpenAI-compatible APIs.
Configure one or several; bring whichever keys or subscriptions you have.

| Provider | Key | Endpoint | Notes |
|---|---|---|---|
| **OpenCode Go** | personal API key from the OpenCode Console | `https://opencode.ai/inference/go/v1` | Sends `x-opencode-session` per conversation; `/v1/usage` exposes 5-hour, weekly and monthly limit meters in Settings |
| **OpenRouter** | `sk-or-v1-…` | `https://openrouter.ai/api/v1` | Model list is fetched live (tool-capable text models); `/credits` and `/key` populate usage meters |
| **MiMo Token Plan** | `tp-…` | `https://token-plan-sgp.xiaomimimo.com/v1` (or `-ams`, `-cn`) | Set the cluster base URL shown on your Token Plan page; extra model IDs can be added in Settings |

## Key storage

Keys are stored in `~/.config/rnd/config.json` with mode `0600`, or supplied
through environment variables (which override the file without being written to
it). The HTTP API never returns raw keys — only `*_set` flags and masked hints.

To keep provider keys out of `config.json`, opt in to the OS keychain:

```bash
rnd config set use_keychain true
```

This stores the five provider keys (Semantic Scholar, OpenAlex, OpenCode Go,
OpenRouter, MiMo) in the Secret Service via `secret-tool` on Linux or the
Keychain via the `security` tool on macOS. Existing keys in `config.json` are
moved into the keychain when you enable it, and move back to the file when you
disable it (`rnd config set use_keychain false`). Environment variables still
override keychain values. `rnd doctor` reports whether the enabled keychain is
available.

A saved key is only sent to the address it was saved for. To change a base URL in
Settings, enter the key again; switching between the MiMo clusters does not
need this. `rnd config set` changes a base URL without asking. A key from an
environment variable takes its base URL from the matching `RND_*_BASE_URL` variable
or from `rnd config set`.

Useful CLI commands:

```bash
rnd config set opencode_api_key <key>
rnd config set openrouter_api_key <key>
rnd config set mimo_api_key <key>
rnd config set mimo_base_url https://token-plan-sgp.xiaomimimo.com/v1
rnd providers
rnd models [--provider P]
rnd usage
```

## Fallback models and budgets

If the selected model fails before producing any output, rnd can try fallback
models in order. Configure them in Settings → Defaults or with:

```bash
rnd config set fallback_models "openrouter/anthropic/claude-sonnet-5.5,mimo/mimo-v2.6-pro"
```

Only configured providers are tried; the first fallback that works is kept for
the rest of that prompt. A failure after text has already streamed does not
switch models, so partial answers are not mixed.

Prompt budgets cap how much one analyst request may consume:

```bash
rnd config set max_run_tokens 200000   # total prompt + completion tokens per prompt
rnd config set max_run_cost 2.50       # USD per prompt, from provider-reported cost
```

`0` or empty means unlimited. Once a budget is reached, rnd stops the prompt
before running tools or asking the model for another step and shows the limit
that was hit; raise the budget or start a new prompt to continue. Token budgets
use provider-reported usage, falling back to an estimate when a provider reports
none. Cost budgets use the cost reported by the provider. Completed final replies
are kept even if they land exactly on the limit.

## Offline mock provider

For demos and tests without network calls, enable the mock provider with
`RND_ENABLE_MOCK=1` (or Settings → Defaults → "Enable the offline mock
provider"). Models `mock/echo` and `mock/analyst` exercise the full
tool/document pipeline.

## Environment overrides

| Variable | Purpose |
|---|---|
| `OPENCODE_API_KEY` | OpenCode Go API key |
| `OPENROUTER_API_KEY` | OpenRouter API key |
| `MIMO_API_KEY` | MiMo Token Plan API key |
| `RND_MIMO_BASE_URL` | Override MiMo base URL |
| `RND_OPENCODE_BASE_URL` | Override OpenCode Go base URL |
| `RND_OPENROUTER_BASE_URL` | Override OpenRouter base URL |
| `SEMANTIC_SCHOLAR_API_KEY` / `RND_S2_API_KEY` | Free Semantic Scholar API key |
| `OPENALEX_API_KEY` / `RND_OPENALEX_API_KEY` | Free OpenAlex API key |
| `RND_OPENALEX_EMAIL` | Email for Unpaywall fallback |
| `RND_DEFAULT_MODEL` | Default model (`provider/model`) |
| `RND_FALLBACK_MODELS` | Comma-separated fallback model refs |
| `RND_MAX_RUN_TOKENS` | Token budget per analyst prompt (0 = unlimited) |
| `RND_MAX_RUN_COST` | Cost budget per analyst prompt in USD (0 = unlimited) |
| `RND_ENABLE_MOCK=1` | Enable offline mock provider |
| `RND_CONFIG_DIR` | Config directory override |
| `RND_DATA_DIR` | Data directory override |
| `RND_DB` | SQLite database path override |
| `RND_CONFIG` | Config file path override |
| `RND_PROJECT` | Default project ID or path for CLI/MCP commands |
| `GITHUB_TOKEN` / `GH_TOKEN` | Optional GitHub token for read-only project context (issues/PRs); if unset, `gh auth token` is tried, then unauthenticated public access |

`RND_PROJECT` picks the project for CLI commands when `-p/--project` is omitted
and is the default project for `rnd mcp`; otherwise the configured
`default_project_id` or the current directory is used.
