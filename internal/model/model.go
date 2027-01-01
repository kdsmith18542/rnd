package model

import "time"

// ---- Research ----

type Author struct {
	Name string `json:"name"`
	ID   string `json:"id,omitempty"`
}

type Paper struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Abstract    string   `json:"abstract,omitempty"`
	Year        int      `json:"year,omitempty"`
	PubDate     string   `json:"publication_date,omitempty"`
	Venue       string   `json:"venue,omitempty"`
	Authors     []Author `json:"authors,omitempty"`
	CitationCnt int      `json:"citation_count,omitempty"`
	RefCount    int      `json:"reference_count,omitempty"`
	Influential int      `json:"influential_citation_count,omitempty"`
	TLDR        string   `json:"tldr,omitempty"`
	Fields      []string `json:"fields_of_study,omitempty"`
	URL         string   `json:"url,omitempty"`
	PDFURL      string   `json:"pdf_url,omitempty"`
	DOI         string   `json:"doi,omitempty"`
	ArxivID     string   `json:"arxiv_id,omitempty"`
	S2ID        string   `json:"s2_id,omitempty"`
	OpenAlexID  string   `json:"openalex_id,omitempty"`
	CorpusID    string   `json:"corpus_id,omitempty"`
	PubMedID    string   `json:"pubmed_id,omitempty"`
	Sources     []string `json:"sources,omitempty"`
	Score       float64  `json:"score,omitempty"`
}

type Citation struct {
	Paper         *Paper   `json:"paper"`
	Contexts      []string `json:"contexts,omitempty"`
	Intents       []string `json:"intents,omitempty"`
	IsInfluential bool     `json:"is_influential,omitempty"`
	Source        string   `json:"source,omitempty"`
}

type Note struct {
	ID        int64     `json:"id"`
	ProjectID string    `json:"project_id"`
	PaperID   string    `json:"paper_id"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

type LibraryItem struct {
	Paper   *Paper    `json:"paper"`
	Status  string    `json:"status"`
	Tags    []string  `json:"tags,omitempty"`
	AddedAt time.Time `json:"added_at"`
	Notes   []Note    `json:"notes,omitempty"`
	Snippet string    `json:"snippet,omitempty"` // matching full-text excerpt for search results
}

// ---- Projects ----

type Project struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Path         string    `json:"path"`
	RepoURL      string    `json:"repo_url,omitempty"`
	DefaultModel string    `json:"default_model,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// ---- Sessions / R&D agent ----

type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // raw JSON string
}

type Usage struct {
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	TotalTokens      int     `json:"total_tokens"`
	ReasoningTokens  int     `json:"reasoning_tokens,omitempty"`
	Cost             float64 `json:"cost,omitempty"`
}

