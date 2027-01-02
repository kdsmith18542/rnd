package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/source"
)

// ---- Project context tools (read-only) ----

func resolveInside(root, rel string) (string, string, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	if resolved, err := filepath.EvalSymlinks(rootAbs); err == nil {
		rootAbs = resolved
	}
	var cand string
	rel = strings.TrimSpace(rel)
	if rel == "" {
		cand = rootAbs
	} else if filepath.IsAbs(rel) {
		cand = filepath.Clean(rel)
	} else {
		cand = filepath.Join(rootAbs, rel)
	}
	cand = filepath.Clean(cand)
	// Resolve symlinks on the longest existing prefix to prevent escapes.
	resolved := cand
	if r, err := filepath.EvalSymlinks(cand); err == nil {
		resolved = r
	} else {
		parent := filepath.Dir(cand)
		if rp, perr := filepath.EvalSymlinks(parent); perr == nil {
			resolved = filepath.Join(rp, filepath.Base(cand))
		}
	}
	r, err := filepath.Rel(rootAbs, resolved)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("path %q is outside the project directory", rel)
	}
	return resolved, filepath.ToSlash(r), nil
}

var skipDirs = map[string]bool{
	".git": true, "node_modules": true, ".venv": true, "venv": true, "vendor": true,
	"__pycache__": true, ".next": true, ".cache": true, "target": true, "dist": true, "build": true,
	".idea": true, ".mypy_cache": true, ".pytest_cache": true, ".tox": true,
}

