# Research sources

| Source | Auth | What it provides |
|---|---|---|
| **Semantic Scholar Graph API** | optional free key | search, paper details, citations (with contexts), references, recommendations, TLDRs. Without a key the shared unauthenticated pool frequently returns HTTP 429; a free key raises your limit to 1 request/second |
| **OpenAlex** | optional free key, recommended | broad open metadata, abstract reconstruction, OA PDF links, citations/related works fallbacks. OpenAlex retired the `mailto` polite pool in February 2026; without a [free key](https://openalex.org/settings/api) only a small daily budget is available |
| **arXiv** | none | freshest preprints, PDFs |
| **Crossref** | none (set the contact email for the polite pool) | broad DOI metadata, authors, venue, citation counts and PDF links |
| **PubMed / Europe PMC** | none | biomedical literature via Europe PMC, including PubMed IDs, abstracts, journal metadata and open-access PDF links |
| **DBLP** | none | computer science venues and authors, bibliographic metadata, DOI and PDF links |
| **Hugging Face Papers** | none | trending and recent machine-learning papers with summaries, AI keywords, authors and arXiv PDFs |

## Search and caching behavior

Search merges and de-duplicates results by DOI / arXiv ID / S2 ID / OpenAlex ID.
Records with the same title are merged too, unless their DOIs or arXiv IDs conflict,
their first authors differ or their years are far apart. Search re-ranks results
with weighted reciprocal-rank scores and warns (without failing) when one source is
unavailable.

Responses are cached in SQLite (`search` 24 h, papers 7 d, citation lists 72 h);
`--fresh` bypasses the cache.

## Rate limits

Rate limits are enforced per source and **persisted in SQLite**, so repeated CLI
invocations (including agent scripts) share one pacing instead of each starting
with a fresh burst:

- Semantic Scholar: 1 req/s with a key; without a key each search makes a
  single quick S2 attempt and falls back to the other sources immediately when
  it is rate-limited.
- arXiv: one request per 3 s.
- OpenAlex: 10 req/s.
- Crossref: one request per 0.5 s (the contact email is sent as `mailto` for the polite pool).
- PubMed/Europe PMC: one request per 0.25 s.
- DBLP: one request per second.
- Hugging Face Papers: one request per 0.5 s.

All sources are queried by default. Use `--source` (`rnd search`) or the
`sources` parameter (MCP, HTTP API, analyst) to pick a subset: `s2`, `openalex`,
`arxiv`, `crossref`, `pubmed` (aliases `europepmc`, `europe-pmc`, `pmc`),
`dblp`, `huggingface` (aliases `hf`, `huggingface-papers`). `pubmed:` PMIDs also
resolve through Europe PMC when OpenAlex and Semantic Scholar do not have the
record.

arXiv queries drop stopwords and fall back from a strict AND to an OR form when
the strict query has no hits. When a Semantic Scholar key is configured it is
preferred for citations/recommendations; otherwise OpenAlex answers first and
S2 is the fallback.

## Full text

`research_fulltext` / `rnd pdf --text` downloads the open-access PDF (the listed
link first, then arXiv, OpenAlex and, when an email is set, Unpaywall if that
link does not yield a PDF), stores it in the
[data directory](ARCHITECTURE.md#data-locations), extracts text with `pdftotext`
(up to two minutes per PDF) and can return the passages that best match a query.
When `pdftotext` is not installed — or fails on a file — a built-in pure-Go PDF
reader extracts the text instead and keeps page breaks for page citations.

PDF links are followed only to public internet addresses, redirects included. A PDF on
your own computer or network can be added with `rnd source add` instead.

Extracted text is saved in SQLite and indexed into the library FTS5 search, so
`rnd library search` and the GUI library search match passages in the full text
as well as titles, abstracts, notes and tags, and show a matching excerpt. `research_fulltext` query results include 1-based PDF
page numbers, which lets the analyst cite `(Author et al., Year, p. N)`.

`rnd doctor` reports whether `pdftotext` is installed. Installing `poppler-utils`
is optional and gives better results on complex layouts and scanned-style text.
