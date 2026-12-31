// Package github is a small read-only GitHub REST client used to expose
// repository metadata, issues and pull requests as project context.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

const DefaultBaseURL = "https://api.github.com"

// Client is a minimal read-only GitHub API client with an in-memory TTL cache.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
	mu         sync.Mutex
	cache      map[string]cacheEntry
	now        func() time.Time
}

type cacheEntry struct {
	body    []byte
	expires time.Time
}

// New creates a client using GITHUB_TOKEN or GH_TOKEN, falling back to
// `gh auth token` when available, then unauthenticated requests.
func New() *Client {
	token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	if token == "" {
		token = strings.TrimSpace(os.Getenv("GH_TOKEN"))
	}
	if token == "" {
		token = ghAuthToken()
	}
	return NewWithBase(DefaultBaseURL, token)
}

// NewWithBase creates a client with an explicit API base URL and token. It is
// mainly useful for tests and GitHub Enterprise-style endpoints.
func NewWithBase(baseURL, token string) *Client {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return &Client{
		baseURL:    baseURL,
		token:      strings.TrimSpace(token),
		httpClient: &http.Client{Timeout: 20 * time.Second},
		cache:      make(map[string]cacheEntry),
		now:        time.Now,
	}
}

func ghAuthToken() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gh", "auth", "token").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Repo is the subset of GitHub repository metadata useful as project context.
type Repo struct {
	FullName      string    `json:"full_name"`
	Description   string    `json:"description"`
	DefaultBranch string    `json:"default_branch"`
	HTMLURL       string    `json:"html_url"`
	Language      string    `json:"language"`
	Stars         int       `json:"stargazers_count"`
	Forks         int       `json:"forks_count"`
	OpenIssues    int       `json:"open_issues_count"`
	Topics        []string  `json:"topics"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// User is a GitHub account reference.
type User struct {
	Login string `json:"login"`
}

// Label is a GitHub issue/PR label.
type Label struct {
	Name string `json:"name"`
}

// Issue is a GitHub issue (the REST issues endpoint also returns PRs, which
// the client filters out).
type Issue struct {
	Number      int             `json:"number"`
	Title       string          `json:"title"`
	State       string          `json:"state"`
	Body        string          `json:"body"`
	HTMLURL     string          `json:"html_url"`
	User        User            `json:"user"`
	Labels      []Label         `json:"labels"`
	Comments    int             `json:"comments"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
	PullRequest json.RawMessage `json:"pull_request,omitempty"`
}