func globToRegexp(pattern string) (*regexp.Regexp, error) {
	p := strings.TrimSpace(pattern)
	p = strings.TrimPrefix(p, "./")
	if p == "" || p == "**" || p == "**/*" || p == "*" && false {
		return regexp.Compile(`.*`)
	}
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(p); {
		c := p[i]
		switch c {
		case '*':
			if i+1 < len(p) && p[i+1] == '*' {
				if i+2 < len(p) && p[i+2] == '/' {
					b.WriteString("(?:.*/)?")
					i += 3
				} else {
					b.WriteString(".*")
					i += 2
				}
			} else {
				b.WriteString("[^/]*")
				i++
			}
		case '?':
			b.WriteString("[^/]")
			i++
		case '[':
			j := i + 1
			for j < len(p) && p[j] != ']' {
				j++
			}
			if j >= len(p) {
				b.WriteString(`\[`)
				i++
			} else {
				inner := p[i+1 : j]
				if strings.HasPrefix(inner, "!") {
					inner = "^" + inner[1:]
				}
				b.WriteString("[" + inner + "]")
				i = j + 1
			}
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
			i++
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// maxProjectFile is the largest project file the analyst reads or searches.
const maxProjectFile = 2 << 20

func (tb *Toolbox) projectFilesTool() *Tool {
	return &Tool{
		Name:        "project_files",
		Description: "List files in the selected project (read-only), optionally filtered by a glob pattern (supports **, * and ?). Heavy directories such as .git, node_modules, vendor, dist and build are skipped. Private files (secrets such as .env, files git ignores, and linked folders without AI access) are never listed. Use this to discover READMEs, docs and relevant source files before reading them.",
		Parameters: mustSchema(`{
			"type":"object",
			"properties":{
				"glob":{"type":"string","description":"Glob pattern relative to the project root (default **/*)"},
				"path":{"type":"string","description":"Optional subdirectory to restrict the listing"},
				"max_results":{"type":"integer","minimum":1,"maximum":500,"description":"Maximum files to return (default 200)"}
			},
			"additionalProperties":false
		}`),
		Run: func(tc *ToolContext, args json.RawMessage) (*ToolResult, error) {
			var a struct {
				Glob       string `json:"glob"`
				Path       string `json:"path"`
				MaxResults int    `json:"max_results"`
			}
			if err := unmarshalArgs(args, &a); err != nil {
				return nil, err
			}
			if a.MaxResults <= 0 {
				a.MaxResults = 200
			}
			if a.MaxResults > 500 {
				a.MaxResults = 500
			}
			if strings.TrimSpace(a.Glob) == "" {
				a.Glob = "**/*"
			}
			re, err := globToRegexp(a.Glob)
			if err != nil {
				return nil, fmt.Errorf("invalid glob: %v", err)
			}
			access, err := newProjectAccess(tc.Ctx, tb.Store, tc.Project)
			if err != nil {
				return nil, err
			}
			start, _, note, err := access.open(a.Path)
			if err != nil {
				return nil, err
			}
			st, err := os.Stat(start)
			if err != nil {
				return nil, err
			}
			if !st.IsDir() {
				start = filepath.Dir(start)
			}
			basenameOnly := !strings.Contains(strings.TrimPrefix(a.Glob, "./"), "/")
			var files []string
			truncated := false
			err = access.walk(start, func(rel string) bool {
				return re.MatchString(rel) || basenameOnly && re.MatchString(filepath.Base(rel))
			}, func(rel string) error {
				if len(files) >= a.MaxResults {
					truncated = true
					return fs.SkipAll
				}
				files = append(files, rel)
				return nil
			})
			if err != nil {
				return nil, err
			}
			sort.Strings(files)
			out := map[string]any{"count": len(files), "files": files, "truncated": truncated}
			if note != "" {
				out["private"] = note
			}
			if truncated {
				out["note"] = "More files matched than max_results; narrow the glob or path."
			}
			return &ToolResult{Output: jsonOut(out), Metadata: map[string]any{"count": len(files)}}, nil
		},
	}
}

func (tb *Toolbox) projectReadTool() *Tool {
	return &Tool{
		Name:        "project_read",
		Description: "Read a text file from the selected project (read-only): README, docs, configs, specs or source code — useful for grounding design proposals in what the project actually does. Private files (secrets such as .env, files git ignores, and linked folders without AI access) are refused. Returns numbered lines; use offset and limit for large files.",
		Parameters: mustSchema(`{
			"type":"object",
			"properties":{
				"path":{"type":"string","description":"File path relative to the project root"},
				"offset":{"type":"integer","minimum":1,"description":"First line to return (1-based, default 1)"},
				"limit":{"type":"integer","minimum":1,"maximum":1000,"description":"Maximum lines to return (default 300)"}
			},
			"required":["path"],
			"additionalProperties":false
		}`),
		Run: func(tc *ToolContext, args json.RawMessage) (*ToolResult, error) {
			var a struct {
				Path   string `json:"path"`
				Offset int    `json:"offset"`
				Limit  int    `json:"limit"`
			}
			if err := unmarshalArgs(args, &a); err != nil {
				return nil, err
			}
			if strings.TrimSpace(a.Path) == "" {
				return nil, errors.New("path is required")
			}
			access, err := newProjectAccess(tc.Ctx, tb.Store, tc.Project)
			if err != nil {
				return nil, err
			}
			full, rel, _, err := access.open(a.Path)
			if err != nil {
				return nil, err
			}
			st, err := os.Stat(full)
			if err != nil {
				return nil, fmt.Errorf("cannot read %s: %v", rel, err)
			}
			if st.IsDir() {
				return nil, fmt.Errorf("%s is a directory; use project_files to list its contents", rel)
			}
			if !st.Mode().IsRegular() {
				return nil, fmt.Errorf("%s is not a regular file", rel)
			}
			if st.Size() > maxProjectFile {
				return nil, fmt.Errorf("%s is %.1f MB (too large; use project_search or read a subset)", rel, float64(st.Size())/(1<<20))
			}
			raw, err := os.ReadFile(full)
			if err != nil {
				return nil, err
			}
			if idx := bytes.IndexByte(raw[:min(len(raw), 8192)], 0); idx >= 0 {
				return nil, fmt.Errorf("%s looks like a binary file", rel)
			}
			if a.Offset <= 0 {
				a.Offset = 1
			}
			if a.Limit <= 0 {
				a.Limit = 300
			}
			if a.Limit > 1000 {
				a.Limit = 1000
			}
			lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
			total := len(lines)
			if a.Offset > total {
				return nil, fmt.Errorf("offset %d is beyond the end of the file (%d lines)", a.Offset, total)
			}
			end := min(total, a.Offset-1+a.Limit)
			var b strings.Builder
			fmt.Fprintf(&b, "%s (lines %d-%d of %d)\n", rel, a.Offset, end, total)
			for i := a.Offset - 1; i < end; i++ {
				line := lines[i]
				if len(line) > 2000 {
					line = line[:2000] + "… [line truncated]"
				}
				fmt.Fprintf(&b, "%5d\t%s\n", i+1, line)
			}
			if end < total {
				fmt.Fprintf(&b, "... (%d more lines; call project_read with offset=%d to continue)\n", total-end, end+1)
			}
			return &ToolResult{Output: b.String(), Metadata: map[string]any{"path": rel, "lines": total}}, nil
		},
	}
}

func (tb *Toolbox) projectSearchTool() *Tool {
	return &Tool{
		Name:        "project_search",
		Description: "Search text/regex patterns across the selected project (read-only). Private files (secrets such as .env, files git ignores, and linked folders without AI access) are never searched. Use this to locate features, algorithms or terminology in the project that relate to the research question.",
		Parameters: mustSchema(`{
			"type":"object",
			"properties":{
				"pattern":{"type":"string","description":"Regular expression (or literal text when literal=true)"},
				"path":{"type":"string","description":"Optional subdirectory or file to search"},
				"glob":{"type":"string","description":"Optional filename glob filter, e.g. *.md or **/*.py"},
				"case_sensitive":{"type":"boolean","description":"Case-sensitive search (default false)"},
				"literal":{"type":"boolean","description":"Treat pattern as literal text (default false)"},
				"max_results":{"type":"integer","minimum":1,"maximum":100,"description":"Max matching lines (default 40)"}
			},
			"required":["pattern"],
			"additionalProperties":false
		}`),
		Run: func(tc *ToolContext, args json.RawMessage) (*ToolResult, error) {
			var a struct {
				Pattern       string `json:"pattern"`
				Path          string `json:"path"`
				Glob          string `json:"glob"`
				CaseSensitive bool   `json:"case_sensitive"`
				Literal       bool   `json:"literal"`
				MaxResults    int    `json:"max_results"`
			}
			if err := unmarshalArgs(args, &a); err != nil {
				return nil, err
			}
			if strings.TrimSpace(a.Pattern) == "" {
				return nil, errors.New("pattern is required")
			}
			if a.MaxResults <= 0 {
				a.MaxResults = 40
			}
			if a.MaxResults > 100 {
				a.MaxResults = 100
			}
			access, err := newProjectAccess(tc.Ctx, tb.Store, tc.Project)
			if err != nil {
				return nil, err
			}
			_, searchPath, note, err := access.open(a.Path)
			if err != nil {
				return nil, err
			}
			if bin, err := exec.LookPath("rg"); err == nil {
				cmdArgs := []string{"--no-config", "--with-filename", "--null", "--line-number", "--no-heading", "--color=never", "--max-columns=300", "--max-columns-preview", "--max-filesize=2M", "--max-count=1000"}
				if !a.CaseSensitive {
					cmdArgs = append(cmdArgs, "-i")
				}
				if a.Literal {
					cmdArgs = append(cmdArgs, "-F")
				}
				if strings.TrimSpace(a.Glob) != "" {
					cmdArgs = append(cmdArgs, "-g", a.Glob)
				}
				cmdArgs = append(cmdArgs, "-e", a.Pattern)
				raw, err := runRipgrep(tc.Ctx, bin, access.root, append(cmdArgs, "--", searchPath))
				if err != nil {
					return nil, err
				}
				// ripgrep skips ignored files, so shared linked folders need their own pass.
				if shared := access.sharedFolders(searchPath); len(shared) > 0 {
					extra := append(cmdArgs, "--no-ignore", "-g", "!**/node_modules/**") // the last glob wins
					more, err := runRipgrep(tc.Ctx, bin, access.root, append(append(extra, "--"), shared...))
					if err != nil {
						return nil, err
					}
					raw += "\n" + more
				}
				matches, err := access.visibleMatches(raw)
				if err != nil {
					return nil, err
				}
				return tb.formatSearchMatches(matches, a.MaxResults, note), nil
			}
			return tb.fallbackSearch(access, searchPath, note, a.Pattern, a.Glob, a.CaseSensitive, a.Literal, a.MaxResults)
		},
	}
}

// runRipgrep returns ripgrep's output; no matches is not an error.
func runRipgrep(ctx context.Context, bin, dir string, args []string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedWriter{w: &stdout, n: 1 << 20}
	cmd.Stderr = &limitedWriter{w: &stderr, n: 8192}
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			return "", fmt.Errorf("search failed: %v", err)
		}
		if ee.ExitCode() == 2 {
			return "", fmt.Errorf("search error: %s", truncRunes(strings.TrimSpace(stderr.String()), 300))
		}
	}
	return stdout.String(), nil
}

// sharedFolders returns the parts of a search path that lie in linked folders
// with AI access, relative to the project.
func (a *projectAccess) sharedFolders(searchPath string) []string {
	start := filepath.Join(a.root, filepath.FromSlash(searchPath))
	var out []string
	for _, src := range a.linked {
		target := ""
		if source.Covers(src, start) {
			target = start
		} else if rel, err := filepath.Rel(start, src.Location); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			target = src.Location
		}
		if target == "" || !src.AIAccess {
			continue
		}
		if _, err := os.Stat(target); err != nil {
			continue // on a disk that is not connected
		}
		if rel, err := filepath.Rel(a.root, target); err == nil {
			out = append(out, rel)
		}
	}
	return out
}

