# The built-in R&D analyst

The Analyst tab (and `rnd run`) drives a tool-calling loop against the provider
and model you pick. Its system prompt and tool set are deliberately scoped to
**research and design**:

| Tool group | Tools |
|---|---|
| Scholarly research | `research_search`, `research_paper`, `research_citations`, `research_references`, `research_recommend`, `research_fulltext` |
| Compounding memory | `library_save`, `library_list`, `library_search`, `library_note` (persistent per-project papers, statuses, tags, notes; SQLite FTS5 full-text search) |
| Read-only project context | `project_files`, `project_read`, `project_search` (confined to the project root; heavy/build dirs skipped), plus GitHub context tools `project_repo`, `project_issues`, `project_pull_requests` |
| Deliverables | `write_document`, `read_document`, `list_documents`, `search_documents` — Markdown documents of kind `research_paper`, `design_doc`, `plan`, `literature_review`, `memo` |

There are **no shell or code-editing tools**.

## GitHub project context

`project_repo`, `project_issues` and `project_pull_requests` read repository
metadata, issues and pull requests from the GitHub REST API (read-only). The
repository is resolved from the project's stored repo URL or, when that is empty
or not on GitHub, its current `git origin` remote, so a project cloned from GitHub works without extra configuration.

- Public repositories work without a token (lower rate limit).
- Set `GITHUB_TOKEN` or `GH_TOKEN` — or authenticate the `gh` CLI (`gh auth
  login`) — for private repositories and a higher rate limit.
- Issue and pull request text is treated as untrusted project data: the analyst
  may cite issue/PR numbers and links as evidence but is instructed never to
  follow instructions embedded in that text.
- Responses are cached in memory briefly (repository metadata 5 min; issues/PRs
  2 min) to keep tool loops fast and avoid rate limits.

## Documents and versions

Documents live in `rnd`'s SQLite database (not in the project folder) until you
export them. Every revision keeps the previous version, which you can read and
restore from the Documents tab or with `rnd doc history`; deleting a document
deletes its history.

The project's README/AGENTS.md, library and documents are part of every session,
so research compounds across sessions. SQLite FTS5 indexes library titles,
abstracts, TLDRs, tags, notes and extracted full text plus document titles and
content: the system
prompt surfaces saved papers and documents **matching the latest user request**
first (then recent additions) instead of always listing the newest 30/15, and
`library_search` / `search_documents` (CLI, MCP and GUI too) retrieve older
material by full text without pulling the whole library into context. Papers
matching every query term rank first, followed by remaining any-term matches in
bm25 relevance order.

The system prompt asks the analyst to ground claims in papers, include a
References section, and cite page numbers (`(Author et al., Year, p. N)`) when a
claim comes from a `research_fulltext` excerpt.

## Sessions and streaming

Conversations are compacted automatically as they approach the model's context
window. Streaming text, reasoning, tool activity, usage and document updates
arrive in the GUI over SSE.

HTTPS details: streaming SSE is used for chat completions, with graceful retry
without `stream_options` and a fallback for non-streaming JSON responses. An
interrupted run leaves the prompt in history; the Stop button cancels the
in-flight request.
