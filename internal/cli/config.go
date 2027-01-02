package cli

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/model"
)

func fmtContext(n int) string {
	if n <= 0 {
		return "—"
	}
	if n >= 1_000_000 {
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	}
	if n >= 1000 {
		return fmt.Sprintf("%dK", n/1000)
	}
	return fmt.Sprintf("%d", n)
}

func fmtPrice(v float64) string {
	if v <= 0 {
		return "—"
	}
	if v < 0.01 {
		return fmt.Sprintf("$%.4f", v)
	}
	return fmt.Sprintf("$%.2f", v)
}

func writeModelTable(w *tabwriter.Writer, models []model.ModelInfo, withProvider bool) {
	if withProvider {
		fmt.Fprintln(w, "PROVIDER\tMODEL ID\tCONTEXT\tIN $/M\tOUT $/M\tNAME")
		for _, m := range models {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", m.Provider, m.ID, fmtContext(m.ContextLength), fmtPrice(m.InputPrice), fmtPrice(m.OutputPrice), m.Name)
		}
		return
	}
	fmt.Fprintln(w, "MODEL ID\tCONTEXT\tIN $/M\tOUT $/M\tNAME")
	for _, m := range models {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", m.ID, fmtContext(m.ContextLength), fmtPrice(m.InputPrice), fmtPrice(m.OutputPrice), m.Name)
	}
}

func newProvidersCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "providers",
		Short: "Show configured cloud providers (OpenCode Go, OpenRouter, MiMo Token Plan)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				statuses := rt.Registry.Statuses()
				if asJSON {
					return printJSON(cmd.OutOrStdout(), map[string]any{"providers": statuses})
				}
				tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
				fmt.Fprintln(tw, "PROVIDER\tNAME\tSTATUS\tBASE URL")
				for _, p := range statuses {
					status := "missing key"
					if p.Configured {
						status = "ready"
					}
					base := p.BaseURL
					if base == "" {
						base = "(offline)"
					}
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", p.ID, p.Name, status, base)
				}
				_ = tw.Flush()
				fmt.Fprintln(cmd.OutOrStdout())
				for _, p := range statuses {
					if p.Note != "" {
						fmt.Fprintf(cmd.OutOrStdout(), "- %s: %s\n", p.ID, p.Note)
					}
				}
				fmt.Fprintln(cmd.OutOrStdout(), "\nSet keys with `rnd config set <key> <value>` (opencode_api_key, openrouter_api_key, mimo_api_key) or in the GUI Settings.")
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	return cmd
}

func newModelsCmd() *cobra.Command {
	var provider string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "models",
		Short: "List models available from configured providers",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
				defer cancel()
				out := cmd.OutOrStdout()
				if provider != "" {
					p := rt.Registry.Get(provider)
					if p == nil {
						return fmt.Errorf("unknown provider %q (valid: opencode-go, openrouter, mimo, mock)", provider)
					}
					models, err := p.Models(ctx)
					if err != nil {
						return err
					}
					if asJSON {
						return printJSON(out, map[string]any{"models": models})
					}
					tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
					writeModelTable(tw, models, false)
					_ = tw.Flush()
					return nil
				}
				models, errs, _ := rt.Registry.AllModels(ctx)
				if asJSON {
					return printJSON(out, map[string]any{"models": models, "errors": errs})
				}
				if len(models) == 0 {
					return fmt.Errorf("no providers configured: set OPENCODE_API_KEY, OPENROUTER_API_KEY or MIMO_API_KEY (see `rnd providers`)")
				}
				tw := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
				writeModelTable(tw, models, true)
				_ = tw.Flush()
				for pid, e := range errs {
					fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s: %s\n", pid, e)
				}
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&provider, "provider", "", "Only list models for one provider (opencode-go, openrouter, mimo, mock)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	return cmd
}

func newUsageCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "usage",
		Short: "Show provider quota / usage meters (OpenCode Go limits, OpenRouter credits)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				usages := rt.Registry.Usage(ctx)
				out := cmd.OutOrStdout()
				if asJSON {
					return printJSON(out, map[string]any{"providers": usages})
				}
				if len(usages) == 0 {
					fmt.Fprintln(out, "No providers configured.")
					return nil
				}
				for _, u := range usages {
					fmt.Fprintf(out, "%s (%s)\n", u.Name, u.Provider)
					if u.Error != "" {
						fmt.Fprintf(out, "  error: %s\n", u.Error)
					}
					for _, m := range u.Meters {
						switch m.Kind {
						case "percent":
							line := fmt.Sprintf("  %s: %.0f%%", m.Label, m.Percent)
							if m.Status != "" {
								line += " (" + m.Status + ")"
							}
							if m.ResetsAt != "" {
								line += " — resets " + m.ResetsAt
							}
							fmt.Fprintln(out, line)
						case "credits":
							fmt.Fprintf(out, "  %s: $%.2f / $%.2f", m.Label, m.Used, m.Limit)
							if m.Detail != "" {
								fmt.Fprintf(out, " — %s", m.Detail)
							}
							fmt.Fprintln(out)
						default:
							fmt.Fprintf(out, "  %s: %s\n", m.Label, m.Detail)
						}
					}
					if u.Note != "" {
						fmt.Fprintf(out, "  note: %s\n", u.Note)
					}
				}
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	return cmd
}

func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Inspect and edit rnd configuration",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "path",
		Short: "Print config file, data directory and database paths",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				out := cmd.OutOrStdout()
				fmt.Fprintf(out, "config file: %s\n", rt.Cfg.ConfigPath())
				fmt.Fprintf(out, "data dir:    %s\n", rt.Cfg.DataDir())
				fmt.Fprintf(out, "database:    %s\n", rt.Cfg.DBPath())
				return nil
			})
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "show",
		Short: "Show effective configuration (secrets masked, environment overrides included)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				c := rt.Cfg.Get()
				out := cmd.OutOrStdout()
				for _, key := range config.ValidConfigKeys {
					v, err := config.GetKey(&c, key, false)
					if err != nil {
						continue
					}
					if strings.TrimSpace(v) == "" {
						v = "(not set)"
					}
					fmt.Fprintf(out, "%-26s = %s\n", key, v)
				}
				fmt.Fprintf(out, "\nconfig file: %s\n", rt.Cfg.ConfigPath())
				fmt.Fprintf(out, "data dir:    %s\n", rt.Cfg.DataDir())
				return nil
			})
		},
	})
	var reveal bool
	getCmd := &cobra.Command{
		Use:   "get <key>",
		Short: "Get one configuration value (secrets masked unless --reveal)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				c := rt.Cfg.Get()
				v, err := config.GetKey(&c, args[0], reveal)
				if err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), v)
				return nil
			})
		},
	}
	getCmd.Flags().BoolVar(&reveal, "reveal", false, "Show secrets unmasked")
	cmd.AddCommand(getCmd)
	cmd.AddCommand(&cobra.Command{
		Use:   "set <key> <value>",
		Short: "Set a configuration value (mode 0600 config file, or OS keychain for provider keys when use_keychain=true)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				key, value := args[0], args[1]
				eff, err := rt.Cfg.Update(func(c *config.Config) error {
					return config.SetKey(c, key, value)
				})
				if err != nil {
					return err
				}
				shown, _ := config.GetKey(&eff, key, false)
				fmt.Fprintf(cmd.OutOrStdout(), "%s = %s\n", key, shown)
				return nil
			})
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use:   "clear-cache",
		Short: "Clear the research response cache in SQLite",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				if err := rt.Store.CacheClear(); err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), "Research cache cleared.")
				return nil
			})
		},
	})
	return cmd
}
