package cli

import (
	"fmt"
	"net"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/kdsmith18542/rnd/internal/agent"
	"github.com/kdsmith18542/rnd/internal/server"
	"github.com/kdsmith18542/rnd/internal/version"
)

func newServeCmd(gui bool) *cobra.Command {
	var host string
	var port int
	var noAuth, noOpen bool
	var allowHosts []string
	use, short := "serve", "Start the local API + web UI server (no browser)"
	if gui {
		use, short = "gui", "Start the local R&D workbench and open it in your browser"
	}
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := BuildRuntime()
			if err != nil {
				return err
			}
			defer rt.Close()

			runner := agent.NewRunner(rt.Store, rt.Research, rt.Registry, rt.Cfg, rt.Hub)
			app := server.NewApp(rt.Cfg, rt.Store, rt.Research, rt.Registry, rt.Hub, runner)
			app.NoAuth = noAuth
			app.AllowedHosts = append([]string{host}, allowHosts...)

			ln, err := server.Listen(host, strconv.Itoa(port))
			if err != nil && !cmd.Flags().Changed("port") && port != 0 {
				// The default port is busy: fall back to a free one.
				ln, err = server.Listen(host, "0")
			}
			if err != nil {
				return err
			}
			defer ln.Close()

			displayHost := host
			if displayHost == "" || displayHost == "0.0.0.0" || displayHost == "::" {
				displayHost = "127.0.0.1"
			}
			_, actualPort, _ := net.SplitHostPort(ln.Addr().String())
			url := "http://" + net.JoinHostPort(displayHost, actualPort)

			errOut := cmd.ErrOrStderr()
			fmt.Fprintf(errOut, "rnd %s — R&D workbench\n", version.Version)
			fmt.Fprintf(errOut, "listening on %s\n", url)
			if noAuth {
				fmt.Fprintln(errOut, "auth: DISABLED (--no-auth). Only use this on a trusted local machine.")
			} else {
				fmt.Fprintln(errOut, "auth: enabled (a per-run local token is injected into the UI page; API calls need it)")
			}
			fmt.Fprintln(errOut, "press Ctrl+C to stop")

			if gui && !noOpen {
				if oerr := server.OpenBrowser(url); oerr != nil {
					fmt.Fprintf(errOut, "could not open a browser automatically (%v); open %s manually\n", oerr, url)
				}
			}

			ctx, stop := signalContext()
			defer stop()
			return app.Serve(ctx, ln)
		},
	}
	cmd.Flags().StringVar(&host, "host", "127.0.0.1", "Interface to bind (keep 127.0.0.1 for local-only access)")
	cmd.Flags().StringSliceVar(&allowHosts, "allow-host", nil, "Extra host name accepted in the Host header, e.g. behind a reverse proxy (repeatable)")
	cmd.Flags().IntVar(&port, "port", 8765, "Port to listen on (0 = random free port)")
	if gui {
		cmd.Flags().BoolVar(&noOpen, "no-open", false, "Do not open the browser automatically")
	}
	cmd.Flags().BoolVar(&noAuth, "no-auth", false, "Disable API token auth (local development only)")
	return cmd
}