// PullRequest is a GitHub pull request summary.
type PullRequest struct {
	Number    int        `json:"number"`
	Title     string     `json:"title"`
	State     string     `json:"state"`
	Draft     bool       `json:"draft"`
	Body      string     `json:"body"`
	HTMLURL   string     `json:"html_url"`
	User      User       `json:"user"`
	Labels    []Label    `json:"labels"`
	Head      BranchRef  `json:"head"`
	Base      BranchRef  `json:"base"`
	MergedAt  *time.Time `json:"merged_at"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// BranchRef is the branch reference on a pull request.
type BranchRef struct {
	Ref string `json:"ref"`
	SHA string `json:"sha"`
}

func validateRepoArgs(owner, repo string) error {
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(repo) == "" {
		return errors.New("github owner and repository are required")
	}
	return nil
}

func normalizeState(state string) (string, error) {
	state = strings.ToLower(strings.TrimSpace(state))
	if state == "" {
		return "open", nil
	}
	switch state {
	case "open", "closed", "all":
		return state, nil
	}
	return "", fmt.Errorf("invalid state %q (valid: open, closed, all)", state)
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return 20
	}
	if limit > 50 {
		return 50
	}
	return limit
}

func (c *Client) get(ctx context.Context, path string, ttl time.Duration) ([]byte, error) {
	full := c.baseURL + path
	if ttl > 0 {
		c.mu.Lock()
		if e, ok := c.cache[full]; ok && c.now().Before(e.expires) {
			body := append([]byte(nil), e.body...)
			c.mu.Unlock()
			return body, nil
		}
		c.mu.Unlock()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, full, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "rnd/0.3 (+https://github.com/kdsmith18542/rnd)")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("read github response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, githubAPIError(resp, raw)
	}
	if ttl > 0 {
		c.mu.Lock()
		c.cache[full] = cacheEntry{body: append([]byte(nil), raw...), expires: c.now().Add(ttl)}
		c.mu.Unlock()
	}
	return raw, nil
}

func githubAPIError(resp *http.Response, raw []byte) error {
	var payload struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(raw, &payload)
	msg := strings.TrimSpace(payload.Message)
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return fmt.Errorf("github authentication failed (%s); check GITHUB_TOKEN/GH_TOKEN", msg)
	case http.StatusNotFound:
		return fmt.Errorf("github: %s (repository not found or private; set GITHUB_TOKEN/GH_TOKEN or run `gh auth login`)", msg)
	case http.StatusForbidden:
		if resp.Header.Get("X-RateLimit-Remaining") == "0" {
			hint := ""
			if reset := resp.Header.Get("X-RateLimit-Reset"); reset != "" {
				hint = " until reset " + reset
			}
			return fmt.Errorf("github API rate limit exceeded%s; set GITHUB_TOKEN or run `gh auth login` for a higher limit", hint)
		}
	}
	return fmt.Errorf("github API error %d: %s", resp.StatusCode, msg)
}

// Repo fetches repository metadata.
func (c *Client) Repo(ctx context.Context, owner, repo string) (*Repo, error) {
	if err := validateRepoArgs(owner, repo); err != nil {
		return nil, err
	}
	path := fmt.Sprintf("/repos/%s/%s", url.PathEscape(owner), url.PathEscape(repo))
	raw, err := c.get(ctx, path, 5*time.Minute)
	if err != nil {
		return nil, err
	}
	var out Repo
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode github repository: %w", err)
	}
	return &out, nil
}

// Issues returns issues (excluding pull requests) updated most recently first.
func (c *Client) Issues(ctx context.Context, owner, repo, state string, limit int) ([]Issue, error) {
	if err := validateRepoArgs(owner, repo); err != nil {
		return nil, err
	}
	st, err := normalizeState(state)
	if err != nil {
		return nil, err
	}
	limit = clampLimit(limit)
	path := fmt.Sprintf("/repos/%s/%s/issues?state=%s&sort=updated&direction=desc&per_page=%d",
		url.PathEscape(owner), url.PathEscape(repo), st, limit)
	raw, err := c.get(ctx, path, 2*time.Minute)
	if err != nil {
		return nil, err
	}
	var all []Issue
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, fmt.Errorf("decode github issues: %w", err)
	}
	out := make([]Issue, 0, len(all))
	for _, is := range all {
		if len(is.PullRequest) > 0 && string(is.PullRequest) != "null" {
			continue
		}
		out = append(out, is)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// PullRequests returns pull requests updated most recently first.
func (c *Client) PullRequests(ctx context.Context, owner, repo, state string, limit int) ([]PullRequest, error) {
	if err := validateRepoArgs(owner, repo); err != nil {
		return nil, err
	}
	st, err := normalizeState(state)
	if err != nil {
		return nil, err
	}
	limit = clampLimit(limit)
	path := fmt.Sprintf("/repos/%s/%s/pulls?state=%s&sort=updated&direction=desc&per_page=%d",
		url.PathEscape(owner), url.PathEscape(repo), st, limit)
	raw, err := c.get(ctx, path, 2*time.Minute)
	if err != nil {
		return nil, err
	}
	var out []PullRequest
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode github pull requests: %w", err)
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

var (
	reSCPRepo   = regexp.MustCompile(`^(?:[^@\s]+@)?(?:www\.)?github\.com:([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?/?$`)
	reGitSuffix = regexp.MustCompile(`(?i)\.git$`)
)

// ParseRepoURL extracts owner and repository from common GitHub remote URLs:
// https://github.com/owner/repo(.git), git@github.com:owner/repo.git,
// ssh://git@github.com/owner/repo.git and github.com/owner/repo.
func ParseRepoURL(raw string) (owner, repo string, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", false
	}
	if m := reSCPRepo.FindStringSubmatch(s); m != nil {
		owner, repo = m[1], reGitSuffix.ReplaceAllString(m[2], "")
		return owner, repo, owner != "" && repo != ""
	}
	if strings.HasPrefix(strings.ToLower(s), "github.com/") || strings.HasPrefix(strings.ToLower(s), "www.github.com/") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", "", false
	}
	host := strings.ToLower(u.Hostname())
	if host != "github.com" && host != "www.github.com" {
		return "", "", false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	owner = parts[0]
	repo = reGitSuffix.ReplaceAllString(parts[1], "")
	if owner == "" || repo == "" {
		return "", "", false
	}
	return owner, repo, true
}

// RemoteURL returns the origin remote URL of a git working tree, or "".
func RemoteURL(dir string) string {
	if strings.TrimSpace(dir) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ResolveProjectRepo resolves the GitHub owner/repository for a project from
// its stored repo URL or, when that is empty, its git origin remote.
func ResolveProjectRepo(repoURL, projectPath string) (owner, repo string, err error) {
	raw := strings.TrimSpace(repoURL)
	if raw == "" {
		raw = RemoteURL(projectPath)
	}
	if raw == "" {
		return "", "", errors.New("no GitHub repository configured: add a git origin remote pointing to github.com or set the project's repo URL")
	}
	owner, repo, ok := ParseRepoURL(raw)
	if !ok {
		return "", "", fmt.Errorf("project repository %q is not a GitHub repository", raw)
	}
	return owner, repo, nil
}
