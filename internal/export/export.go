// Package export writes documents into a project's rnd-docs folder.
package export

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/store"
)

// Dir is the folder inside a project that exports go to.
const Dir = "rnd-docs"

// ChangedError reports an existing file whose text rnd does not have, such as
// one edited after its last export.
type ChangedError struct{ Path string }

func (e *ChangedError) Error() string {
	return fmt.Sprintf("%s has changes that are not in rnd, so it was not replaced", e.Path)
}

// PathError reports an export path that is not an ordinary folder or file.
type PathError struct{ Path, Problem string }

func (e *PathError) Error() string {
	return fmt.Sprintf("%s %s, so nothing was exported", e.Path, e.Problem)
}

// FileName returns the name a document is exported under.
func FileName(doc *model.Document) string {
	name := filepath.Base(doc.Filename)
	if name == "." || name == ".." || name == string(filepath.Separator) {
		return "document.md"
	}
	return name
}

// ToProject writes doc to <project>/rnd-docs/<filename> and returns the path.
// Links are not followed. An existing file is replaced if it holds this
// document's current text or an earlier version of it, or if overwrite is set.
func ToProject(st *store.Store, pr *model.Project, doc *model.Document, overwrite bool) (string, error) {
	name := FileName(doc)
	dir := filepath.Join(pr.Path, Dir)
	dest := filepath.Join(dir, name)

	// os.Root also keeps every step inside the project if a folder is swapped
	// for a link while the export runs.
	project, err := os.OpenRoot(pr.Path)
	if err != nil {
		return "", err
	}
	defer project.Close()
	if err := project.Mkdir(Dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	info, err := project.Lstat(Dir)
	switch {
	case err != nil:
		return "", err
	case info.Mode()&fs.ModeSymlink != 0:
		return "", &PathError{dir, "is a link"}
	case !info.IsDir():
		return "", &PathError{dir, "is not a folder"}
	}
	folder, err := project.OpenRoot(Dir)
	if err != nil {
		return "", err
	}
	defer folder.Close()

	mode := fs.FileMode(0o644)
	info, err = folder.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return "", err
	case info.Mode()&fs.ModeSymlink != 0:
		return "", &PathError{dest, "is a link"}
	case !info.Mode().IsRegular():
		return "", &PathError{dest, "is not a regular file"}
	default:
		mode = info.Mode().Perm()
		if overwrite {
			break
		}
		old, err := folder.ReadFile(name)
		if err != nil {
			return "", err
		}
		if known, err := isVersion(st, doc, old); err != nil {
			return "", err
		} else if !known {
			return "", &ChangedError{dest}
		}
	}

	// Renaming a finished file into place never follows a link at name and
	// never leaves half a document behind.
	tmp := "." + name + "." + rand.Text() + ".tmp"
	f, err := folder.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(doc.Content)
	if err = errors.Join(err, f.Close()); err == nil {
		err = folder.Rename(tmp, name)
	}
	if err != nil {
		_ = folder.Remove(tmp)
		return "", err
	}
	return dest, nil
}

// isVersion reports whether text is the document's current text or an earlier
// version of it. Line endings are ignored, because git may convert them.
func isVersion(st *store.Store, doc *model.Document, text []byte) (bool, error) {
	same := func(content string) bool {
		return bytes.Equal(unixLines(text), unixLines([]byte(content)))
	}
	if same(doc.Content) {
		return true, nil
	}
	versions, err := st.ListDocumentVersions(doc.ID)
	if err != nil {
		return false, err
	}
	for _, v := range versions {
		full, err := st.GetDocumentVersion(doc.ID, v.Version)
		if err != nil {
			return false, err
		}
		if same(full.Content) {
			return true, nil
		}
	}
	return false, nil
}

func unixLines(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }
