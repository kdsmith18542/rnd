// Package cli implements the rnd command-line interface: research lookups,
// project library management, provider diagnostics, the MCP stdio server and
// the local GUI server.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/events"
	"github.com/kdsmith18542/rnd/internal/llm"
	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/research"
	"github.com/kdsmith18542/rnd/internal/store"
	"github.com/kdsmith18542/rnd/internal/version"
)

// Runtime bundles the shared services used by CLI commands.
type Runtime struct {
	Cfg      *config.Manager
	Store    *store.Store
	Research *research.Service
	Registry *llm.Registry
	Hub      *events.Hub
}

func BuildRuntime() (*Runtime, error) {
	cfg, err := config.LoadManager()
	if err != nil {
		return nil, err
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return nil, fmt.Errorf("open database %s: %w", cfg.DBPath(), err)
	}
	rs := research.New(cfg, st)
	return &Runtime{
		Cfg:      cfg,
		Store:    st,
		Research: rs,
		Registry: llm.NewRegistry(cfg),
		Hub:      events.NewHub(),
	}, nil
}

func (rt *Runtime) Close() {
	if rt != nil && rt.Store != nil {
		_ = rt.Store.Close()
	}
}

func withRuntime(fn func(rt *Runtime) error) error {
	rt, err := BuildRuntime()
	if err != nil {
		return err
	}
	defer rt.Close()
	return fn(rt)
}

// signalContext returns a context cancelled on SIGINT/SIGTERM.
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// validateSearchQuery rejects blank queries and queries with nothing an FTS
// index can match (punctuation only, single characters or stopwords) so CLI
// users get an explicit error instead of a misleading empty result.
func validateSearchQuery(query string) error {
	query = strings.TrimSpace(query)
	if query == "" {
		return errors.New("search query is required")
	}
	if !store.HasSearchTerms(query) {
		return fmt.Errorf("query %q has no searchable terms (use a word of 2+ letters/digits that is not a stopword)", query)
	}
	return nil
}

func splitCSV(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// lookupProject finds the selected project without registering anything; a
// folder that is not a project yet comes back with an empty ID.
func lookupProject(rt *Runtime, ref string) (*model.Project, error) {
	// Precedence: --project flag, RND_PROJECT env, configured default project,
	// then the current directory.
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = strings.TrimSpace(os.Getenv("RND_PROJECT"))
	}
	if ref == "" {
		if id := strings.TrimSpace(rt.Cfg.Get().DefaultProjectID); id != "" {
			if pr, err := rt.Store.GetProject(id); err == nil {
				return pr, nil
			}
		}
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		ref = wd
	}
	return rt.Store.LookupProject(ref)
}

// readProject is lookupProject for commands that only read: it says on stderr
// when the folder is not a project, so an empty result is not misleading.
func readProject(cmd *cobra.Command, rt *Runtime, ref string) (*model.Project, error) {
	pr, err := lookupProject(rt, ref)
	if err == nil && pr.ID == "" {
		fmt.Fprintf(cmd.ErrOrStderr(), "Note: %s is not an rnd project yet. It is added when you first save to it, or with: rnd project add <path>\n", pr.Path)
	}
	return pr, err
}

// resolveProject finds the selected project for commands that write,
// registering the folder if needed.
func resolveProject(rt *Runtime, ref string) (*model.Project, error) {
	pr, err := lookupProject(rt, ref)
	if err != nil {
		return nil, err
	}
	return rt.Store.RegisterProject(pr)
}

// NewRootCmd builds the rnd command tree.
func NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "rnd",
		Short:         "R&D workbench: scholarly research tools, library, MCP server and GUI",
		Long:          "rnd is an R&D workbench for research-driven software projects.\n\nIt queries Semantic Scholar, OpenAlex, arXiv, Crossref, PubMed/Europe PMC, DBLP and Hugging Face, keeps a persistent per-project\nresearch library with notes, exposes everything as a CLI and MCP server for\ncoding agents, and ships a local GUI where cloud models (OpenCode Go, OpenRouter,\nMiMo Token Plan) act as R&D analysts that write plans, design docs and papers.",
		Version:       version.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetVersionTemplate("rnd {{.Version}}\n")
	root.AddCommand(
		newVersionCmd(),
		newSearchCmd(),
		newPaperCmd(),
		newCitationsCmd(),
		newReferencesCmd(),
		newRecommendCmd(),
		newPDFCmd(),
		newMCPCmd(),
		newServeCmd(false),
		newServeCmd(true),
		newRunCmd(),
		newProjectCmd(),
		newLibraryCmd(),
		newDocumentCmd(),
		newSourceCmd(),
		newProvidersCmd(),
		newModelsCmd(),
		newUsageCmd(),
		newConfigCmd(),
		newDoctorCmd(),
		newBackupCmd(),
		newRestoreCmd(),
	)
	return root
}

// Execute runs the CLI and returns the process exit code.
func Execute() int {
	root := NewRootCmd()
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	return 0
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the rnd version",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Fprintf(cmd.OutOrStdout(), "rnd %s\n", version.Version)
		},
	}
}