type limitedWriter struct {
	w io.Writer
	n int
}

// Write keeps the first n bytes and discards the rest. It always reports the
// full input as written: a short count makes os/exec fail with ErrShortWrite.
func (l *limitedWriter) Write(p []byte) (int, error) {
	total := len(p)
	if l.n <= 0 {
		return total, nil
	}
	if len(p) > l.n {
		p = p[:l.n]
	}
	n, err := l.w.Write(p)
	l.n -= n
	if err != nil {
		return n, err
	}
	return total, nil
}

// searchMatch is one matching line; text starts with its line number.
type searchMatch struct{ rel, text string }

// visibleMatches drops matches in private files from ripgrep --null output
// ("path NUL line:text"). ripgrep's own ignore rules are not enough: a glob or
// an explicit path overrides them.
func (a *projectAccess) visibleMatches(raw string) ([]searchMatch, error) {
	var matches []searchMatch
	var rels []string
	seen := map[string]bool{}
	for _, line := range strings.Split(raw, "\n") {
		name, text, ok := strings.Cut(line, "\x00")
		if !ok {
			continue // cut off by the output limit, or a binary-file notice
		}
		rel := filepath.ToSlash(filepath.Clean(name))
		matches = append(matches, searchMatch{rel, text})
		if !seen[rel] {
			seen[rel] = true
			rels = append(rels, rel)
		}
	}
	files, err := a.visible(rels)
	if err != nil {
		return nil, err
	}
	allowed := map[string]bool{}
	for _, rel := range files {
		allowed[rel] = true
	}
	var out []searchMatch
	shown := map[searchMatch]bool{}
	for _, m := range matches {
		if allowed[m.rel] && !shown[m] {
			shown[m] = true
			out = append(out, m)
		}
	}
	return out, nil
}

