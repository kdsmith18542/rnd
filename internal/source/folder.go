package source

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/research"
	"github.com/kdsmith18542/rnd/internal/store"
)

// DefaultInclude lists the file name patterns indexed unless told otherwise.
var DefaultInclude = []string{"*.md", "*.txt", "*.rst", "*.pdf"}

const (
	maxTextFile = 2 << 20
	maxPDFFile  = 80 << 20
	// maxFiles guards against linking something like a whole home directory.
	maxFiles = 20000
	// A file modified this close to its last check may have changed again
	// without its time stamp moving, so it is read again next time.
	racyWindow = 2 * time.Second
)

// skipDirs are never worth indexing. Hidden directories are skipped too.
var skipDirs = map[string]bool{"node_modules": true, "venv": true, "__pycache__": true}

// extractPDF is replaced in tests.
var extractPDF = research.ExtractPDF

// LinkOptions are the choices made when a folder is linked.
type LinkOptions struct {
	Include      []string
	Exclude      []string // leaves out files that Include would take
	AIAccess     bool
	KeepHistory  bool
	AllowOutside bool // the folder may be outside the project
}

// OutsideError asks for confirmation before linking a folder outside the project.
type OutsideError struct{ Folder, Project string }

func (e *OutsideError) Error() string {
	return fmt.Sprintf("%s is outside the project (%s)", e.Folder, e.Project)
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// SameFolder reports whether two absolute paths name the same folder. Names
// alone are not enough: on a disk that ignores case, as most Mac disks do,
// Notes and NOTES are one folder.
func SameFolder(a, b string) bool {
	if a == b {
		return true
	}
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}

// inFolder reports whether an absolute path is folder itself or below it.
func inFolder(folder, abs string) bool {
	if within(folder, abs) {
		return true
	}
	for p := abs; ; p = filepath.Dir(p) {
		if SameFolder(folder, p) {
			return true
		}
		if p == filepath.Dir(p) {
			return false
		}
	}
}

// Covers reports whether an absolute path is in the source's folder.
func Covers(src *model.Source, abs string) bool {
	return src.Kind == model.SourceKindFolder && inFolder(src.Location, abs)
}

// Includes reports whether the source indexes files with this name.
func Includes(src *model.Source, name string) bool {
	name = strings.ToLower(path.Base(filepath.ToSlash(name)))
	return matchAny(src.Include, name) && !matchAny(src.Exclude, name)
}

func matchAny(patterns []string, name string) bool {
	for _, pattern := range patterns {
		if ok, _ := path.Match(strings.ToLower(pattern), name); ok {
			return true
		}
	}
	return false
}

func checkPatterns(patterns []string) error {
	for _, p := range patterns {
		if _, err := path.Match(p, ""); err != nil || p == "" || strings.ContainsAny(p, "/,") {
			return fmt.Errorf("invalid pattern %q: use file name patterns such as *.md", p)
		}
	}
	return nil
}

// SetExclude changes which files a linked folder leaves out and updates its
// index. Versions already kept of those files stay.
func SetExclude(ctx context.Context, st *store.Store, src *model.Source, patterns []string) (*Report, error) {
	if err := checkPatterns(patterns); err != nil {
		return nil, err
	}
	previous := src.Exclude
	if err := st.SetSourceExclude(src.ID, patterns); err != nil {
		return nil, err
	}
	src.Exclude = patterns
	report, err := Refresh(ctx, st, src, false)
	if err == nil && report.Unavailable != "" {
		// Nothing would be left, or the folder cannot be read right now.
		err = fmt.Errorf("the patterns were not changed: %s", report.Unavailable)
	}
	if err != nil {
		src.Exclude = previous
		return nil, errors.Join(err, st.SetSourceExclude(src.ID, previous), st.SetSourceStatus(src.ID, src.Status, src.StatusDetail))
	}
	return report, nil
}

// resolve validates a folder and options; it returns the folder's real path.
func resolve(pr *model.Project, dir string, opt LinkOptions) (string, []string, error) {
	include := opt.Include
	if len(include) == 0 {
		include = DefaultInclude
	}
	if err := errors.Join(checkPatterns(include), checkPatterns(opt.Exclude)); err != nil {
		return "", nil, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", nil, err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return "", nil, err
	}
	if info, err := os.Stat(abs); err != nil {
		return "", nil, err
	} else if !info.IsDir() {
		return "", nil, fmt.Errorf("%s is not a folder", abs)
	}
	if IsSecretFolder(filepath.ToSlash(abs)) {
		return "", nil, fmt.Errorf("%s usually holds credentials and cannot be linked", abs)
	}
	if !within(pr.Path, abs) && !opt.AllowOutside {
		return "", nil, &OutsideError{Folder: abs, Project: pr.Path}
	}
	return abs, include, nil
}

// Check reports whether a folder could be linked, without changing anything.
func Check(pr *model.Project, dir string, opt LinkOptions) error {
	_, _, err := resolve(pr, dir, opt)
	return err
}

// Link adds a folder to a project and indexes it. Nothing is copied.
func Link(ctx context.Context, st *store.Store, pr *model.Project, dir string, opt LinkOptions) (*model.Source, *Report, error) {
	abs, include, err := resolve(pr, dir, opt)
	if err != nil {
		return nil, nil, err
	}
	existing, err := st.ListSources(pr.ID)
	if err != nil {
		return nil, nil, err
	}
	for _, other := range existing {
		// One file must have one answer to "may AI read this?".
		if Covers(other, abs) || inFolder(abs, other.Location) {
			return nil, nil, fmt.Errorf("%s overlaps a folder that is already linked: %s (%s)", abs, other.Location, other.ID)
		}
	}
	title := filepath.Base(abs)
	if rel, err := filepath.Rel(pr.Path, abs); err == nil && within(pr.Path, abs) && rel != "." {
		title = filepath.ToSlash(rel)
	}
	src := &model.Source{ProjectID: pr.ID, Kind: model.SourceKindFolder, Title: title, Location: abs,
		Include: include, Exclude: opt.Exclude, AIAccess: opt.AIAccess, KeepHistory: opt.KeepHistory}
	if err := st.AddSource(src); err != nil {
		return nil, nil, err
	}
	report, err := Refresh(ctx, st, src, false)
	if err == nil && report.Unavailable != "" {
		err = errors.New(report.Unavailable)
	}
	if err != nil {
		if derr := st.DeleteSource(src.ID); derr != nil {
			return nil, nil, errors.Join(err, derr)
		}
		return nil, nil, err
	}
	src, err = st.GetSource(src.ID)
	return src, report, err
}

// Report says what a refresh found.
type Report struct {
	Added       int    `json:"added"`
	Changed     int    `json:"changed"`
	Removed     int    `json:"removed"`
	Unavailable string `json:"unavailable,omitempty"` // why the folder could not be read
	Detail      string `json:"detail,omitempty"`      // what was left out of this check
}

type found struct {
	abs  string
	info fs.FileInfo
}

// Refresh brings the index up to date with the folder. Files whose size and
// time are unchanged are not read again unless full is set. If the folder is
// gone, the index is kept and the source is marked unavailable.
func Refresh(ctx context.Context, st *store.Store, src *model.Source, full bool) (*Report, error) {
	known, err := st.SourceFiles(src.ID)
	if err != nil {
		return nil, err
	}
	report := &Report{}
	unavailable := func(why string) (*Report, error) {
		report.Unavailable = why
		return report, st.SetSourceStatus(src.ID, model.SourceUnavailable, why)
	}
	// The folder itself must not have been swapped for a link elsewhere.
	if resolved, err := filepath.EvalSymlinks(src.Location); err != nil {
		return unavailable("cannot open the folder: " + err.Error())
	} else if resolved != src.Location {
		return unavailable("the folder is now a link to " + resolved)
	}
	files, unreadable, err := scan(ctx, src)
	if err != nil {
		if errors.Is(err, errUnreadable) {
			return unavailable(err.Error())
		}
		return nil, err
	}
	// An unplugged disk can leave an empty folder behind.
	if len(files) == 0 && len(known) > 0 {
		return unavailable("the folder has no matching files any more; if that is intended, remove the source")
	}

	old := make(map[string]*model.SourceFile, len(known))
	for _, f := range known {
		old[f.Path] = f
		if _, ok := files[f.Path]; ok || underAny(unreadable, f.Path) {
			continue
		}
		if err := st.RemoveSourceFile(src.ID, f.Path); err != nil {
			return nil, err
		}
		report.Removed++
	}
	for rel, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		prev := old[rel]
		size, mtime := file.info.Size(), file.info.ModTime()
		if prev != nil && !full && prev.Splitter == splitterVersion && prev.Size == size && prev.MtimeNS == mtime.UnixNano() &&
			mtime.Before(prev.IndexedAt.Add(-racyWindow)) {
			continue
		}
		next := &model.SourceFile{Path: rel, Size: size, MtimeNS: mtime.UnixNano(), Splitter: splitterVersion, IndexedAt: time.Now()}
		raw, problem, retry := readFile(file)
		if problem == "" {
			sum := sha256.Sum256(raw)
			next.Hash = hex.EncodeToString(sum[:])
			if prev != nil && !full && prev.Problem == "" && prev.Splitter == splitterVersion && prev.Hash == next.Hash {
				if err := st.TouchSourceFile(src.ID, next); err != nil && !errors.Is(err, store.ErrNotFound) {
					return nil, err
				}
				continue
			}
		}
		var passages []model.Passage
		var history *string
		if problem == "" {
			if isPDF(rel) {
				text, perr := extractPDF(ctx, raw)
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				if perr != nil {
					problem = perr.Error()
					retry = errors.Is(perr, research.ErrNoPDFTool)
				} else if passages = splitPages(text); len(passages) == 0 {
					problem = "no text found; it may be a scan"
				} else {
					next.Pages = research.PageCount(text)
				}
			} else if bytes.IndexByte(raw, 0) >= 0 {
				problem = "not a text file"
			} else {
				text := strings.ToValidUTF8(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\uFFFD")
				passages = splitText(rel, strings.TrimPrefix(text, "\uFEFF"))
				if src.KeepHistory {
					content := string(raw)
					history = &content
				}
			}
		}
		next.Problem = problem
		if retry {
			next.MtimeNS = 0 // never matches, so the next check tries again
		}
		if err := st.PutSourceFile(src.ID, next, passages, history); err != nil {
			return nil, err
		}
		switch {
		case prev == nil:
			report.Added++
		case prev.Hash != next.Hash || prev.Problem != next.Problem:
			report.Changed++
		}
	}
	if len(unreadable) > 0 {
		report.Detail = "could not read: " + strings.Join(unreadable[:min(len(unreadable), 5)], ", ")
	}
	return report, st.SetSourceStatus(src.ID, model.SourceOK, report.Detail)
}

func isPDF(name string) bool { return strings.EqualFold(path.Ext(name), ".pdf") }

func underAny(dirs []string, p string) bool {
	for _, d := range dirs {
		if p == d || strings.HasPrefix(p, d+"/") {
			return true
		}
	}
	return false
}

var errUnreadable = errors.New("cannot read the folder")

// scan lists the files to index, and the paths it could not look into. Links
// are skipped: one could point outside the folder, and a target inside it is
// indexed under its own name.
func scan(ctx context.Context, src *model.Source) (map[string]found, []string, error) {
	files := map[string]found{}
	var unreadable []string
	err := filepath.WalkDir(src.Location, func(p string, d fs.DirEntry, werr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		rel, err := filepath.Rel(src.Location, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if werr != nil {
			if rel == "." {
				return fmt.Errorf("%w: %v", errUnreadable, werr)
			}
			unreadable = append(unreadable, rel)
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if rel != "." && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !Includes(src, rel) || IsSecret(rel) {
			return nil
		}
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil // deleted meanwhile
		}
		if err != nil {
			unreadable = append(unreadable, rel)
			return nil
		}
		if len(files) >= maxFiles {
			return fmt.Errorf("%s has more than %d matching files; link a smaller folder or narrow the file patterns", src.Location, maxFiles)
		}
		files[rel] = found{p, info}
		return nil
	})
	return files, unreadable, err
}

// readFile returns a file's content, or why it cannot be indexed and whether
// that could pass without the file changing.
func readFile(file found) (raw []byte, problem string, retry bool) {
	limit := int64(maxTextFile)
	if isPDF(file.abs) {
		limit = maxPDFFile
	}
	tooLarge := fmt.Sprintf("larger than %d MB", limit>>20)
	if file.info.Size() > limit {
		return nil, tooLarge, false
	}
	f, err := os.Open(file.abs)
	if err != nil {
		return nil, "cannot read it: " + err.Error(), true
	}
	defer f.Close()
	// Between the scan and now the file could have become a link elsewhere.
	if info, err := f.Stat(); err != nil || !os.SameFile(info, file.info) {
		return nil, "it was replaced while being read", true
	}
	raw, err = io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, "cannot read it: " + err.Error(), true
	}
	if int64(len(raw)) > limit {
		return nil, tooLarge, false
	}
	return raw, "", false
}
