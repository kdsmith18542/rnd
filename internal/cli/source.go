package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/research"
	"github.com/kdsmith18542/rnd/internal/source"
)

const projectFlagHelp = "Project ID or path (default: RND_PROJECT, configured default, or current directory)"

func onOff(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

func parseOnOff(v string) (bool, error) {
	switch strings.ToLower(v) {
	case "on":
		return true, nil
	case "off":
		return false, nil
	}
	return false, fmt.Errorf("use on or off, not %q", v)
}

func getSource(rt *Runtime, id string) (*model.Source, error) {
	src, err := rt.Store.GetSource(id)
	if err != nil {
		return nil, fmt.Errorf("source %s: %w (list them with: rnd source list)", id, err)
	}
	return src, nil
}

func printRefresh(w io.Writer, src *model.Source, r *source.Report) {
	if r.Unavailable != "" {
		fmt.Fprintf(w, "%s is unavailable: %s\nIts index is kept, so searches may return old text.\n", src.Title, r.Unavailable)
		return
	}
	fmt.Fprintf(w, "%s: %d added, %d changed, %d removed\n", src.Title, r.Added, r.Changed, r.Removed)
	if r.Detail != "" {
		fmt.Fprintf(w, "  %s\n", r.Detail)
	}
}

func printAccessOn(w io.Writer) {
	fmt.Fprintln(w, "AI access is on: text from this folder will be sent to the model provider you choose.")
}

func newSourceCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "source",
		Aliases: []string{"sources"},
		Short:   "Link folders to a project and search them in place",
		Long: "Link a folder of notes, plans or PDFs to a project. rnd indexes the files where they\n" +
			"are, without copying them, and checks for changes before each search.\n\n" +
			"AI models cannot read a linked folder until you allow it with --allow-ai or\n" +
			"rnd source access <id> on.",
	}

	var addProject, addInclude, addExclude string
	var addAI, addHistory, addOutside, addJSON bool
	add := &cobra.Command{
		Use:   "add <folder>",
		Short: "Link a folder (AI access stays off unless you allow it)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := signalContext()
			defer cancel()
			return withRuntime(func(rt *Runtime) error {
				pr, err := lookupProject(rt, addProject)
				if err != nil {
					return err
				}
				opt := source.LinkOptions{Include: splitCSV(addInclude), Exclude: splitCSV(addExclude), AIAccess: addAI, KeepHistory: addHistory, AllowOutside: addOutside}
				if err := source.Check(pr, args[0], opt); err != nil {
					var outside *source.OutsideError
					if errors.As(err, &outside) {
						return fmt.Errorf("%w; to link it anyway, add --outside", err)
					}
					return err
				}
				if pr, err = rt.Store.RegisterProject(pr); err != nil {
					return err
				}
				src, report, err := source.Link(ctx, rt.Store, pr, args[0], opt)
				if err != nil {
					return err
				}
				if addJSON {
					return printJSON(cmd.OutOrStdout(), src)
				}
				w := cmd.OutOrStdout()
				fmt.Fprintf(w, "Linked %s\n  id: %s\n  folder: %s\n  indexed: %d files, %d passages\n  project: %s\n", src.Title, src.ID, src.Location, src.Files, src.Passages, pr.Name)
				if src.Problems > 0 {
					fmt.Fprintf(w, "  not indexed: %d files (see: rnd source show %s)\n", src.Problems, src.ID)
				}
				if report.Detail != "" {
					fmt.Fprintf(w, "  %s\n", report.Detail)
				}
				if src.AIAccess {
					printAccessOn(w)
				} else {
					fmt.Fprintf(w, "AI access is off: the analyst cannot read anything in this folder. To allow it: rnd source access %s on\n", src.ID)
				}
				return nil
			})
		},
	}
	add.Flags().StringVarP(&addProject, "project", "p", "", projectFlagHelp)
	add.Flags().StringVar(&addInclude, "include", "", "File name patterns to index, comma-separated (default: "+strings.Join(source.DefaultInclude, ",")+")")
	add.Flags().StringVar(&addExclude, "exclude", "", "File name patterns to leave out, comma-separated, e.g. *.go.txt")
	add.Flags().BoolVar(&addAI, "allow-ai", false, "Let AI models read the folder")
	add.Flags().BoolVar(&addHistory, "keep-history", false, "Keep the text of earlier versions in rnd's database")
	add.Flags().BoolVar(&addOutside, "outside", false, "Allow a folder outside the project")
	add.Flags().BoolVar(&addJSON, "json", false, "Output JSON")

	var listProject string
	var listJSON bool
	list := &cobra.Command{
		Use:   "list",
		Short: "List a project's linked folders",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				pr, err := readProject(cmd, rt, listProject)
				if err != nil {
					return err
				}
				sources, err := rt.Store.ListSources(pr.ID)
				if err != nil {
					return err
				}
				if listJSON {
					return printJSON(cmd.OutOrStdout(), map[string]any{"project_id": pr.ID, "sources": sources})
				}
				if len(sources) == 0 {
					fmt.Fprintf(cmd.OutOrStdout(), "No linked folders in %s. Link one with: rnd source add <folder>\n", pr.Name)
					return nil
				}
				tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
				fmt.Fprintln(tw, "ID\tFOLDER\tAI ACCESS\tHISTORY\tFILES\tPASSAGES\tSTATUS")
				for _, s := range sources {
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%d\t%s\n", s.ID, s.Title, onOff(s.AIAccess), onOff(s.KeepHistory), s.Files, s.Passages, s.Status)
				}
				return tw.Flush()
			})
		},
	}
	list.Flags().StringVarP(&listProject, "project", "p", "", projectFlagHelp)
	list.Flags().BoolVar(&listJSON, "json", false, "Output JSON")

	var showJSON bool
	show := &cobra.Command{
		Use:   "show <source-id>",
		Short: "Show a linked folder's settings and the files that could not be indexed",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				src, err := getSource(rt, args[0])
				if err != nil {
					return err
				}
				files, err := rt.Store.SourceFiles(src.ID)
				if err != nil {
					return err
				}
				problems := []*model.SourceFile{}
				for _, f := range files {
					if f.Problem != "" {
						problems = append(problems, f)
					}
				}
				if showJSON {
					return printJSON(cmd.OutOrStdout(), map[string]any{"source": src, "not_indexed": problems})
				}
				w := cmd.OutOrStdout()
				fmt.Fprintf(w, "%s\n  id: %s\n  folder: %s\n  patterns: %s\n  AI access: %s\n  keep history: %s\n  files: %d (%d passages)\n  status: %s\n",
					src.Title, src.ID, src.Location, strings.Join(src.Include, ", "), onOff(src.AIAccess), onOff(src.KeepHistory), src.Files, src.Passages, src.Status)
				if len(src.Exclude) > 0 {
					fmt.Fprintf(w, "  left out: %s\n", strings.Join(src.Exclude, ", "))
				}
				if src.StatusDetail != "" {
					fmt.Fprintf(w, "  detail: %s\n", src.StatusDetail)
				}
				fmt.Fprintf(w, "  last checked: %s\n", src.CheckedAt.Format("2006-01-02 15:04"))
				for _, f := range problems {
					fmt.Fprintf(w, "  not indexed: %s: %s\n", f.Path, f.Problem)
				}
				return nil
			})
		},
	}
	show.Flags().BoolVar(&showJSON, "json", false, "Output JSON")

	refresh := &cobra.Command{
		Use:   "refresh <source-id>",
		Short: "Read every file in a linked folder again",
		Long:  "Read every file in a linked folder again. This is rarely needed: each search already\nchecks for files whose size or modification time changed.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := signalContext()
			defer cancel()
			return withRuntime(func(rt *Runtime) error {
				src, err := getSource(rt, args[0])
				if err != nil {
					return err
				}
				report, err := source.Refresh(ctx, rt.Store, src, true)
				if err != nil {
					return err
				}
				printRefresh(cmd.OutOrStdout(), src, report)
				return nil
			})
		},
	}

	access := &cobra.Command{
		Use:       "access <source-id> on|off",
		Short:     "Allow or stop AI models reading a linked folder",
		Args:      cobra.ExactArgs(2),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			on, err := parseOnOff(args[1])
			if err != nil {
				return err
			}
			return withRuntime(func(rt *Runtime) error {
				src, err := getSource(rt, args[0])
				if err != nil {
					return err
				}
				if err := rt.Store.SetSourceAccess(src.ID, on); err != nil {
					return err
				}
				if on {
					printAccessOn(cmd.OutOrStdout())
				} else {
					fmt.Fprintln(cmd.OutOrStdout(), "AI access is off. Text already sent cannot be taken back, and analyst sessions that quoted it still contain it.")
				}
				return nil
			})
		},
	}

	keep := &cobra.Command{
		Use:       "keep-history <source-id> on|off",
		Short:     "Keep or stop keeping earlier versions of a linked folder's text files",
		Args:      cobra.ExactArgs(2),
		ValidArgs: []string{"on", "off"},
		RunE: func(cmd *cobra.Command, args []string) error {
			on, err := parseOnOff(args[1])
			if err != nil {
				return err
			}
			ctx, cancel := signalContext()
			defer cancel()
			return withRuntime(func(rt *Runtime) error {
				src, err := getSource(rt, args[0])
				if err != nil {
					return err
				}
				if err := rt.Store.SetSourceHistory(src.ID, on); err != nil {
					return err
				}
				if !on {
					fmt.Fprintln(cmd.OutOrStdout(), "No new versions will be kept. Versions already kept stay until the source is removed.")
					return nil
				}
				src.KeepHistory = true
				report, err := source.Refresh(ctx, rt.Store, src, true) // keep the current text as the first version
				if err != nil {
					return err
				}
				printRefresh(cmd.OutOrStdout(), src, report)
				fmt.Fprintln(cmd.OutOrStdout(), "Versions are kept in rnd's database and its backups. Edits made between two checks are missed, so this does not replace a backup.")
				return nil
			})
		},
	}

	var excludeClear bool
	exclude := &cobra.Command{
		Use:   "exclude <source-id> <patterns>",
		Short: "Choose which files of a linked folder to leave out",
		Long:  "Leave out files whose names match the patterns, comma-separated, such as '*.go.txt'.\nThe patterns replace any set before. Versions already kept of those files stay.",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			patterns := []string{}
			if len(args) == 2 {
				patterns = splitCSV(args[1])
			}
			if (len(patterns) == 0) != excludeClear {
				return errors.New("give the patterns to leave out, or --clear to leave nothing out")
			}
			ctx, cancel := signalContext()
			defer cancel()
			return withRuntime(func(rt *Runtime) error {
				src, err := getSource(rt, args[0])
				if err != nil {
					return err
				}
				report, err := source.SetExclude(ctx, rt.Store, src, patterns)
				if err != nil {
					return err
				}
				printRefresh(cmd.OutOrStdout(), src, report)
				return nil
			})
		},
	}
	exclude.Flags().BoolVar(&excludeClear, "clear", false, "Leave nothing out")

	var historyPrivate bool
	history := &cobra.Command{
		Use:   "history <source-id> [file] [version]",
		Short: "List kept versions of files, or print one",
		Args:  cobra.RangeArgs(1, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				src, err := getSource(rt, args[0])
				if err != nil {
					return err
				}
				file := ""
				if len(args) > 1 {
					file = filepath.ToSlash(filepath.Clean(args[1]))
				}
				if len(args) == 3 {
					version, err := strconv.Atoi(args[2])
					if err != nil {
						return fmt.Errorf("invalid version %q", args[2])
					}
					if !src.AIAccess {
						if !historyPrivate {
							return fmt.Errorf("AI access to %s is off; to print the text yourself, add --include-private", src.Title)
						}
						warnPrivate(cmd)
					}
					rev, err := rt.Store.GetSourceRevision(src.ID, file, version)
					if err != nil {
						return fmt.Errorf("version %d of %s: %w", version, file, err)
					}
					_, err = io.WriteString(cmd.OutOrStdout(), rev.Content)
					return err
				}
				revisions, err := rt.Store.SourceRevisions(src.ID, file)
				if err != nil {
					return err
				}
				if len(revisions) == 0 {
					fmt.Fprintln(cmd.OutOrStdout(), "No kept versions.")
					return nil
				}
				tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
				fmt.Fprintln(tw, "FILE\tVERSION\tBYTES\tSEEN")
				for _, r := range revisions {
					fmt.Fprintf(tw, "%s\t%d\t%d\t%s\n", r.Path, r.Revision, r.Bytes, r.SeenAt.Format("2006-01-02 15:04"))
				}
				return tw.Flush()
			})
		},
	}
	history.Flags().BoolVar(&historyPrivate, "include-private", false, "Print text from a folder whose AI access is off")

	var removeHistory bool
	remove := &cobra.Command{
		Use:     "remove <source-id>",
		Aliases: []string{"rm", "unlink"},
		Short:   "Unlink a folder (its files are not touched)",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				src, err := getSource(rt, args[0])
				if err != nil {
					return err
				}
				revisions, err := rt.Store.SourceRevisions(src.ID, "")
				if err != nil {
					return err
				}
				if len(revisions) > 0 && !removeHistory {
					return fmt.Errorf("%s has %d kept versions that would be deleted for good; to remove it anyway, add --delete-history", src.Title, len(revisions))
				}
				if err := rt.Store.DeleteSource(src.ID); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Unlinked %s. The files in %s were not touched.\n", src.Title, src.Location)
				return nil
			})
		},
	}
	remove.Flags().BoolVar(&removeHistory, "delete-history", false, "Also delete the versions rnd kept")

	cmd.AddCommand(add, list, show, newSourceSearchCmd(), refresh, access, exclude, keep, history, remove)
	return cmd
}

