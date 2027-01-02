export interface Author {
  name: string;
  id?: string;
}

export interface Paper {
  id: string;
  title: string;
  abstract?: string;
  year?: number;
  publication_date?: string;
  venue?: string;
  authors?: Author[];
  citation_count?: number;
  reference_count?: number;
  influential_citation_count?: number;
  tldr?: string;
  fields_of_study?: string[];
  url?: string;
  pdf_url?: string;
  doi?: string;
  arxiv_id?: string;
  s2_id?: string;
  openalex_id?: string;
  corpus_id?: string;
  pubmed_id?: string;
  sources?: string[];
  score?: number;
}

export interface Citation {
  paper: Paper;
  contexts?: string[];
  intents?: string[];
  is_influential?: boolean;
  source?: string;
}

export interface Note {
  id: number;
  project_id: string;
  paper_id: string;
  body: string;
  created_at: string;
}

export interface LibraryItem {
  paper: Paper;
  status: string;
  tags?: string[];
  added_at: string;
  notes?: Note[];
  snippet?: string;
}

export interface SearchResult {
  query: string;
  papers: Paper[];
  warnings?: string[];
  per_source?: Record<string, number>;
}

export interface RelatedResult {
  paper_id: string;
  source: string;
  items: Citation[];
  warnings?: string[];
}

export interface RecommendResult {
  paper_id: string;
  source: string;
  papers: Paper[];
  warnings?: string[];
}

export interface FulltextResult {
  paper_id: string;
  title?: string;
  pdf_url?: string;
  pdf_path?: string;
  text: string;
  chars: number;
  pages?: number;
  truncated: boolean;
}

export interface Project {
  id: string;
  name: string;
  path: string;
  repo_url?: string;
  default_model?: string;
  created_at: string;
  updated_at: string;
}

export interface ToolCall {
  id: string;
  name: string;
  arguments: string;
}

export interface Usage {
  prompt_tokens: number;
  completion_tokens: number;
  total_tokens: number;
  reasoning_tokens?: number;
  cost?: number;
}

export interface Message {
  id: number;
  session_id?: string;
  role: 'user' | 'assistant' | 'tool' | 'system';
  content?: string;
  reasoning?: string;
  tool_calls?: ToolCall[];
  tool_call_id?: string;
  name?: string;
  usage?: Usage;
  created_at: string;
}

export interface Session {
  id: string;
  project_id: string;
  title: string;
  model: string;
  running?: boolean;
  created_at: string;
  updated_at: string;
}

export interface DocumentSummary {
  id: string;
  project_id: string;
  session_id?: string;
  title: string;
  kind: string;
  filename: string;
  bytes: number;
  snippet?: string;
  created_at: string;
  updated_at: string;
}

export interface DocumentFull {
  id: string;
  project_id: string;
  session_id?: string;
  title: string;
  kind: string;
  filename: string;
  content: string;
  created_at: string;
  updated_at: string;
}

export interface DocumentVersion {
  document_id: string;
  version: number;
  title: string;
  kind: string;
  bytes: number;
  content?: string;
  saved_at: string;
}

export interface CitedPaper {
  ref: string;
  status: 'saved' | 'not_saved' | 'unknown';
  lines: number[];
  paper_id?: string;
  title?: string;
  author_year?: string;
  differences?: { line: number; field: string; written: string; recorded: string }[];
}

export interface CitationReport {
  papers: CitedPaper[];
  unmatched: { text: string; lines: number[] }[];
  matched: number;
  summary: { papers: number; saved: number; not_saved: number; unknown: number; differs: number; unmatched: number };
}

export interface BibliographyEntry {
  paper_id: string;
  ref: string;
  title: string;
  authors?: string[];
  year?: number;
  venue?: string;
  url?: string;
  doi?: string;
  arxiv_id?: string;
  text: string;
}

export interface Bibliography {
  entries: BibliographyEntry[];
  unresolved?: string[];
}

export interface ModelInfo {
  ref: string;
  provider: string;
  id: string;
  name?: string;
  context_length?: number;
  input_price?: number;
  output_price?: number;
}

export interface ProviderStatus {
  id: string;
  name: string;
  configured: boolean;
  base_url?: string;
  usage_supported: boolean;
  note?: string;
}

export interface UsageMeter {
  label: string;
  kind?: string;
  percent?: number;
  status?: string;
  resets_at?: string;
  detail?: string;
  used?: number;
  limit?: number;
}

export interface ProviderUsage {
  provider: string;
  name?: string;
  configured: boolean;
  meters?: UsageMeter[];
  note?: string;
  error?: string;
}

export interface PublicConfig {
  semantic_scholar_api_key_set: boolean;
  semantic_scholar_api_key_hint?: string;
  openalex_api_key_set: boolean;
  openalex_api_key_hint?: string;
  openalex_email: string;
  opencode_api_key_set: boolean;
  opencode_api_key_hint?: string;
  opencode_base_url: string;
  openrouter_api_key_set: boolean;
  openrouter_api_key_hint?: string;
  openrouter_base_url: string;
  mimo_api_key_set: boolean;
  mimo_api_key_hint?: string;
  mimo_base_url: string;
  mimo_models?: string[];
  default_model?: string;
  fallback_models?: string[];
  max_run_tokens?: number;
  max_run_cost?: number;
  config_path: string;
  data_dir: string;
  enable_mock: boolean;
}

export interface RndDocumentUpdate {
  id: string;
  title: string;
  kind: string;
  filename: string;
  bytes: number;
  updated: boolean;
  session_id?: string;
}

export interface RndEvent {
  type: string;
  session_id?: string;
  project_id?: string;
  data?: any;
  time?: string;
}

export type Tab = 'research' | 'analyst' | 'documents';
