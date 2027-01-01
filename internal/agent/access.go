package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/source"
	"github.com/kdsmith18542/rnd/internal/store"
)

// Everything the analyst reads from a project is sent to a model provider, so
// every project file read goes through projectAccess. Two kinds of file are
// private: known secret files, always, and files git ignores. A linked folder
// overrides the second rule in both directions: with AI access off nothing in
// it is readable, with AI access on the files it indexes are.

// projectAccess decides which files of one project the analyst may read.
type projectAccess struct {
	ctx      context.Context
	root     string                   // absolute, symlinks resolved
	linked   []*model.Source          // folders linked to the project; they never overlap
	repos    map[string]string        // directory -> nearest git repository root, "" for none
	skipRepo map[string]bool          // repositories above root that ignore root itself
	covered  map[string]*model.Source // absolute path -> linked folder holding it, nil for none
}

func newProjectAccess(ctx context.Context, st *store.Store, pr *model.Project) (*projectAccess, error) {
	root, _, err := resolveInside(pr.Path, "")
	if err != nil {
		return nil, err
	}
	var linked []*model.Source
	if st != nil && pr.ID != "" {
		if linked, err = st.ListSources(pr.ID); err != nil {
			return nil, fmt.Errorf("cannot tell which linked folders are private: %w", err)
		}
	}
	return &projectAccess{ctx: ctx, root: root, linked: linked, repos: map[string]string{}, skipRepo: map[string]bool{}, covered: map[string]*model.Source{}}, nil
}

func privateError(rel, why string) error {
	return fmt.Errorf("%s is private (%s), so rnd does not send it to the model", rel, why)
}

// linkedFolder returns the linked folder holding a project path, if any.
func (a *projectAccess) linkedFolder(rel string) *model.Source {
	if len(a.linked) == 0 {
		return nil
	}
	return a.linkedAt(filepath.Join(a.root, filepath.FromSlash(rel)))
}

// linkedAt is source.Covers for many paths: folders are looked up once.
func (a *projectAccess) linkedAt(abs string) *model.Source {
	if src, ok := a.covered[abs]; ok {
		return src
	}
	var found *model.Source
	for _, src := range a.linked {
		if src.Kind == model.SourceKindFolder && source.SameFolder(src.Location, abs) {
			found = src
			break
		}
	}
	if parent := filepath.Dir(abs); found == nil && parent != abs {
		found = a.linkedAt(parent)
	}
	a.covered[abs] = found
	return found
}

// onDisk returns full as the disk spells it, so that git's rules, which may be
// case-sensitive, apply to a path asked for as NOTES/Plan.md too. Parts that do
// not exist are kept.
func (a *projectAccess) onDisk(full string) string {
	rel, err := filepath.Rel(a.root, full)
	if err != nil || rel == "." {
		return full
	}
	dir := a.root
	for _, name := range strings.Split(rel, string(filepath.Separator)) {
		dir = filepath.Join(dir, nameOnDisk(dir, name))
	}
	return dir
}

func nameOnDisk(dir, name string) string {
	want, err := os.Lstat(filepath.Join(dir, name))
	if err != nil {
		return name
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return name
	}
	for _, e := range entries {
		if e.Name() == name {
			return name
		}
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && os.SameFile(info, want) {
			return e.Name()
		}
	}
	return name
}

// open resolves a requested path and refuses it when it is private. An ignored
// directory is not refused, because git may still track files inside it: callers
// filter its files and pass on the returned note. A refusal does not reveal
// whether the file exists.
func (a *projectAccess) open(requested string) (full, rel, note string, err error) {
	full, rel, err = resolveInside(a.root, requested)
	if err != nil {
		return "", "", "", err
	}
	full = a.onDisk(full)
	if r, rerr := filepath.Rel(a.root, full); rerr == nil {
		rel = filepath.ToSlash(r)
	}
	// The requested name matters too: .env may be a link to another file.
	isSecret := source.IsSecret
	if st, serr := os.Stat(full); serr == nil && st.IsDir() {
		isSecret = source.IsSecretFolder
	}
	if isSecret(rel) || isSecret(path.Base(filepath.ToSlash(strings.TrimSpace(requested)))) {
		return "", "", "", privateError(rel, "it usually holds credentials")
	}
	if rel == "." {
		return full, rel, "", nil
	}
	if src := a.linkedFolder(rel); src != nil {
		if !src.AIAccess {
			return "", "", "", privateError(rel, fmt.Sprintf("AI access to the linked folder %s is off; the user can allow it with `rnd source access %s on`", src.Title, src.ID))
		}
		if st, serr := os.Stat(full); source.Includes(src, rel) || serr == nil && st.IsDir() {
			return full, rel, "", nil
		}
	}
	ignored, err := a.ignored([]string{rel})
	if err != nil {
		return "", "", "", err
	}
	if ignored[rel] {
		if st, serr := os.Stat(full); serr != nil || !st.IsDir() {
			return "", "", "", privateError(rel, "git ignores it; the user can share its folder with `rnd source add <folder> --allow-ai`")
		}
		note = rel + " is ignored by git, so its files are private; only files git tracks there are included."
	}
	return full, rel, note, nil
}

// visible returns the paths that are not private, in order.
func (a *projectAccess) visible(rels []string) ([]string, error) {
	candidates := make([]string, 0, len(rels))
	var ask []string // those git decides
	for _, rel := range rels {
		if source.IsSecret(rel) {
			continue
		}
		src := a.linkedFolder(rel)
		if src != nil && !src.AIAccess {
			continue
		}
		candidates = append(candidates, rel)
		if src == nil || !source.Includes(src, rel) {
			ask = append(ask, rel)
		}
	}
	ignored, err := a.ignored(ask)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(candidates))
	for _, rel := range candidates {
		if !ignored[rel] {
			out = append(out, rel)
		}
	}
	return out, nil
}