func warnPrivate(cmd *cobra.Command) {
	fmt.Fprintln(cmd.ErrOrStderr(), "Warning: this includes text from folders whose AI access is off. If an AI agent runs this, or you run it inside an AI chat or coding app, that text goes to its provider.")
}

func newSourceSearchCmd() *cobra.Command {
	var project, sourceID string
	var limit int
	var private, asJSON bool
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search the text of linked folders",
		Long: "Search the text of linked folders by passage. Files that changed are read again first.\n\n" +
			"rnd cannot tell whether you or an AI agent runs this command, so folders whose AI\n" +
			"access is off are left out unless you add --include-private.\n\n" +
			"A partial match lacks some of the search words.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			query := strings.Join(args, " ")
			if err := validateSearchQuery(query); err != nil {
				return err
			}
			ctx, cancel := signalContext()
			defer cancel()
			return withRuntime(func(rt *Runtime) error {
				pr, sources, err := searchScope(cmd, rt, project, sourceID)
				if err != nil {
					return err
				}
				searched, withheld, err := refreshForSearch(ctx, cmd, rt, sources, private)
				if err != nil {
					return err
				}
				ids := make([]string, len(searched))
				byID := map[string]*model.Source{}
				for i, s := range searched {
					ids[i], byID[s.ID] = s.ID, s
				}
				hits, err := rt.Store.SearchPassages(ids, query, limit)
				if err != nil {
					return err
				}
				if asJSON {
					return printJSON(cmd.OutOrStdout(), map[string]any{"project_id": pr, "query": query, "count": len(hits), "passages": hits, "withheld_sources": withheld})
				}
				w := cmd.OutOrStdout()
				if len(hits) == 0 {
					fmt.Fprintln(w, "No matching passages.")
					return nil
				}
				for i, h := range hits {
					if i > 0 {
						fmt.Fprintln(w)
					}
					where := filepath.ToSlash(filepath.Join(byID[h.SourceID].Title, filepath.FromSlash(h.Path)))
					if h.Page > 0 {
						where += fmt.Sprintf(" p. %d", h.Page)
					} else {
						where += fmt.Sprintf(":%d-%d", h.LineStart, h.LineEnd)
					}
					if h.Partial {
						where += "  (partial match)"
					}
					fmt.Fprintln(w, where)
					if h.Heading != "" {
						fmt.Fprintf(w, "  [%s]\n", h.Heading)
					}
					fmt.Fprintf(w, "  %s\n", research.TruncateText(h.Preview, 1000))
				}
				return nil
			})
		},
	}
	cmd.Flags().StringVarP(&project, "project", "p", "", projectFlagHelp)
	cmd.Flags().StringVar(&sourceID, "source", "", "Search only this source")
	cmd.Flags().IntVarP(&limit, "limit", "n", 10, "Maximum passages (1-100)")
	cmd.Flags().BoolVar(&private, "include-private", false, "Also search folders whose AI access is off")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON with the full passages")
	return cmd
}

