package cli

import (
	"context"
	"errors"
	"os"

	"github.com/spf13/cobra"

	"github.com/kdsmith18542/rnd/internal/mcp"
)

func newMCPCmd() *cobra.Command {
	var projectRef string
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Run a stdio MCP server exposing research + library tools to agent harnesses",
		Long: `Run an MCP (Model Context Protocol) server over stdio.

Coding agent harnesses (OpenCode, Claude Code, Codex, Goose, Cline, …) can call
rnd's research tools directly: search_papers, get_paper, get_citations,
get_references, get_recommendations, get_fulltext, save_to_library,
list_library, search_library, add_library_note, list_documents,
search_documents, get_document.

Only JSON-RPC messages are written to stdout. Register it with your harness, e.g.:

  opencode mcp add rnd -- rnd mcp

or point the harness at "rnd mcp" in its MCP config. The default project for
library tools is --project, else RND_PROJECT, the configured default project,
or the directory the server is started in.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := BuildRuntime()
			if err != nil {
				return err
			}
			defer rt.Close()

			pr, err := resolveProject(rt, projectRef)
			if err != nil {
				return err
			}
			srv := mcp.New(rt.Store, rt.Research, pr)
			ctx, stop := signalContext()
			defer stop()
			if err := srv.Serve(ctx, os.Stdin, os.Stdout); err != nil && !errors.Is(err, context.Canceled) {
				return err
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&projectRef, "project", "", "Default project ID or path for library/document tools (default: RND_PROJECT, configured default, or current directory)")
	return cmd
}