// ignored reports which project paths git ignores. Files git tracks are never
// ignored. A nested repository is judged by its own rules and by those of the
// repositories around it, so a private repository inside an ignored folder
// stays private. Outside any git repository nothing is ignored. If git cannot
// answer, the result is an error rather than access.
func (a *projectAccess) ignored(rels []string) (map[string]bool, error) {
	type query struct{ rel, abs string } // abs is rel, or a repository containing it
	out := map[string]bool{}
	pending := make([]query, 0, len(rels))
	for _, rel := range rels {
		pending = append(pending, query{rel, filepath.Join(a.root, filepath.FromSlash(rel))})
	}
	for len(pending) > 0 {
		byRepo := map[string][]query{}
		for _, q := range pending {
			repo := a.repoOf(filepath.Dir(q.abs))
			if repo == "" {
				continue
			}
			if !a.contains(repo) {
				skip, err := a.ignoresRoot(repo)
				if err != nil {
					return nil, err
				}
				if skip {
					continue
				}
			}
			byRepo[repo] = append(byRepo[repo], q)
		}
		pending = nil
		for repo, queries := range byRepo {
			paths := make([]string, len(queries))
			for i, q := range queries {
				paths[i] = q.abs
			}
			hit, err := gitIgnored(a.ctx, repo, paths)
			if err != nil {
				return nil, err
			}
			for _, q := range queries {
				if hit[q.abs] {
					out[q.rel] = true
				} else if repo != a.root && a.contains(repo) {
					pending = append(pending, query{q.rel, repo})
				}
			}
		}
	}
	return out, nil
}

// contains reports whether dir is the project root or below it.
func (a *projectAccess) contains(dir string) bool {
	rel, err := filepath.Rel(a.root, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ignoresRoot reports whether a repository above the project ignores the whole
// project folder, as a dotfiles repository in the home directory often does.
// The user chose that folder as a project, so those rules are not applied.
func (a *projectAccess) ignoresRoot(repo string) (bool, error) {
	if skip, ok := a.skipRepo[repo]; ok {
		return skip, nil
	}
	hit, err := gitIgnored(a.ctx, repo, []string{a.root})
	if err != nil {
		return false, err
	}
	a.skipRepo[repo] = hit[a.root]
	return hit[a.root], nil
}

// repoOf returns the nearest directory at or above dir that has a .git entry.
func (a *projectAccess) repoOf(dir string) string {
	if repo, ok := a.repos[dir]; ok {
		return repo
	}
	repo := ""
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		repo = dir
	} else if parent := filepath.Dir(dir); parent != dir {
		repo = a.repoOf(parent)
	}
	a.repos[dir] = repo
	return repo
}

// gitIgnored asks git which of the absolute paths inside repo it ignores.
func gitIgnored(ctx context.Context, repo string, paths []string) (map[string]bool, error) {
	var stdin bytes.Buffer
	byArg := make(map[string]string, len(paths))
	for _, p := range paths {
		rel, err := filepath.Rel(repo, p)
		if err != nil {
			return nil, err
		}
		// The ./ prefix keeps names starting with ":" from being pathspec magic.
		arg := "./" + filepath.ToSlash(rel)
		byArg[arg] = p
		stdin.WriteString(arg)
		stdin.WriteByte(0)
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", "--no-pager", "-c", "core.fsmonitor=false", "check-ignore", "-z", "--stdin")
	cmd.Dir = repo
	// Variables such as GIT_DIR would point git at a different repository.
	for _, kv := range os.Environ() {
		switch name, _, _ := strings.Cut(kv, "="); name {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_PREFIX":
		default:
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1")
	cmd.Stdin = &stdin
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{w: &stderr, n: 2048}
	raw, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 { // 1 means nothing is ignored
			detail := strings.TrimSpace(stderr.String())
			if detail == "" {
				detail = err.Error()
			}
			return nil, fmt.Errorf("cannot tell which files git ignores, so project files are not shared with the model: %s", truncRunes(detail, 300))
		}
	}
	out := map[string]bool{}
	for _, arg := range strings.Split(string(raw), "\x00") {
		if p, ok := byArg[arg]; ok {
			out[p] = true
		}
	}
	return out, nil
}

// walk visits the non-private files below start that match, in lexical order.
// visit may return fs.SkipAll to stop.
func (a *projectAccess) walk(start string, match func(rel string) bool, visit func(rel string) error) error {
	const batchSize = 2000 // one git process per batch
	var batch []string
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		files, err := a.visible(batch)
		batch = batch[:0]
		if err != nil {
			return err
		}
		for _, rel := range files {
			if err := visit(rel); err != nil {
				return err
			}
		}
		return nil
	}
	err := filepath.WalkDir(start, func(p string, d fs.DirEntry, werr error) error {
		if err := a.ctx.Err(); err != nil {
			return err
		}
		if werr != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if p != start && (skipDirs[d.Name()] || source.SecretDirs[strings.ToLower(d.Name())]) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(a.root, p)
		if err != nil {
			return nil
		}
		if rel = filepath.ToSlash(rel); !match(rel) {
			return nil
		}
		if batch = append(batch, rel); len(batch) >= batchSize {
			return flush()
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := flush(); err != nil && !errors.Is(err, fs.SkipAll) {
		return err
	}
	return nil
}

// readPromptFile reads a project file for the system prompt, or returns "" when
// it is missing, private, outside the project or not an ordinary small file.
func (access *projectAccess) readPromptFile(name string) string {
	full, _, _, err := access.open(name)
	if err != nil {
		return ""
	}
	st, err := os.Stat(full)
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxProjectFile {
		return ""
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}
