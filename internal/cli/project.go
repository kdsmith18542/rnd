package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/kdsmith18542/rnd/internal/cite"
	"github.com/kdsmith18542/rnd/internal/github"
	"github.com/kdsmith18542/rnd/internal/model"
)

func newProjectCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "project",
		Short: "Manage the coding projects you are doing R&D for",
	}
	var name string
	addCmd := &cobra.Command{
		Use:   "add <path>",
		Short: "Register a project folder (read-only context for the R&D analyst)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				pr, err := rt.Store.CreateProject(args[0], name)
				if err != nil {
					return err
				}
				if remote := github.RemoteURL(pr.Path); remote != "" {
					pr.RepoURL = remote
					_ = rt.Store.UpdateProject(pr)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Added project %s\n  name: %s\n  path: %s\n", pr.ID, pr.Name, pr.Path)
				if pr.RepoURL != "" {
					fmt.Fprintf(cmd.OutOrStdout(), "  repo: %s\n", pr.RepoURL)
				}
				return nil
			})
		},
	}
	addCmd.Flags().StringVar(&name, "name", "", "Display name (default: folder name)")
	cmd.AddCommand(addCmd)

	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List registered projects",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				projects, err := rt.Store.ListProjects()
				if err != nil {
					return err
				}
				if len(projects) == 0 {
					fmt.Fprintln(cmd.OutOrStdout(), "No projects yet. Add one with `rnd project add <path>` (or in the GUI).")
					return nil
				}
				tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
				fmt.Fprintln(tw, "ID\tNAME\tPATH\tDEFAULT MODEL")
				for _, p := range projects {
					dm := p.DefaultModel
					if dm == "" {
						dm = "—"
					}
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", p.ID, p.Name, p.Path, dm)
				}
				return tw.Flush()
			})
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "remove <id-or-path>",
		Short: "Remove a project from rnd (files on disk are never touched)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				pr, err := rt.Store.GetProject(args[0])
				if err != nil {
					pr, err = rt.Store.GetProjectByPath(args[0])
				}
				if err != nil {
					return fmt.Errorf("project not found: %s", args[0])
				}
				if err := rt.Store.DeleteProject(pr.ID); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Removed project %s (%s). Files on disk were not touched.\n", pr.ID, pr.Path)
				return nil
			})
		},
	})
	return cmd
}

func validStatusValue(s string) bool {
	switch s {
	case "", "inbox", "reading", "used", "cited", "discarded":
		return true
	}
	return false
}

func newLibraryCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "library",
		Short: "Manage a project's persistent research library (papers + notes)",
	}
	var projectRef string

	// list
	var statusFilter string
	var listJSON, listBrief bool
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List saved papers with status, tags and notes",
		RunE: func(cmd *cobra.Command, args []string) error {
			statusFilter = strings.ToLower(strings.TrimSpace(statusFilter))
			if !validStatusValue(statusFilter) {
				return fmt.Errorf("invalid status %q (valid: inbox, reading, used, cited, discarded)", statusFilter)
			}
			return withRuntime(func(rt *Runtime) error {
				pr, err := readProject(cmd, rt, projectRef)
				if err != nil {
					return err
				}
				items, err := rt.Store.ListLibrary(pr.ID)
				if err != nil {
					return err
				}
				filtered := make([]*model.LibraryItem, 0, len(items))
				for _, it := range items {
					if statusFilter != "" && it.Status != statusFilter {
						continue
					}
					filtered = append(filtered, it)
				}
				if listJSON {
					if listBrief {
						return printJSON(cmd.OutOrStdout(), map[string]any{
							"project_id": pr.ID, "count": len(filtered), "items": briefLibraryItems(filtered),
						})
					}
					return printJSON(cmd.OutOrStdout(), map[string]any{"project_id": pr.ID, "items": filtered})
				}
				if len(filtered) == 0 {
					if statusFilter != "" {
						fmt.Fprintf(cmd.OutOrStdout(), "No library papers with status %q in %s.\n", statusFilter, pr.Name)
					} else {
						fmt.Fprintf(cmd.OutOrStdout(), "Library for %s is empty.\n", pr.Name)
					}
					return nil
				}
				noun := "papers"
				if len(filtered) == 1 {
					noun = "paper"
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Library for %s (%d %s)\n\n", pr.Name, len(filtered), noun)
				for _, it := range filtered {
					p := it.Paper
					year := ""
					if p.Year > 0 {
						year = fmt.Sprintf(" (%d)", p.Year)
					}
					fmt.Fprintf(cmd.OutOrStdout(), "[%s] %s — %s%s\n", it.Status, p.ID, p.Title, year)
					if len(it.Tags) > 0 {
						fmt.Fprintf(cmd.OutOrStdout(), "    tags: %s\n", strings.Join(it.Tags, ", "))
					}
					for _, n := range it.Notes {
						fmt.Fprintf(cmd.OutOrStdout(), "    note: %s\n", n.Body)
					}
				}
				return nil
			})
		},
	}
	listCmd.Flags().StringVarP(&projectRef, "project", "p", "", "Project ID or path (default: RND_PROJECT, configured default, or current directory)")
	listCmd.Flags().StringVar(&statusFilter, "status", "", "Filter by status (inbox, reading, used, cited, discarded)")
	listCmd.Flags().BoolVar(&listJSON, "json", false, "Output JSON")
	listCmd.Flags().BoolVar(&listBrief, "brief", false, "With --json, output compact items (no abstracts, notes trimmed to 500 chars)")
	cmd.AddCommand(listCmd)

	// add
	var addProject, addStatus, addTags, addNote string
	var addJSON bool
	addCmd := &cobra.Command{
		Use:   "add <ref>",
		Short: "Save a paper to a project's library (ref: DOI, arXiv ID, paper ID, or search query)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			status := strings.ToLower(strings.TrimSpace(addStatus))
			if !validStatusValue(status) {
				return fmt.Errorf("invalid status %q (valid: inbox, reading, used, cited, discarded)", addStatus)
			}
			return withRuntime(func(rt *Runtime) error {
				pr, err := lookupProject(rt, addProject)
				if err != nil {
					return err
				}
				ctx, cancel := context.WithTimeout(cmd.Context(), 70*time.Second)
				defer cancel()
				ref, err := rt.Research.ResolveTitle(ctx, args[0], false)
				if err != nil {
					return err
				}
				p, err := rt.Research.GetPaper(ctx, ref, false)
				if err != nil {
					return err
				}
				if pr, err = rt.Store.RegisterProject(pr); err != nil {
					return err
				}
				if err := rt.Store.AddToLibrary(pr.ID, p.ID, status, addTags); err != nil {
					return err
				}
				if strings.TrimSpace(addNote) != "" {
					if _, err := rt.Store.AddNote(pr.ID, p.ID, addNote); err != nil {
						return err
					}
				}
				item, err := rt.Store.GetLibraryItem(pr.ID, p.ID)
				if err != nil {
					return err
				}
				if addJSON {
					return printJSON(cmd.OutOrStdout(), item)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Saved to %s: [%s] %s — %s\n", pr.Name, item.Status, p.ID, p.Title)
				if len(item.Notes) > 0 {
					fmt.Fprintf(cmd.OutOrStdout(), "Notes: %d\n", len(item.Notes))
				}
				return nil
			})
		},
	}
	addCmd.Flags().StringVarP(&addProject, "project", "p", "", "Project ID or path (default: RND_PROJECT, configured default, or current directory)")
	addCmd.Flags().StringVar(&addStatus, "status", "", "Reading status: inbox, reading, used, cited, discarded")
	addCmd.Flags().StringVar(&addTags, "tags", "", "Comma-separated tags")
	addCmd.Flags().StringVar(&addNote, "note", "", "Why this paper matters / key findings")
	addCmd.Flags().BoolVar(&addJSON, "json", false, "Output JSON")
	cmd.AddCommand(addCmd)

	// note
	var noteProject string
	noteCmd := &cobra.Command{
		Use:   "note <paper_id> <note...>",
		Short: "Append a note to a paper in the library (adds the paper if needed)",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				pr, err := lookupProject(rt, noteProject)
				if err != nil {
					return err
				}
				ctx, cancel := context.WithTimeout(cmd.Context(), 70*time.Second)
				defer cancel()
				p, err := rt.Research.GetPaper(ctx, args[0], false)
				if err != nil {
					return err
				}
				if pr, err = rt.Store.RegisterProject(pr); err != nil {
					return err
				}
				if err := rt.Store.AddToLibrary(pr.ID, p.ID, "", ""); err != nil {
					return err
				}
				n, err := rt.Store.AddNote(pr.ID, p.ID, strings.Join(args[1:], " "))
				if err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Added note #%d to %s (%s)\n", n.ID, p.ID, p.Title)
				return nil
			})
		},
	}
	noteCmd.Flags().StringVarP(&noteProject, "project", "p", "", "Project ID or path (default: RND_PROJECT, configured default, or current directory)")
	cmd.AddCommand(noteCmd)

	// remove
	var removeProject string
	removeCmd := &cobra.Command{
		Use:   "remove <paper_id>",
		Short: "Remove a paper (and its notes) from a project's library",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				pr, err := lookupProject(rt, removeProject)
				if err != nil {
					return err
				}
				if pr.ID == "" {
					return fmt.Errorf("%s is not an rnd project", pr.Path)
				}
				if err := rt.Store.RemoveFromLibrary(pr.ID, args[0]); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Removed %s from %s\n", args[0], pr.Name)
				return nil
			})
		},
	}
	removeCmd.Flags().StringVarP(&removeProject, "project", "p", "", "Project ID or path (default: RND_PROJECT, configured default, or current directory)")
	cmd.AddCommand(removeCmd)

	// search
	var searchProject, searchStatus, searchTag string
	var searchLimit int
	var searchJSON, searchBrief bool
	searchCmd := &cobra.Command{
		Use:   "search <query...>",
		Short: "Full-text search saved papers, notes, abstracts, TLDRs and tags",
		Long:  "Full-text search (SQLite FTS5) over a project's saved papers: titles, abstracts, TLDRs, tags and notes.\nPapers matching all terms come first; remaining any-term matches follow in relevance order.",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			query := strings.TrimSpace(strings.Join(args, " "))
			if err := validateSearchQuery(query); err != nil {
				return err
			}
			status := strings.ToLower(strings.TrimSpace(searchStatus))
			if !validStatusValue(status) {
				return fmt.Errorf("invalid status %q (valid: inbox, reading, used, cited, discarded)", searchStatus)
			}
			if searchLimit <= 0 {
				searchLimit = 10
			}
			if searchLimit > 100 {
				searchLimit = 100
			}
			tag := strings.ToLower(strings.TrimSpace(searchTag))
			fetchLimit := searchLimit
			if status != "" || tag != "" {
				fetchLimit = 100
			}
			return withRuntime(func(rt *Runtime) error {
				pr, err := readProject(cmd, rt, searchProject)
				if err != nil {
					return err
				}
				hits, err := rt.Store.SearchLibrary(pr.ID, query, fetchLimit)
				if err != nil {
					return err
				}
				filtered := make([]*model.LibraryItem, 0, len(hits))
				for _, it := range hits {
					if status != "" && it.Status != status {
						continue
					}
					if tag != "" && !hasTag(it.Tags, tag) {
						continue
					}
					filtered = append(filtered, it)
					if len(filtered) >= searchLimit {
						break
					}
				}
				if searchJSON {
					if searchBrief {
						return printJSON(cmd.OutOrStdout(), map[string]any{
							"project_id": pr.ID, "query": query, "count": len(filtered), "items": briefLibraryItems(filtered),
						})
					}
					return printJSON(cmd.OutOrStdout(), map[string]any{"project_id": pr.ID, "query": query, "count": len(filtered), "items": filtered})
				}
				if len(filtered) == 0 {
					fmt.Fprintf(cmd.OutOrStdout(), "No library papers match %q in %s.\n", query, pr.Name)
					return nil
				}
				noun := "papers"
				if len(filtered) == 1 {
					noun = "paper"
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Matches for %q in %s (%d %s)\n\n", query, pr.Name, len(filtered), noun)
				for _, it := range filtered {
					printLibraryItem(cmd, it)
				}
				return nil
			})
		},
	}
	searchCmd.Flags().StringVarP(&searchProject, "project", "p", "", "Project ID or path (default: RND_PROJECT, configured default, or current directory)")
	searchCmd.Flags().StringVar(&searchStatus, "status", "", "Filter by status (inbox, reading, used, cited, discarded)")
	searchCmd.Flags().StringVar(&searchTag, "tag", "", "Filter by tag")
	searchCmd.Flags().IntVar(&searchLimit, "limit", 10, "Maximum results (1-100)")
	searchCmd.Flags().BoolVar(&searchJSON, "json", false, "Output JSON")
	searchCmd.Flags().BoolVar(&searchBrief, "brief", false, "With --json, output compact items (no abstracts, notes trimmed to 500 chars)")
	cmd.AddCommand(searchCmd)

	// export
	var exportProject, exportFormat, exportStatus, exportTag, exportOutput string
	exportCmd := &cobra.Command{
		Use:   "export",
		Short: "Export the project library as BibTeX or RIS",
		Long:  "Export saved library papers as a BibTeX (.bib) or RIS (.ris) bibliography.\nUse --status or --tag to export a subset, and -o - (default) to write to stdout.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			format := strings.ToLower(strings.TrimSpace(exportFormat))
			switch format {
			case "bib", "biblatex":
				format = "bibtex"
			case "bibtex", "ris":
			default:
				return fmt.Errorf("invalid format %q (valid: bibtex, ris)", exportFormat)
			}
			status := strings.ToLower(strings.TrimSpace(exportStatus))
			if !validStatusValue(status) {
				return fmt.Errorf("invalid status %q (valid: inbox, reading, used, cited, discarded)", exportStatus)
			}
			tag := strings.ToLower(strings.TrimSpace(exportTag))
			return withRuntime(func(rt *Runtime) error {
				pr, err := readProject(cmd, rt, exportProject)
				if err != nil {
					return err
				}
				items, err := rt.Store.ListLibrary(pr.ID)
				if err != nil {
					return err
				}
				papers := make([]*model.Paper, 0, len(items))
				for _, it := range items {
					if status != "" && it.Status != status {
						continue
					}
					if tag != "" && !hasTag(it.Tags, tag) {
						continue
					}
					papers = append(papers, it.Paper)
				}
				out := ""
				ext := "bib"
				if format == "ris" {
					out = cite.ExportRIS(papers)
					ext = "ris"
				} else {
					out = cite.ExportBibTeX(papers)
				}
				dest := strings.TrimSpace(exportOutput)
				if dest == "" || dest == "-" {
					_, err := fmt.Fprint(cmd.OutOrStdout(), out)
					return err
				}
				if st, statErr := os.Stat(dest); statErr == nil && st.IsDir() {
					dest = filepath.Join(dest, "rnd-library."+ext)
				}
				if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(dest, []byte(out), 0o644); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Exported %d references as %s to %s\n", len(papers), strings.ToUpper(format), dest)
				return nil
			})
		},
	}
	exportCmd.Flags().StringVarP(&exportProject, "project", "p", "", "Project ID or path (default: RND_PROJECT, configured default, or current directory)")
	exportCmd.Flags().StringVar(&exportFormat, "format", "bibtex", "Output format: bibtex or ris")
	exportCmd.Flags().StringVar(&exportStatus, "status", "", "Only export papers with this status (inbox, reading, used, cited, discarded)")
	exportCmd.Flags().StringVar(&exportTag, "tag", "", "Only export papers with this tag")
	exportCmd.Flags().StringVarP(&exportOutput, "output", "o", "-", "Output file (or existing directory) — default: stdout")
	cmd.AddCommand(exportCmd)

	return cmd
}

func hasTag(tags []string, want string) bool {
	for _, t := range tags {
		if strings.EqualFold(t, want) {
			return true
		}
	}
	return false
}

func printLibraryItem(cmd *cobra.Command, it *model.LibraryItem) {
	p := it.Paper
	year := ""
	if p.Year > 0 {
		year = fmt.Sprintf(" (%d)", p.Year)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "[%s] %s — %s%s\n", it.Status, p.ID, p.Title, year)
	if len(it.Tags) > 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "    tags: %s\n", strings.Join(it.Tags, ", "))
	}
	if it.Snippet != "" {
		fmt.Fprintf(cmd.OutOrStdout(), "    excerpt: %s\n", it.Snippet)
	}
	for _, n := range it.Notes {
		fmt.Fprintf(cmd.OutOrStdout(), "    note: %s\n", n.Body)
	}
}
