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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kdsmith18542/rnd/internal/version"
)

const DefaultBaseURL = "https://api.github.com"

// Client is a minimal read-only GitHub API client with an in-memory TTL cache.
type Client struct {
	baseURL    string
	token      func() string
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
// `gh auth token` when available, then unauthenticated requests. The token is
// looked up on the first request, so startup never waits for the gh CLI.
func New() *Client {
	c := NewWithBase(DefaultBaseURL, "")
	c.token = sync.OnceValue(lookupToken)
	return c
}

func lookupToken() string {
	for _, name := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if token := strings.TrimSpace(os.Getenv(name)); token != "" {
			return token
		}
	}
	return ghAuthToken()
}

// NewWithBase creates a client with an explicit API base URL and token. It is
// mainly useful for tests and GitHub Enterprise-style endpoints.
func NewWithBase(baseURL, token string) *Client {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	token = strings.TrimSpace(token)
	return &Client{
		baseURL:    baseURL,
		token:      func() string { return token },
		httpClient: &http.Client{Timeout: 20 * time.Second},
		cache:      make(map[string]cacheEntry),
		now:        time.Now,
	}
}

// ghAuthToken pins the host: gh may default to a GitHub Enterprise host, whose
// token must not be sent to api.github.com.
func ghAuthToken() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gh", "auth", "token", "--hostname", "github.com").Output()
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

var (
	reOwnerName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	reRepoName  = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

func validateRepoArgs(owner, repo string) error {
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(repo) == "" {
		return errors.New("github owner and repository are required")
	}
	if !reOwnerName.MatchString(owner) || !reRepoName.MatchString(repo) || repo == "." || repo == ".." {
		return fmt.Errorf("invalid github repository %q", owner+"/"+repo)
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
	req.Header.Set("User-Agent", "rnd/"+version.Version+" (+https://github.com/kdsmith18542/rnd)")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token := c.token(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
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
	case http.StatusForbidden, http.StatusTooManyRequests:
		retryAfter := resp.Header.Get("Retry-After")
		if resp.StatusCode == http.StatusTooManyRequests || retryAfter != "" || resp.Header.Get("X-RateLimit-Remaining") == "0" {
			hint := ""
			if secs, err := strconv.Atoi(retryAfter); err == nil {
				hint = fmt.Sprintf("; retry after %ds", secs)
			} else if reset, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
				hint = " until " + time.Unix(reset, 0).UTC().Format(time.RFC3339)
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

const (
	issuesPageSize = 50
	maxIssuePages  = 5
)

// Issues returns issues (excluding pull requests) updated most recently first.
// GitHub's issues endpoint mixes in pull requests, so further pages are read
// until limit issues are found. incomplete reports that the page cap was
// reached first and older issues may exist.
func (c *Client) Issues(ctx context.Context, owner, repo, state string, limit int) (issues []Issue, incomplete bool, err error) {
	if err := validateRepoArgs(owner, repo); err != nil {
		return nil, false, err
	}
	st, err := normalizeState(state)
	if err != nil {
		return nil, false, err
	}
	limit = clampLimit(limit)
	out := make([]Issue, 0, limit)
	seen := make(map[int]bool)
	for page := 1; page <= maxIssuePages; page++ {
		path := fmt.Sprintf("/repos/%s/%s/issues?state=%s&sort=updated&direction=desc&per_page=%d&page=%d",
			url.PathEscape(owner), url.PathEscape(repo), st, issuesPageSize, page)
		raw, err := c.get(ctx, path, 2*time.Minute)
		if err != nil {
			return nil, false, err
		}
		var batch []Issue
		if err := json.Unmarshal(raw, &batch); err != nil {
			return nil, false, fmt.Errorf("decode github issues: %w", err)
		}
		for _, is := range batch {
			// An issue can move between pages when it is updated mid-listing.
			if seen[is.Number] || (len(is.PullRequest) > 0 && string(is.PullRequest) != "null") {
				continue
			}
			seen[is.Number] = true
			out = append(out, is)
			if len(out) == limit {
				return out, false, nil
			}
		}
		if len(batch) < issuesPageSize {
			return out, false, nil
		}
	}
	return out, true, nil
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
	reSCPRepo   = regexp.MustCompile(`(?i)^(?:[^@\s/]+@)?(?:www\.)?github\.com:/?([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?/?$`)
	reGitSuffix = regexp.MustCompile(`(?i)\.git$`)
)

// ParseRepoURL extracts owner and repository from common GitHub remote URLs:
// https://github.com/owner/repo(.git), git@github.com:owner/repo.git,
// ssh://git@github.com/owner/repo.git, ssh://git@ssh.github.com:443/owner/repo.git
// and github.com/owner/repo.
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
	if host != "github.com" && host != "www.github.com" && host != "ssh.github.com" {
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

var (
	reHTTPUserinfo = regexp.MustCompile(`(?i)^(https?://)[^/?#]*@`)
	reURLPassword  = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*://[^/?#:@]*):[^/?#]*@`)
)

// StripCredentials removes secrets embedded in a remote URL, such as
// https://user:token@host/owner/repo. Plain SSH user names are kept.
func StripCredentials(raw string) string {
	s := reHTTPUserinfo.ReplaceAllString(strings.TrimSpace(raw), "$1")
	return reURLPassword.ReplaceAllString(s, "$1@")
}

// RemoteURL returns the origin remote URL of a git working tree without
// embedded credentials, or "".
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
	return StripCredentials(string(out))
}

// ResolveProjectRepo resolves the GitHub owner/repository for a project from
// its stored repo URL. When that is empty or not on GitHub (for example, the
// project moved to GitHub after it was added), the current git origin is used.
func ResolveProjectRepo(repoURL, projectPath string) (owner, repo string, err error) {
	raw := StripCredentials(repoURL)
	if owner, repo, ok := ParseRepoURL(raw); ok {
		return owner, repo, nil
	}
	if remote := RemoteURL(projectPath); remote != "" {
		raw = remote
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
