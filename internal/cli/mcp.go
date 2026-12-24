package cli

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/keith/rnd/internal/mcp"
	"github.com/keith/rnd/internal/model"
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
library tools is the directory the server is started in (override with --project).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := BuildRuntime()
			if err != nil {
				return err
			}
			defer rt.Close()

			var pr *model.Project
			ref := projectRef
			if ref == "" {
				if wd, werr := os.Getwd(); werr == nil {
					ref = wd
				}
			}
			if ref != "" {
				if p, perr := resolveProject(rt, ref); perr == nil {
					pr = p
				}
			}
			srv := mcp.New(rt.Store, rt.Research, pr)
			ctx, stop := signalContext()
			defer stop()
			return srv.Serve(ctx, os.Stdin, os.Stdout)
		},
	}
	cmd.Flags().StringVar(&projectRef, "project", "", "Default project ID or path for library/document tools (default: current directory)")
	return cmd
}