// searchScope returns the sources to search and their project's ID.
func searchScope(cmd *cobra.Command, rt *Runtime, project, sourceID string) (string, []*model.Source, error) {
	if sourceID != "" {
		src, err := getSource(rt, sourceID)
		if err != nil {
			return "", nil, err
		}
		return src.ProjectID, []*model.Source{src}, nil
	}
	pr, err := readProject(cmd, rt, project)
	if err != nil {
		return "", nil, err
	}
	sources, err := rt.Store.ListSources(pr.ID)
	if err == nil && pr.ID != "" && len(sources) == 0 {
		fmt.Fprintf(cmd.ErrOrStderr(), "Note: %s has no linked folders. Link one with: rnd source add <folder>\n", pr.Name)
	}
	return pr.ID, sources, err
}

// refreshForSearch updates the sources that may be searched and returns them,
// with the number left out because AI access is off. That number, unlike
// anything about matches, says nothing about the private text.
func refreshForSearch(ctx context.Context, cmd *cobra.Command, rt *Runtime, sources []*model.Source, private bool) ([]*model.Source, int, error) {
	var searched []*model.Source
	withheld, warned := 0, false
	for _, src := range sources {
		if !src.AIAccess {
			if !private {
				withheld++
				continue
			}
			if !warned {
				warnPrivate(cmd)
				warned = true
			}
		}
		report, err := source.Refresh(ctx, rt.Store, src, false)
		if err != nil {
			return nil, 0, fmt.Errorf("check %s for changes: %w", src.Title, err)
		}
		if report.Unavailable != "" {
			fmt.Fprintf(cmd.ErrOrStderr(), "Note: %s is unavailable (%s). Its text may be out of date.\n", src.Title, report.Unavailable)
		}
		searched = append(searched, src)
	}
	if withheld > 0 {
		fmt.Fprintf(cmd.ErrOrStderr(), "Note: %d linked folder(s) not searched because AI access is off. To search them yourself, add --include-private.\n", withheld)
	}
	return searched, withheld, nil
}
