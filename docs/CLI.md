# CLI reference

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
rnd library note <paper_id> "finding to remember" [-p <project>]
rnd library remove <paper_id> [-p <project>]
rnd library export [--format bibtex|ris] [--status S] [--tag T] [-o file|-] [-p <project>]
rnd doc list [-p <project>] [--kind K] [--json]
rnd doc search <query...> [-p <project>] [--kind K] [--limit 10] [--json]
rnd doc show <document-id> [--version N] [--json]  # print Markdown to stdout (alias: read, cat)
rnd doc check <document-id> [--json]              # compare its citations with the library
rnd doc bibliography <document-id> [--insert] [--json]  # generate references; --insert updates the References section
rnd doc history <document-id> [--json]            # earlier versions, kept on every revision
rnd doc restore <document-id> <version>           # make one current again (undoable)
rnd doc import brief.md --kind literature_review [--title T] [-p <project>]
rnd doc update <document-id> brief.md             # replace the text, keep the old version
rnd doc export <document-id> [-o out.md|-] [--force]  # default: <project>/rnd-docs/<filename>; - = stdout
rnd source add <folder> [--allow-ai] [--keep-history] [--outside] [--include '*.md,*.txt'] [--exclude '*.go.txt'] [-p <project>]
rnd source search "cache layout" [--source <id>] [--include-private] [-n 10] [--json]
rnd source list | show <id> | refresh <id> | remove <id> [--delete-history]
rnd source access <id> on|off                     # let AI models read a linked folder, or stop them
rnd source exclude <id> '*.go.txt' | --clear         # leave files out of a folder already linked
rnd source keep-history <id> on|off
rnd source history <id> [file] [version]          # list kept versions, or print one
rnd providers | rnd models [--provider P] | rnd usage
rnd config path | show | get <key> [--reveal] | set <key> <value> | clear-cache
rnd run [-p <id|path>] -m provider/model "Ask the analyst…"   # synchronous analyst in the terminal
rnd mcp [--project <id|path>]                              # MCP stdio server for agent harnesses
rnd serve [--port 8765] [--no-auth]                        # local API + UI server (no browser)
rnd gui [--port 8765] [--no-open]                          # same, opens the browser
rnd doctor [--json]                                        # check config, database, providers and tools
rnd backup [file]                                          # single-file SQLite snapshot
rnd restore <file>                                         # restore a backup (keeps a safety copy)
rnd version                                                # print the version
```

## Paper references

`<ref>` is a paper ID from a search, a DOI, arXiv ID, Semantic Scholar hash,
OpenAlex ID, CorpusId or PMID. `paper`, `citations`, `references`, `recommend`, `pdf`
and `library add` also accept a title: an exact match is used if there is one,
otherwise the best search result, so check the title in the output. `library note`,
the MCP tools and the analyst accept only IDs.

## Projects

`-p` takes a project ID or folder. Without it, `rnd` uses `RND_PROJECT`, then the
configured default project, then the current directory.

A folder becomes a project when you run `rnd project add`, or the first time you
save to it (`library add`/`note`, `doc import`, `source add`, `rnd run`). Commands that only
read never register one: in a folder that is not a project they return an empty
result (`project_id` is `""` in JSON) and a note on stderr.

## Checking citations

`rnd doc check` lists the papers a document cites that are not in the project's library,
and the titles, authors and years that do not fit the identifier next to them. It works
offline. To look up an identifier that rnd does not know, use `rnd paper <id>`, or
`rnd library add <id>` to save the paper as well. `rnd doc import` and `rnd doc update`
print a note when something needs attention. See
[what is checked](ANALYST.md#citation-check).

## Bibliographies

`rnd doc bibliography <document-id>` builds a Markdown reference list from the papers
a document cites by identifier, using only what rnd has stored (saved papers and
known records). Add `--insert` to replace an existing References/Bibliography
section or append one; the previous document text stays in the version history.
Citations that rnd cannot resolve are reported and left out. `--json` returns the
entries, unresolved citations and Markdown. The same generation and insertion is
available in the Documents tab (**Bibliography**), the HTTP API
(`GET`/`POST /api/documents/{id}/bibliography`), the MCP tool
`generate_bibliography` and the analyst tool `document_bibliography`.

## Exporting documents

`rnd doc export` and **Export to project** in the GUI replace a file in `rnd-docs/`
only if it still holds a version of that document. If you edited the file, rnd keeps
it and says so: save your edits with `rnd doc update <document-id> <file>`, or replace
the file with `--force` (the GUI asks). rnd does not export through symbolic links in
`rnd-docs/`. With `-o` the file you name is always replaced.

## Linked folders

`rnd source add <folder>` makes a folder of notes, plans or PDFs searchable
without copying it. rnd indexes the files where they are and, before each search,
re-reads those whose size or modification time changed.

- **Files:** `*.md`, `*.txt`, `*.rst` and `*.pdf` unless you pass `--include`.
  `--exclude`, or `rnd source exclude` later, leaves out some of those.
  Text files can be up to 2 MB and PDFs up to 80 MB. Files git ignores are
  included. Secret files such as `.env`, symbolic links, hidden folders and
  `node_modules` are not. `rnd source show` lists files that could not be indexed.
- **Results** are passages, with their heading and line numbers or PDF page. At
  most three come from one file while other files still have matches. A result
  marked as a partial match lacks some of the search words.
- **AI access is off by default.** While it is off, the built-in analyst cannot
  read anything in the folder, including files it could read before you linked it.
  Turning it on lets the analyst's project tools read the indexed files, even if
  git ignores them; what it reads is sent to your model provider. Folders outside
  the project can be searched here but not by the analyst yet.
- `rnd source search` leaves out folders whose AI access is off, because rnd cannot
  tell you from an AI agent running the command. Add `--include-private` when you
  run it yourself, in a terminal outside any AI app: output shown in an AI chat or
  coding app goes to its provider too. This prevents accidents; an agent with a
  shell can open the files directly.
- **Unavailable folders** (an unplugged disk, for example) keep their index, and
  searches say that the text may be old.
- **`--keep-history`** stores each version of a text file that rnd notices. Edits
  between two checks are missed, so it does not replace a backup.

The index and kept versions are stored in `rnd.db`, so `rnd backup` files contain
that text too. Linked folders cannot overlap.

## Output modes

`--json` output is machine-friendly JSON on stdout; warnings go to stderr.

Add `--brief` to trim output for agent harnesses: `rnd search`, `rnd paper`,
`rnd citations`, `rnd references`, `rnd recommend`, `rnd library list` and
`rnd library search` drop abstracts (and long author lists) and return flat,
compact records; `rnd library … --brief` also trims notes to 500 characters.

`rnd doc list/search` accept `--kind` (`research_paper`, `design_doc`, `plan`,
`literature_review`, `memo`, plus aliases like `review`). Blank, stopword-only or
punctuation-only search queries are rejected with an explicit error. `rnd search`
with no `--source` queries all sources (`s2`, `openalex`, `arxiv`, `crossref`,
`pubmed`, `dblp`, `huggingface`).

## Bibliographic export

`rnd library export` writes saved papers as BibTeX (default) or RIS:

```bash
rnd library export -p <project>                    # BibTeX to stdout
rnd library export --format ris -o refs.ris        # RIS to a file
rnd library export --status used -o used.bib       # filter by reading status
rnd library export --tag decoding -o decoding.bib  # filter by tag
```

Citation keys are generated deterministically from first author, year and
title word (for example `leviathan2023fast`), with `a`, `b`, … suffixes for
collisions. The HTTP API exposes the same data at
`GET /api/projects/{id}/library/export?format=bibtex|ris&status=&tag=&download=1`,
and the GUI library tab has a **BibTeX** download button.

## Maintenance

### `rnd doctor`

Checks the config file and its permissions, data directory writability, the
SQLite database, configured cloud providers, keychain availability when enabled
and external tools (`pdftotext`,
`rg`, `git`, the browser opener). Warnings are advisory; errors exit non-zero.
Use `--json` for automation.

### `rnd backup` / `rnd restore`

`rnd backup [file]` writes a consistent single-file SQLite snapshot of projects,
library, notes, sessions, messages and documents using `VACUUM INTO`. The
default file name is `rnd-backup-YYYYMMDD-HHMMSS.db`.

`rnd restore <file>` validates the backup (SQLite header, `PRAGMA
integrity_check` and expected tables), snapshots the current database to
`<db>.before-restore-<timestamp>`, then atomically replaces the active database.
Stop other `rnd` processes before restoring.

## Shell completion

Cobra provides completion scripts for bash, zsh, fish and PowerShell:

```bash
rnd completion bash
rnd completion zsh
rnd completion fish
```