// formatSearchMatches must not hint that private files matched, which would let
// repeated searches guess their contents: with nothing visible the result is
// the same as for no match at all.
func (tb *Toolbox) formatSearchMatches(matches []searchMatch, max int, private string) *ToolResult {
	total := len(matches)
	perFile := matchesPerFile(matches, max)
	var kept []string
	chars := 0
	fromFile := map[string]int{}
	for _, m := range matches {
		l := m.rel + ":" + m.text
		if len(kept) >= max || fromFile[m.rel] >= perFile || chars+len(l) > 24000 && len(kept) > 0 {
			continue
		}
		fromFile[m.rel]++
		kept = append(kept, l)
		chars += len(l) + 1
	}
	out := map[string]any{"count": len(kept), "total_matches": total, "lines": kept}
	if total == 0 {
		out = map[string]any{"count": 0, "matches": []string{}, "note": "No matches found."}
	}
	if private != "" {
		out["private"] = private
	}
	if total > len(kept) {
		out["truncated"] = true
		out["note"] = "More lines match than are listed. Increase max_results, or narrow the pattern, path or glob."
	}
	return &ToolResult{Output: jsonOut(out), Metadata: map[string]any{"count": len(kept)}}
}

// matchesPerFile returns how many matches to list from each file so that one
// file with many of them does not use up the whole limit.
func matchesPerFile(matches []searchMatch, limit int) int {
	counts := map[string]int{}
	for _, m := range matches {
		counts[m.rel]++
	}
	n := 1
	for ; n < limit; n++ {
		sum := 0
		for _, c := range counts {
			sum += min(c, n+1)
		}
		if sum > limit {
			break
		}
	}
	return n
}

func (tb *Toolbox) fallbackSearch(access *projectAccess, searchPath, private, pattern, glob string, caseSensitive, literal bool, max int) (*ToolResult, error) {
	pat := pattern
	if literal {
		pat = regexp.QuoteMeta(pat)
	}
	if !caseSensitive {
		pat = "(?i)" + pat
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return nil, fmt.Errorf("invalid regex: %v", err)
	}
	var gre *regexp.Regexp
	if strings.TrimSpace(glob) != "" {
		gre, err = globToRegexp(glob)
		if err != nil {
			return nil, fmt.Errorf("invalid glob: %v", err)
		}
	}
	var matches []searchMatch
	err = access.walk(filepath.Join(access.root, filepath.FromSlash(searchPath)), func(rel string) bool {
		return gre == nil || gre.MatchString(rel) || gre.MatchString(filepath.Base(rel))
	}, func(rel string) error {
		if err := access.ctx.Err(); err != nil {
			return err
		}
		path := filepath.Join(access.root, filepath.FromSlash(rel))
		// Skip symlinks (they can point outside the project) and special files.
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxProjectFile {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil || bytes.IndexByte(raw[:min(len(raw), 4096)], 0) >= 0 {
			return nil
		}
		for i, line := range strings.Split(string(raw), "\n") {
			if re.MatchString(line) {
				matches = append(matches, searchMatch{rel, fmt.Sprintf("%d:%s", i+1, truncRunes(strings.TrimRight(line, "\r"), 300))})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return tb.formatSearchMatches(matches, max, private), nil
}
