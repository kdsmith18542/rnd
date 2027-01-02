package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/kdsmith18542/rnd/internal/cite"
	"github.com/kdsmith18542/rnd/internal/export"
	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/store"
)

func newDocumentCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "doc",
		Aliases: []string{"docs", "document"},
		Short:   "Manage project deliverables (plans, design docs, papers, reviews, memos)",
		Long:    "List, search, show, import, export and remove Markdown deliverables stored in a project's Documents.\nThe built-in analyst writes documents with its write_document tool; these commands let\nyou bring in existing Markdown files, read or search them by content and export documents into <project>/rnd-docs/.",
	}

	var listProject, listKind string
	var listJSON bool
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List documents in a project",
		RunE: func(cmd *cobra.Command, args []string) error {
			kindFilter, err := parseDocKindFlag(listKind)
			if err != nil {
				return err
			}
			return withRuntime(func(rt *Runtime) error {
				pr, err := readProject(cmd, rt, listProject)
				if err != nil {
					return err
				}
				docs, err := rt.Store.ListDocuments(pr.ID)
				if err != nil {
					return err
				}
				filtered := make([]*model.DocumentSummary, 0, len(docs))
				for _, d := range docs {
					if kindFilter != "" && d.Kind != kindFilter {
						continue
					}
					filtered = append(filtered, d)
				}
				if listJSON {
					return printJSON(cmd.OutOrStdout(), map[string]any{"project_id": pr.ID, "documents": filtered})
				}
				if len(filtered) == 0 {
					if kindFilter != "" {
						fmt.Fprintf(cmd.OutOrStdout(), "No documents of kind %q in %s.\n", kindFilter, pr.Name)
					} else {
						fmt.Fprintf(cmd.OutOrStdout(), "No documents in %s.\n", pr.Name)
					}
					return nil
				}
				tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
				fmt.Fprintln(tw, "ID\tKIND\tTITLE\tFILE\tBYTES\tUPDATED")
				for _, d := range filtered {
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\n", d.ID, d.Kind, d.Title, d.Filename, d.Bytes, d.UpdatedAt.Format("2006-01-02 15:04"))
				}
				return tw.Flush()
			})
		},
	}
	listCmd.Flags().StringVarP(&listProject, "project", "p", "", "Project ID or path (default: RND_PROJECT, configured default, or current directory)")
	listCmd.Flags().StringVar(&listKind, "kind", "", "Filter by kind: research_paper, design_doc, plan, literature_review, memo")
	listCmd.Flags().BoolVar(&listJSON, "json", false, "Output JSON")
	cmd.AddCommand(listCmd)

	var importProject, importTitle, importKind, importFilename string
	importCmd := &cobra.Command{
		Use:   "import <file.md>",
		Short: "Import a Markdown file into a project's Documents",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			content, err := readMarkdown(args[0])
			if err != nil {
				return err
			}
			title := strings.TrimSpace(importTitle)
			if title == "" {
				// Use the first Markdown heading if present, otherwise the file name.
				for _, line := range strings.Split(content, "\n") {
					l := strings.TrimSpace(line)
					if strings.HasPrefix(l, "# ") {
						title = strings.TrimSpace(strings.TrimPrefix(l, "# "))
						break
					}
				}
			}
			if title == "" {
				stem := strings.TrimSuffix(filepath.Base(args[0]), filepath.Ext(args[0]))
				title = strings.ReplaceAll(stem, "-", " ")
			}
			kind := model.DocKindMemo
			if strings.TrimSpace(importKind) != "" {
				k, ok := store.ParseDocKind(importKind)
				if !ok {
					return fmt.Errorf("invalid kind %q (valid: research_paper, design_doc, plan, literature_review, memo)", importKind)
				}
				kind = k
			}
			return withRuntime(func(rt *Runtime) error {
				pr, err := resolveProject(rt, importProject)
				if err != nil {
					return err
				}
				existing, err := rt.Store.ListDocuments(pr.ID)
				if err != nil {
					return err
				}
				for _, d := range existing {
					if d.Title == title {
						fmt.Fprintf(cmd.ErrOrStderr(), "Note: %s has the same title. To revise it instead of keeping two copies: rnd doc update %s <file.md>\n", d.ID, d.ID)
						break
					}
				}
				doc := &model.Document{
					ProjectID: pr.ID,
					Title:     title,
					Kind:      kind,
					Filename:  importFilename,
					Content:   content,
				}
				if err := rt.Store.SaveDocument(doc); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Imported %s\n  id: %s\n  kind: %s\n  file: %s\n  bytes: %d\n  project: %s\n", doc.Title, doc.ID, doc.Kind, doc.Filename, len(doc.Content), pr.Name)
				noteCitations(cmd, rt, doc)
				return nil
			})
		},
	}
	updateCmd := &cobra.Command{
		Use:   "update <document-id> <file.md>",
		Short: "Replace a document's text from a file (the old text stays in the history)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			content, err := readMarkdown(args[1])
			if err != nil {
				return err
			}
			return withRuntime(func(rt *Runtime) error {
				doc, err := rt.Store.GetDocument(args[0])
				if err != nil {
					return fmt.Errorf("document not found: %s", args[0])
				}
				if doc.Content == content {
					fmt.Fprintf(cmd.OutOrStdout(), "%s is already up to date\n", doc.Title)
					return nil
				}
				doc.Content = content
				if err := rt.Store.SaveDocument(doc); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Updated %s\n  id: %s\n  bytes: %d\n", doc.Title, doc.ID, len(doc.Content))
				noteCitations(cmd, rt, doc)
				return nil
			})
		},
	}
	cmd.AddCommand(updateCmd)
	importCmd.Flags().StringVarP(&importProject, "project", "p", "", "Project ID or path (default: RND_PROJECT, configured default, or current directory)")
	importCmd.Flags().StringVar(&importTitle, "title", "", "Document title (default: first Markdown heading or file name)")
	importCmd.Flags().StringVar(&importKind, "kind", "", "Document kind: research_paper, design_doc, plan, literature_review, memo (default: memo)")
	importCmd.Flags().StringVar(&importFilename, "filename", "", "Export file name (default: slug of the title)")
	cmd.AddCommand(importCmd)

	var exportOut string
	var exportForce bool
	exportCmd := &cobra.Command{
		Use:   "export <document-id>",
		Short: "Export a document as Markdown (default: <project>/rnd-docs/<filename>)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				doc, err := rt.Store.GetDocument(args[0])
				if err != nil {
					return fmt.Errorf("document not found: %s", args[0])
				}
				if strings.TrimSpace(exportOut) == "-" {
					_, err := fmt.Fprint(cmd.OutOrStdout(), doc.Content)
					return err
				}
				pr, err := rt.Store.GetProject(doc.ProjectID)
				if err != nil {
					return err
				}
				dest := strings.TrimSpace(exportOut)
				if dest == "" {
					dest, err = export.ToProject(rt.Store, pr, doc, exportForce)
					var changed *export.ChangedError
					var badPath *export.PathError
					switch {
					case errors.As(err, &changed):
						return fmt.Errorf("%w; keep the changes with `rnd doc update %s %s`, or replace the file with --force", err, doc.ID, changed.Path)
					case errors.As(err, &badPath):
						return fmt.Errorf("%w; choose the destination with -o", err)
					case err != nil:
						return err
					}
					fmt.Fprintf(cmd.OutOrStdout(), "%s\n", dest)
					return nil
				}
				if st, statErr := os.Stat(dest); statErr == nil && st.IsDir() || strings.HasSuffix(dest, string(os.PathSeparator)) {
					dest = filepath.Join(dest, export.FileName(doc))
				}
				if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(dest, []byte(doc.Content), 0o644); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s\n", dest)
				return nil
			})
		},
	}
	exportCmd.Flags().StringVarP(&exportOut, "out", "o", "", "Destination file or directory, or - for stdout (default: <project>/rnd-docs/<filename>)")
	exportCmd.Flags().BoolVar(&exportForce, "force", false, "Replace the file in rnd-docs even if it was edited since its last export")
	cmd.AddCommand(exportCmd)

	// show (read the Markdown content without exporting a file)
	var showJSON bool
	var showVersion int
	showCmd := &cobra.Command{
		Use:     "show <document-id>",
		Aliases: []string{"read", "cat"},
		Short:   "Print a document's Markdown content (--json for full metadata and content)",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				doc, err := rt.Store.GetDocument(args[0])
				if err != nil {
					return fmt.Errorf("document not found: %s", args[0])
				}
				if cmd.Flags().Changed("version") {
					v, err := rt.Store.GetDocumentVersion(doc.ID, showVersion)
					if err != nil {
						return versionErr(doc.ID, showVersion, err)
					}
					if showJSON {
						return printJSON(cmd.OutOrStdout(), v)
					}
					_, err = fmt.Fprint(cmd.OutOrStdout(), v.Content)
					return err
				}
				if showJSON {
					return printJSON(cmd.OutOrStdout(), doc)
				}
				_, err = fmt.Fprint(cmd.OutOrStdout(), doc.Content)
				return err
			})
		},
	}
	showCmd.Flags().BoolVar(&showJSON, "json", false, "Output the full document object as JSON")
	showCmd.Flags().IntVar(&showVersion, "version", 0, "Show an earlier version (see doc history)")
	cmd.AddCommand(showCmd)

	var checkJSON bool
	checkCmd := &cobra.Command{
		Use:   "check <document-id>",
		Short: "Check a document's citations against the project's library",
		Long: "Find the papers a document cites and compare them with what rnd has stored: whether each one is\n" +
			"saved in the project's library, and whether the title, author and year written next to an identifier\n" +
			"fit the paper it belongs to. Nothing is looked up online. The check does not show whether a paper\n" +
			"supports what the document says.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				doc, err := rt.Store.GetDocument(args[0])
				if err != nil {
					return fmt.Errorf("document not found: %s", args[0])
				}
				report, err := cite.CheckDocument(rt.Store, doc)
				if err != nil {
					return err
				}
				if checkJSON {
					return printJSON(cmd.OutOrStdout(), map[string]any{"document_id": doc.ID, "citations": report})
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s\n%s\n%s", doc.Title, report.Line(), report.Text())
				return nil
			})
		},
	}
	checkCmd.Flags().BoolVar(&checkJSON, "json", false, "Output JSON")
	cmd.AddCommand(checkCmd)

	var bibJSON, bibInsert bool
	bibCmd := &cobra.Command{
		Use:   "bibliography <document-id>",
		Short: "Generate a reference list for the papers a document cites (optionally insert it)",
		Long: "Build a Markdown reference list from the papers a document cites by identifier, using only what rnd has\n" +
			"stored. Add --insert to replace or append the document's References section; the previous text stays in\n" +
			"the document's version history. Citations rnd cannot resolve are reported and left out.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				doc, err := rt.Store.GetDocument(args[0])
				if err != nil {
					return fmt.Errorf("document not found: %s", args[0])
				}
				bib, err := cite.BuildBibliography(rt.Store, doc)
				if err != nil {
					return err
				}
				if bibInsert {
					if len(bib.Entries) == 0 {
						return fmt.Errorf("no cited papers could be resolved for %s; nothing was inserted", doc.ID)
					}
					content := cite.InsertBibliography(doc.Content, bib)
					if content != doc.Content {
						doc.Content = content
						if err := rt.Store.SaveDocument(doc); err != nil {
							return err
						}
					}
					fmt.Fprintf(cmd.OutOrStdout(), "Inserted %d reference(s) into %s\n  id: %s\n  bytes: %d\n", len(bib.Entries), doc.Title, doc.ID, len(doc.Content))
					for _, u := range bib.Unresolved {
						fmt.Fprintf(cmd.ErrOrStderr(), "Unresolved citation: %s\n", u)
					}
					noteCitations(cmd, rt, doc)
					return nil
				}
				if bibJSON {
					return printJSON(cmd.OutOrStdout(), map[string]any{"document_id": doc.ID, "bibliography": bib, "markdown": bib.Markdown()})
				}
				if len(bib.Entries) == 0 {
					fmt.Fprintf(cmd.OutOrStdout(), "No cited papers could be resolved for %s.\n", doc.Title)
				} else {
					fmt.Fprintf(cmd.OutOrStdout(), "## References\n\n%s", bib.Markdown())
				}
				for _, u := range bib.Unresolved {
					fmt.Fprintf(cmd.ErrOrStderr(), "Unresolved citation: %s\n", u)
				}
				return nil
			})
		},
	}
	bibCmd.Flags().BoolVar(&bibJSON, "json", false, "Output JSON (entries, unresolved citations and Markdown)")
	bibCmd.Flags().BoolVar(&bibInsert, "insert", false, "Insert or replace the document's References section (keeps the previous version)")
	cmd.AddCommand(bibCmd)

	var historyJSON bool
	historyCmd := &cobra.Command{
		Use:     "history <document-id>",
		Aliases: []string{"versions"},
		Short:   "List a document's earlier versions",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				doc, err := rt.Store.GetDocument(args[0])
				if err != nil {
					return fmt.Errorf("document not found: %s", args[0])
				}
				versions, err := rt.Store.ListDocumentVersions(doc.ID)
				if err != nil {
					return err
				}
				out := cmd.OutOrStdout()
				if historyJSON {
					return printJSON(out, map[string]any{"document_id": doc.ID, "count": len(versions), "versions": versions})
				}
				if len(versions) == 0 {
					fmt.Fprintf(out, "%s has no earlier versions.\n", doc.Title)
					return nil
				}
				tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
				fmt.Fprintln(tw, "VERSION\tSAVED\tKIND\tBYTES\tTITLE")
				fmt.Fprintf(tw, "current\t%s\t%s\t%d\t%s\n", doc.UpdatedAt.Format("2006-01-02 15:04"), doc.Kind, len(doc.Content), doc.Title)
				for _, v := range versions {
					fmt.Fprintf(tw, "%d\t%s\t%s\t%d\t%s\n", v.Version, v.SavedAt.Format("2006-01-02 15:04"), v.Kind, v.Bytes, v.Title)
				}
				return tw.Flush()
			})
		},
	}
	historyCmd.Flags().BoolVar(&historyJSON, "json", false, "Output JSON")
	cmd.AddCommand(historyCmd)

	cmd.AddCommand(&cobra.Command{
		Use:   "restore <document-id> <version>",
		Short: "Make an earlier version current again (the replaced text stays in the history)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := strconv.Atoi(args[1])
			if err != nil || n < 1 {
				return fmt.Errorf("invalid version %q (use a number from `rnd doc history`)", args[1])
			}
			return withRuntime(func(rt *Runtime) error {
				doc, err := rt.Store.RestoreDocumentVersion(args[0], n)
				if err != nil {
					return versionErr(args[0], n, err)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Restored version %d of %s (%s).\n", n, doc.ID, doc.Title)
				return nil
			})
		},
	})

	cmd.AddCommand(&cobra.Command{
		Use:   "remove <document-id>",
		Short: "Delete a document and its history from rnd (exported files are untouched)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				doc, err := rt.Store.GetDocument(args[0])
				if err != nil {
					return fmt.Errorf("document not found: %s", args[0])
				}
				if err := rt.Store.DeleteDocument(doc.ID); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Removed document %s (%s). Exported files are untouched.\n", doc.ID, doc.Title)
				return nil
			})
		},
	})

	// search
	var searchProject, searchKind string
	var searchLimit int
	var searchJSON bool
	searchCmd := &cobra.Command{
		Use:   "search <query...>",
		Short: "Full-text search documents by title, kind, file name or content",
		Long:  "Full-text search (SQLite FTS5) over a project's Markdown deliverables. Returns document metadata and a highlighted snippet around the match.\nDocuments matching all terms come first; remaining any-term matches follow in relevance order.",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			query := strings.TrimSpace(strings.Join(args, " "))
			if err := validateSearchQuery(query); err != nil {
				return err
			}
			kindFilter, err := parseDocKindFlag(searchKind)
			if err != nil {
				return err
			}
			if searchLimit <= 0 {
				searchLimit = 10
			}
			if searchLimit > 50 {
				searchLimit = 50
			}
			fetchLimit := searchLimit
			if kindFilter != "" {
				fetchLimit = 50
			}
			return withRuntime(func(rt *Runtime) error {
				pr, err := readProject(cmd, rt, searchProject)
				if err != nil {
					return err
				}
				hits, err := rt.Store.SearchDocuments(pr.ID, query, fetchLimit)
				if err != nil {
					return err
				}
				docs := make([]*model.DocumentSummary, 0, len(hits))
				for _, d := range hits {
					if kindFilter != "" && d.Kind != kindFilter {
						continue
					}
					docs = append(docs, d)
					if len(docs) >= searchLimit {
						break
					}
				}
				if searchJSON {
					return printJSON(cmd.OutOrStdout(), map[string]any{"project_id": pr.ID, "query": query, "count": len(docs), "documents": docs})
				}
				if len(docs) == 0 {
					fmt.Fprintf(cmd.OutOrStdout(), "No documents match %q in %s.\n", query, pr.Name)
					return nil
				}
				noun := "documents"
				if len(docs) == 1 {
					noun = "document"
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Matches for %q in %s (%d %s)\n\n", query, pr.Name, len(docs), noun)
				for _, d := range docs {
					fmt.Fprintf(cmd.OutOrStdout(), "[%s] %s\n  id: %s · file: %s · %d bytes · updated %s\n", d.Kind, d.Title, d.ID, d.Filename, d.Bytes, d.UpdatedAt.Format("2006-01-02 15:04"))
					if snip := strings.Join(strings.Fields(d.Snippet), " "); snip != "" {
						fmt.Fprintf(cmd.OutOrStdout(), "  match: %s\n", snip)
					}
					fmt.Fprintln(cmd.OutOrStdout())
				}
				return nil
			})
		},
	}
	searchCmd.Flags().StringVarP(&searchProject, "project", "p", "", "Project ID or path (default: RND_PROJECT, configured default, or current directory)")
	searchCmd.Flags().StringVar(&searchKind, "kind", "", "Filter by kind: research_paper, design_doc, plan, literature_review, memo")
	searchCmd.Flags().IntVar(&searchLimit, "limit", 10, "Maximum documents (1-50)")
	searchCmd.Flags().BoolVar(&searchJSON, "json", false, "Output JSON")
	cmd.AddCommand(searchCmd)

	return cmd
}

// noteCitations tells the user when the citations of a document that was just
// saved need attention.
func noteCitations(cmd *cobra.Command, rt *Runtime, doc *model.Document) {
	report, err := cite.CheckDocument(rt.Store, doc)
	if err != nil || report.Issues() == 0 {
		return
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "Note: citations: %s. Details: rnd doc check %s\n", report.Line(), doc.ID)
}

func versionErr(docID string, version int, err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("document %s has no version %d (see `rnd doc history %s`)", docID, version, docID)
	}
	return err
}

// parseDocKindFlag validates an optional --kind value; it returns "" when the
// flag was not given.
func parseDocKindFlag(flag string) (string, error) {
	if strings.TrimSpace(flag) == "" {
		return "", nil
	}
	k, ok := store.ParseDocKind(flag)
	if !ok {
		return "", fmt.Errorf("invalid kind %q (valid: research_paper, design_doc, plan, literature_review, memo)", flag)
	}
	return k, nil
}

// readMarkdown loads a file to store as a document.
func readMarkdown(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	content := string(raw)
	if strings.TrimSpace(content) == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	if len(content) > 400_000 {
		return "", fmt.Errorf("%s is too large (%d chars; limit 400k)", path, len(content))
	}
	return content, nil
}
