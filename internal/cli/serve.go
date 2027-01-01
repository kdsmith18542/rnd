package cli

import (
	"fmt"
	"io"
	"net"
	"strconv"
	"time"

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

			errOut := cmd.ErrOrStderr()
			url := announce(errOut, app, host, ln.Addr())
			if gui && !noOpen {
				if !noAuth {
					// Other users of this computer can see the browser's command
					// line, so this link is separate from the printed one and short-lived.
					url = app.AccessLink(url, 2*time.Minute, nil)
				}
				if oerr := server.OpenBrowser(url); oerr != nil {
					fmt.Fprintf(errOut, "could not open a browser automatically (%v); use the address above\n", oerr)
				}
			}

			ctx, stop := signalContext()
			defer stop()
			return app.Serve(ctx, ln)
		},
	}
	cmd.Flags().StringVar(&host, "host", "127.0.0.1", "Interface to bind (any other value lets devices on your network reach rnd)")
	cmd.Flags().StringSliceVar(&allowHosts, "allow-host", nil, "Extra host name accepted in the Host header, e.g. behind a reverse proxy (repeatable)")
	cmd.Flags().IntVar(&port, "port", 8765, "Port to listen on (0 = random free port)")
	if gui {
		cmd.Flags().BoolVar(&noOpen, "no-open", false, "Do not open the browser automatically")
	}
	cmd.Flags().BoolVar(&noAuth, "no-auth", false, "Disable API token auth (local development only)")
	return cmd
}

// announce prints where the server listens and how to open it, and returns its
// base URL for this computer.
func announce(w io.Writer, app *server.App, host string, addr net.Addr) string {
	ip, port := net.IPv4zero, ""
	if tcp, ok := addr.(*net.TCPAddr); ok {
		ip, port = tcp.IP, strconv.Itoa(tcp.Port)
	}
	all := ip.IsUnspecified()
	if all || host == "" {
		host = "127.0.0.1"
	}
	base := "http://" + net.JoinHostPort(host, port)

	fmt.Fprintf(w, "rnd %s — R&D workbench\n", version.Version)
	if all {
		fmt.Fprintf(w, "listening on port %s of every network interface (%s on this computer)\n", port, base)
	} else {
		fmt.Fprintf(w, "listening on %s\n", base)
	}
	if !ip.IsLoopback() {
		fmt.Fprintln(w, "WARNING: other devices on your network can reach this server, and traffic to it is not encrypted.")
		if app.NoAuth {
			fmt.Fprintln(w, "WARNING: with --no-auth, each of them can read your research and use your provider keys.")
		} else if all {
			fmt.Fprintln(w, "To open a link on another device, replace 127.0.0.1 with this computer's address.")
		}
	}
	if app.NoAuth {
		fmt.Fprintln(w, "auth: DISABLED (--no-auth). Only use this on a trusted local machine.")
	} else {
		var printLink func()
		printLink = func() {
			fmt.Fprintf(w, "open %s\n", app.AccessLink(base, 0, printLink))
		}
		fmt.Fprintln(w, "auth: enabled. Each link signs in one browser; a new one is printed after it is used.")
		printLink()
	}
	fmt.Fprintln(w, "press Ctrl+C to stop")
	return base
}
