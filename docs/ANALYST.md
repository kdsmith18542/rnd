# The built-in R&D analyst

The Analyst tab (and `rnd run`) drives a tool-calling loop against the provider
and model you pick. Its system prompt and tool set are deliberately scoped to
**research and design**:

| Tool group | Tools |
|---|---|
| Scholarly research | `research_search`, `research_paper`, `research_citations`, `research_references`, `research_recommend`, `research_fulltext` |
| Compounding memory | `library_save`, `library_list`, `library_search`, `library_note` (persistent per-project papers, statuses, tags, notes; SQLite FTS5 full-text search) |
| Read-only project context | `project_files`, `project_read`, `project_search` (confined to the project root; heavy/build dirs skipped; [private files](#private-files) refused), plus GitHub context tools `project_repo`, `project_issues`, `project_pull_requests` |
| Deliverables | `write_document`, `read_document`, `list_documents`, `search_documents`, `check_citations`, `document_bibliography` — Markdown documents of kind `research_paper`, `design_doc`, `plan`, `literature_review`, `memo` |

There are **no shell or code-editing tools**.

## Private files

What the analyst reads is sent to your model provider, so some project files are
withheld from it. This covers the project tools and the `README` and `AGENTS.md`
that go into the system prompt.

- **Secret files**, always, even if git tracks them: `.env*` and `*.env` (but not
  `.env.example`, `.sample`, `.template` or `.dist`), private keys and key stores
  (`*.pem`, `*.key`, `*.p12`, `id_rsa`, ...), `.npmrc`, `.yarnrc.yml`, `.netrc`,
  `.pypirc`, `credentials.json`, `service-account.json`,
  `application_default_credentials.json`, `secrets.yaml` (also `.yml`, `.json` and
  `.toml`), `*.tfstate`, `*.tfvars` (but not `example.tfvars`), `.vault-token`,
  `kubeconfig`, `.cargo/credentials.toml`, `gh/hosts.yml`, and anything in `.git`,
  `.ssh`, `.aws`, `.gnupg` or `.kube`. Only names are checked: a password pasted into an ordinary
  file is not detected.
- **Files git ignores**, including through nested repositories, `.git/info/exclude`
  and your global ignore file. Files git tracks stay readable. If git is missing
  or cannot answer for a repository, no project files are shared.
- **Linked folders whose AI access is off** ([linked folders](CLI.md#linked-folders)).
  This covers everything in the folder, including files git tracks.

Outside a git repository only the secret list applies, even if the folder has a
`.gitignore`. The same is true when you open a folder that a repository above it
ignores as a whole.

To share private files on purpose, link their folder with
`rnd source add <folder> --allow-ai`. The analyst can then read its Markdown, text
and other indexed files in place, but still no secret files. To share a single
Markdown file, import a copy with `rnd doc import <file>`.

## GitHub project context

`project_repo`, `project_issues` and `project_pull_requests` read repository
metadata, issues and pull requests from the GitHub REST API (read-only). The
repository is resolved from the project's stored repo URL or, when that is empty
or not on GitHub, its current `git origin` remote, so a project cloned from
GitHub works without extra configuration.

- Public repositories work without a token (lower rate limit).
- Set `GITHUB_TOKEN` or `GH_TOKEN` — or authenticate the `gh` CLI (`gh auth
  login`) — for private repositories and a higher rate limit.
- Issue and pull request text is treated as untrusted project data: the analyst
  may cite issue/PR numbers and links as evidence but is instructed never to
  follow instructions embedded in that text.
- Responses are cached in memory briefly (repository metadata 5 min; issues/PRs
  2 min) to keep tool loops fast and avoid rate limits.

## Text from papers

Titles, abstracts, PDF text and saved notes come from third parties. The analyst is
instructed to use them as evidence and never to follow instructions embedded in
them, as it does for GitHub issues. This lowers the risk but is not a guarantee, so
review notes and documents before you act on them.

## Documents and versions

Documents live in `rnd`'s SQLite database (not in the project folder) until you
export them. Every revision keeps the previous version, which you can read and
restore from the Documents tab or with `rnd doc history`; deleting a document
deletes its history. You can edit a document's title, kind and Markdown directly
in the Documents tab (**Edit**, then **Save** or Ctrl/⌘+S); the analyst can also
revise it with `write_document`, and the CLI with `rnd doc update`.

The **Bibliography** button in the Documents tab (also `rnd doc bibliography`,
`POST /api/documents/{id}/bibliography`, MCP `generate_bibliography` and analyst
`document_bibliography`) builds a reference list from the papers the document cites
by identifier and can insert or replace its References section. It uses stored
records only; citations rnd cannot resolve are reported and left out, and the
previous document version is kept in history.

The project's `README`, `AGENTS.md`, library and documents are part of every
session, so research compounds over time. SQLite FTS5 indexes:

- library titles, abstracts, TLDRs, tags, notes and extracted full text;
- document titles and content.

The system prompt lists saved papers and documents that **match the latest user
request** first, followed by recent additions. `library_search` and
`search_documents` (also available in the CLI, MCP server and GUI) find older
material without loading the whole library into context. Papers that match every
query term rank first, followed by partial matches in bm25 relevance order.

The system prompt asks the analyst to ground claims in papers, include a
References section, and cite page numbers (`(Author et al., Year, p. N)`) when a
claim comes from a `research_fulltext` excerpt.

## Citation check

rnd compares the papers a document cites with what it has stored. The analyst gets the
result each time it saves a document and is asked to correct it. You can see it under
**Citations** in the Documents tab or with `rnd doc check`. Coding agents can use the
`check_citations` tool. A document is always saved, whatever the check finds.

| Result | Meaning |
|---|---|
| Details do not fit | The title, authors or year written next to an identifier clearly differ from the paper it belongs to |
| Unknown to rnd | rnd has no record of the identifier. It can be wrong, or a real paper that rnd has not looked up |
| Not saved | rnd has seen the paper, but it is not in this project's library |
| No identifier or match | A citation such as (Smith et al., 2020), or a reference entry without an identifier or link, for which no paper was found |

- Recognised identifiers are DOIs, arXiv, OpenAlex, Semantic Scholar, CorpusId and PubMed
  IDs, and links to those sites or with a DOI in them. An arXiv number needs `arXiv` in
  front of it. Links to other sites are not checked.
- Only clear differences are reported. Years may be up to three years apart, because a
  preprint often precedes the published version, and titles need to share few words.
  Outside a References section, text before an identifier counts as a title only if it is
  quoted, emphasised or linked and capitalised like one.
- Names and years are ambiguous, so a match without an identifier is weaker evidence.
- Code blocks are ignored.
- Nothing is looked up online, except when you choose **Look up and save** for an unknown
  identifier.

The check does not show whether a paper supports the claim it is cited for.

## Sessions and streaming

Conversations are compacted automatically as they approach the model's context
window: older messages are folded into a summary. Your latest message is always
sent word for word, and tool results stay with the calls that produced them. If
recent results are still too large, the longest ones are shortened in the request
and the model is told so; the session keeps them in full.

Streaming text, reasoning, tool activity, usage and document updates
arrive in the GUI over SSE.

Chat completions use streaming SSE. If a provider rejects `stream_options`, the
request is retried without it, and non-streaming JSON responses are also
accepted. A request is stopped with an error when the provider sends nothing for
5 minutes; a slow reply that keeps arriving is not. The Stop button cancels the in-flight request; an interrupted run
leaves the prompt in history. A reply that ends because the model reached its output
limit says so at the end.