type Message struct {
	ID         int64      `json:"id"`
	SessionID  string     `json:"session_id,omitempty"`
	Role       string     `json:"role"` // user | assistant | tool | system
	Content    string     `json:"content,omitempty"`
	Reasoning  string     `json:"reasoning,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
	Usage      *Usage     `json:"usage,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

type Session struct {
	ID          string    `json:"id"`
	ProjectID   string    `json:"project_id"`
	Title       string    `json:"title"`
	Model       string    `json:"model"`
	Summary     string    `json:"summary,omitempty"`
	SummaryUpto int64     `json:"summary_upto,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Running     bool      `json:"running,omitempty"` // runtime-only flag
}

// ---- Deliverables (plans, design docs, papers) ----

const (
	DocKindPaper  = "research_paper"
	DocKindDesign = "design_doc"
	DocKindPlan   = "plan"
	DocKindReview = "literature_review"
	DocKindMemo   = "memo"
)

type Document struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	SessionID string    `json:"session_id,omitempty"`
	Title     string    `json:"title"`
	Kind      string    `json:"kind"`
	Filename  string    `json:"filename"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// DocumentVersion is an earlier state of a document, kept when it is revised.
// Versions count up from 1; the live document is the one after the newest.
type DocumentVersion struct {
	DocumentID string    `json:"document_id"`
	Version    int       `json:"version"`
	SessionID  string    `json:"session_id,omitempty"`
	Title      string    `json:"title"`
	Kind       string    `json:"kind"`
	Bytes      int       `json:"bytes"`
	Content    string    `json:"content,omitempty"` // omitted in listings
	SavedAt    time.Time `json:"saved_at"`          // when this version was written
}

// DocumentSummary is the list-view form of a document (without content).
type DocumentSummary struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	SessionID string    `json:"session_id,omitempty"`
	Title     string    `json:"title"`
	Kind      string    `json:"kind"`
	Filename  string    `json:"filename"`
	Bytes     int       `json:"bytes"`
	Snippet   string    `json:"snippet,omitempty"` // highlighted match excerpt (search results only)
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ---- Providers / usage ----

type ModelInfo struct {
	Ref           string  `json:"ref"` // provider/model
	Provider      string  `json:"provider"`
	ID            string  `json:"id"`
	Name          string  `json:"name,omitempty"`
	ContextLength int     `json:"context_length,omitempty"`
	InputPrice    float64 `json:"input_price,omitempty"`  // USD per 1M tokens
	OutputPrice   float64 `json:"output_price,omitempty"` // USD per 1M tokens
}

type UsageMeter struct {
	Label    string  `json:"label"`
	Kind     string  `json:"kind,omitempty"` // percent | credits | text
	Percent  float64 `json:"percent,omitempty"`
	Status   string  `json:"status,omitempty"`
	ResetsAt string  `json:"resets_at,omitempty"`
	Detail   string  `json:"detail,omitempty"`
	Used     float64 `json:"used,omitempty"`
	Limit    float64 `json:"limit,omitempty"`
}

type ProviderUsage struct {
	Provider   string       `json:"provider"`
	Name       string       `json:"name,omitempty"`
	Configured bool         `json:"configured"`
	Meters     []UsageMeter `json:"meters,omitempty"`
	Note       string       `json:"note,omitempty"`
	Error      string       `json:"error,omitempty"`
}

// ProviderStatus is the public (secret-free) view of a provider.
type ProviderStatus struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Configured     bool   `json:"configured"`
	BaseURL        string `json:"base_url,omitempty"`
	UsageSupported bool   `json:"usage_supported"`
	Note           string `json:"note,omitempty"`
}

// ---- Events ----

type Event struct {
	Type      string         `json:"type"`
	SessionID string         `json:"session_id,omitempty"`
	ProjectID string         `json:"project_id,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
	Time      time.Time      `json:"time"`
}

// ---- Sources ----

// SourceKindFolder is a folder on disk that rnd indexes in place.
const SourceKindFolder = "folder"

// Source statuses. An unavailable source keeps its index, which may be old.
const (
	SourceOK          = "ok"
	SourceUnavailable = "unavailable"
)

// Source is something a project can search besides its papers and documents.
type Source struct {
	ID           string    `json:"id"`
	ProjectID    string    `json:"project_id"`
	Kind         string    `json:"kind"`
	Title        string    `json:"title"`
	Location     string    `json:"location"` // absolute path, symlinks resolved
	Include      []string  `json:"include"`  // file name patterns
	Exclude      []string  `json:"exclude"`  // patterns left out even if included
	AIAccess     bool      `json:"ai_access"`
	KeepHistory  bool      `json:"keep_history"`
	Status       string    `json:"status"`
	StatusDetail string    `json:"status_detail,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	CheckedAt    time.Time `json:"checked_at"`
	Files        int       `json:"files"`
	Passages     int       `json:"passages"`
	Problems     int       `json:"problems"` // files that could not be indexed
}

// SourceFile is the indexed state of one file in a source.
type SourceFile struct {
	Path      string    `json:"path"` // relative to the source, slash-separated
	Size      int64     `json:"size"`
	MtimeNS   int64     `json:"-"`
	Hash      string    `json:"hash,omitempty"`
	Pages     int       `json:"pages,omitempty"`
	Problem   string    `json:"problem,omitempty"` // why it has no passages
	Splitter  int       `json:"-"`                 // passage format version
	IndexedAt time.Time `json:"indexed_at"`
}

// Passage is a searchable piece of a source file. Text files have a line
// range, PDFs a page.
type Passage struct {
	Heading   string `json:"heading,omitempty"` // heading path, "A > B"
	Text      string `json:"text"`
	LineStart int    `json:"line_start,omitempty"`
	LineEnd   int    `json:"line_end,omitempty"`
	Page      int    `json:"page,omitempty"`
}

// PassageHit is a search result.
type PassageHit struct {
	SourceID string `json:"source_id"`
	Path     string `json:"path"`
	Partial  bool   `json:"partial"` // some search words are missing
	Preview  string `json:"preview"` // the part of the text that matched
	Passage
}

// SourceRevision is the text a file had at some earlier (or the latest) check.
type SourceRevision struct {
	Path     string    `json:"path"`
	Revision int       `json:"revision"`
	Bytes    int       `json:"bytes"`
	Content  string    `json:"content,omitempty"` // omitted in listings
	SeenAt   time.Time `json:"seen_at"`
}
