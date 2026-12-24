package cli

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/keith/rnd/internal/model"
)

func gitRemote(dir string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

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
				if remote := gitRemote(pr.Path); remote != "" {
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
	var listJSON bool
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List saved papers with status, tags and notes",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				pr, err := resolveProject(rt, projectRef)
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
					return printJSON(cmd.OutOrStdout(), map[string]any{"project_id": pr.ID, "items": filtered})
				}
				if len(filtered) == 0 {
					fmt.Fprintf(cmd.OutOrStdout(), "Library for %s is empty.\n", pr.Name)
					return nil
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Library for %s (%d papers)\n\n", pr.Name, len(filtered))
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
	listCmd.Flags().StringVarP(&projectRef, "project", "p", "", "Project ID or path (default: current directory)")
	listCmd.Flags().StringVar(&statusFilter, "status", "", "Filter by status (inbox, reading, used, cited, discarded)")
	listCmd.Flags().BoolVar(&listJSON, "json", false, "Output JSON")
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
				pr, err := resolveProject(rt, addProject)
				if err != nil {
					return err
				}
				ctx, cancel := context.WithTimeout(cmd.Context(), 70*time.Second)
				defer cancel()
				p, err := rt.Research.GetPaper(ctx, args[0], false)
				if err != nil {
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
	addCmd.Flags().StringVarP(&addProject, "project", "p", "", "Project ID or path (default: current directory)")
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
				pr, err := resolveProject(rt, noteProject)
				if err != nil {
					return err
				}
				ctx, cancel := context.WithTimeout(cmd.Context(), 70*time.Second)
				defer cancel()
				p, err := rt.Research.GetPaper(ctx, args[0], false)
				if err != nil {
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
	noteCmd.Flags().StringVarP(&noteProject, "project", "p", "", "Project ID or path (default: current directory)")
	cmd.AddCommand(noteCmd)

	// remove
	var removeProject string
	removeCmd := &cobra.Command{
		Use:   "remove <paper_id>",
		Short: "Remove a paper (and its notes) from a project's library",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				pr, err := resolveProject(rt, removeProject)
				if err != nil {
					return err
				}
				if err := rt.Store.RemoveFromLibrary(pr.ID, args[0]); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Removed %s from %s\n", args[0], pr.Name)
				return nil
			})
		},
	}
	removeCmd.Flags().StringVarP(&removeProject, "project", "p", "", "Project ID or path (default: current directory)")
	cmd.AddCommand(removeCmd)

	return cmd
}
