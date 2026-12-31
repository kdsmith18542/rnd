package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParseRepoURL(t *testing.T) {
	cases := []struct {
		in    string
		owner string
		repo  string
		ok    bool
	}{
		{"https://github.com/owner/repo", "owner", "repo", true},
		{"https://github.com/owner/repo.git", "owner", "repo", true},
		{"https://github.com/owner/repo/", "owner", "repo", true},
		{"https://github.com/owner/repo/tree/main", "owner", "repo", true},
		{"git@github.com:owner/repo.git", "owner", "repo", true},
		{"ssh://git@github.com/owner/repo.git", "owner", "repo", true},
		{"github.com/owner/repo", "owner", "repo", true},
		{"https://www.github.com/owner/repo.GIT", "owner", "repo", true},
		{"https://gitlab.com/owner/repo", "", "", false},
		{"https://github.com/owner", "", "", false},
		{"", "", "", false},
		{"not a url", "", "", false},
	}
	for _, tc := range cases {
		owner, repo, ok := ParseRepoURL(tc.in)
		if owner != tc.owner || repo != tc.repo || ok != tc.ok {
			t.Errorf("ParseRepoURL(%q) = %q, %q, %v; want %q, %q, %v", tc.in, owner, repo, ok, tc.owner, tc.repo, tc.ok)
		}
	}
}

func TestClientRequestsAndCache(t *testing.T) {
	var repoHits, issueHits, prHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
			t.Errorf("Accept = %q", got)
		}
		if got := r.Header.Get("User-Agent"); !strings.HasPrefix(got, "rnd/") {
			t.Errorf("User-Agent = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/acme/demo":
			repoHits.Add(1)
			_, _ = w.Write([]byte(`{"full_name":"acme/demo","description":"Demo repo","default_branch":"main","html_url":"https://github.com/acme/demo","language":"Go","stargazers_count":42,"forks_count":3,"open_issues_count":7,"topics":["cli","research"]}`))
		case "/repos/acme/demo/issues":
			issueHits.Add(1)
			if r.URL.Query().Get("state") != "open" || r.URL.Query().Get("per_page") != "5" {
				t.Errorf("issues query = %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`[
				{"number":1,"title":"Issue one","state":"open","body":"Body one","html_url":"https://github.com/acme/demo/issues/1","user":{"login":"alice"},"labels":[{"name":"bug"}],"comments":2,"pull_request":null},
				{"number":2,"title":"A pull request","state":"open","body":"PR body","html_url":"https://github.com/acme/demo/pull/2","user":{"login":"bob"},"pull_request":{"url":"https://api.github.com/repos/acme/demo/pulls/2"}},
				{"number":3,"title":"Issue three","state":"open","body":"","html_url":"https://github.com/acme/demo/issues/3","user":{"login":"carol"},"labels":[]}
			]`))
		case "/repos/acme/demo/pulls":
			prHits.Add(1)
			if r.URL.Query().Get("state") != "all" || r.URL.Query().Get("per_page") != "10" {
				t.Errorf("pulls query = %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`[{"number":4,"title":"Fix parser","state":"open","draft":false,"body":"Fixes #1","html_url":"https://github.com/acme/demo/pull/4","user":{"login":"dave"},"labels":[{"name":"enhancement"}],"head":{"ref":"fix-parser","sha":"abc"},"base":{"ref":"main","sha":"def"}}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		}
	}))
	defer srv.Close()
	c := NewWithBase(srv.URL+"/", "tok")
	ctx := context.Background()

	repo, err := c.Repo(ctx, "acme", "demo")
	if err != nil {
		t.Fatalf("Repo: %v", err)
	}
	if repo.FullName != "acme/demo" || repo.Description != "Demo repo" || repo.Stars != 42 || repo.DefaultBranch != "main" {
		t.Fatalf("repo = %+v", repo)
	}
	if _, err := c.Repo(ctx, "acme", "demo"); err != nil {
		t.Fatal(err)
	}
	if repoHits.Load() != 1 {
		t.Errorf("repo hits = %d, want 1 (cached)", repoHits.Load())
	}

	issues, err := c.Issues(ctx, "acme", "demo", "", 5)
	if err != nil {
		t.Fatalf("Issues: %v", err)
	}
	if len(issues) != 2 || issues[0].Number != 1 || issues[1].Number != 3 || issues[0].User.Login != "alice" || issues[0].Labels[0].Name != "bug" {
		t.Fatalf("issues = %+v", issues)
	}
	if _, err := c.Issues(ctx, "acme", "demo", "open", 5); err != nil {
		t.Fatal(err)
	}
	if issueHits.Load() != 1 {
		t.Errorf("issue hits = %d, want 1 (cached)", issueHits.Load())
	}

	prs, err := c.PullRequests(ctx, "acme", "demo", "all", 10)
	if err != nil {
		t.Fatalf("PullRequests: %v", err)
	}
	if len(prs) != 1 || prs[0].Number != 4 || prs[0].Head.Ref != "fix-parser" || prs[0].Base.Ref != "main" {
		t.Fatalf("pulls = %+v", prs)
	}
	if _, err := c.PullRequests(ctx, "acme", "demo", "all", 10); err != nil {
		t.Fatal(err)
	}
	if prHits.Load() != 1 {
		t.Errorf("pr hits = %d, want 1 (cached)", prHits.Load())
	}

	if _, err := c.Issues(ctx, "acme", "demo", "bogus", 5); err == nil {
		t.Error("invalid state should fail")
	}
	if _, err := c.Repo(ctx, "acme", "missing"); err == nil || !strings.Contains(err.Error(), "not found or private") {
		t.Errorf("404 error = %v", err)
	}
}

func TestClientErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/acme/limited" {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", "1700000000")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"Bad credentials"}`))
	}))
	defer srv.Close()
	c := NewWithBase(srv.URL, "")
	_, err := c.Repo(context.Background(), "acme", "limited")
	if err == nil || !strings.Contains(err.Error(), "rate limit exceeded") || !strings.Contains(err.Error(), "1700000000") {
		t.Errorf("rate limit error = %v", err)
	}
	_, err = c.Repo(context.Background(), "acme", "bad")
	if err == nil || !strings.Contains(err.Error(), "authentication failed") {
		t.Errorf("auth error = %v", err)
	}
}

func TestResolveProjectRepo(t *testing.T) {
	if owner, repo, err := ResolveProjectRepo("https://github.com/acme/demo.git", ""); err != nil || owner != "acme" || repo != "demo" {
		t.Fatalf("ResolveProjectRepo(url) = %q, %q, %v", owner, repo, err)
	}
	if _, _, err := ResolveProjectRepo("https://gitlab.com/acme/demo", ""); err == nil || !strings.Contains(err.Error(), "not a GitHub repository") {
		t.Errorf("non-github error = %v", err)
	}
	if _, _, err := ResolveProjectRepo("", t.TempDir()); err == nil || !strings.Contains(err.Error(), "no GitHub repository configured") {
		t.Errorf("missing remote error = %v", err)
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if out, err := exec.Command("git", "-C", dir, "remote", "add", "origin", "git@github.com:acme/from-git.git").CombinedOutput(); err != nil {
		t.Fatalf("git remote add: %v %s", err, out)
	}
	if owner, repo, err := ResolveProjectRepo("", dir); err != nil || owner != "acme" || repo != "from-git" {
		t.Fatalf("ResolveProjectRepo(remote) = %q, %q, %v", owner, repo, err)
	}
}
