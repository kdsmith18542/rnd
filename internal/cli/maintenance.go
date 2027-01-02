package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/store"
	"github.com/kdsmith18542/rnd/internal/version"
)

type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok, warn, fail
	Detail string `json:"detail"`
}

func newDoctorCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check configuration, database, providers and external tools",
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := BuildRuntime()
			if err != nil {
				return err
			}
			defer rt.Close()
			checks := runDoctor(rt)
			failed := false
			for _, c := range checks {
				if c.Status == "fail" {
					failed = true
				}
			}
			if asJSON {
				if err := printJSON(cmd.OutOrStdout(), map[string]any{
					"version": version.Version,
					"checks":  checks,
				}); err != nil {
					return err
				}
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "rnd %s\n\n", version.Version)
				tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
				fmt.Fprintln(tw, "STATUS\tCHECK\tDETAIL")
				for _, c := range checks {
					fmt.Fprintf(tw, "%s\t%s\t%s\n", strings.ToUpper(c.Status), c.Name, c.Detail)
				}
				_ = tw.Flush()
			}
			if failed {
				return errors.New("doctor found problems that need attention")
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Output JSON")
	return cmd
}

func runDoctor(rt *Runtime) []doctorCheck {
	var checks []doctorCheck
	add := func(name, status, detail string) {
		checks = append(checks, doctorCheck{Name: name, Status: status, Detail: detail})
	}

	// Config file and permissions.
	cfgPath := rt.Cfg.ConfigPath()
	if st, err := os.Stat(cfgPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			add("config", "ok", fmt.Sprintf("no config file yet (defaults/env in use; will create %s)", cfgPath))
		} else {
			add("config", "fail", fmt.Sprintf("cannot read %s: %v", cfgPath, err))
		}
	} else if st.Mode().Perm()&0o077 != 0 {
		add("config", "warn", fmt.Sprintf("%s has mode %04o; restrict it with `chmod 600 %s`", cfgPath, st.Mode().Perm(), cfgPath))
	} else {
		add("config", "ok", fmt.Sprintf("%s (mode %04o)", cfgPath, st.Mode().Perm()))
	}

	// Data directory writability.
	dataDir := rt.Cfg.DataDir()
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		add("data directory", "fail", fmt.Sprintf("cannot create %s: %v", dataDir, err))
	} else if f, err := os.CreateTemp(dataDir, ".doctor-*"); err != nil {
		add("data directory", "fail", fmt.Sprintf("%s is not writable: %v", dataDir, err))
	} else {
		name := f.Name()
		f.Close()
		_ = os.Remove(name)
		add("data directory", "ok", fmt.Sprintf("%s is writable", dataDir))
	}

	// Database (already opened and migrated by BuildRuntime).
	dbPath := rt.Cfg.DBPath()
	if st, err := os.Stat(dbPath); err != nil {
		add("database", "fail", fmt.Sprintf("cannot stat %s: %v", dbPath, err))
	} else {
		add("database", "ok", fmt.Sprintf("%s (%d bytes)", dbPath, st.Size()))
	}

	// Providers.
	statuses := rt.Registry.Statuses()
	var ready, missing []string
	for _, p := range statuses {
		if p.Configured {
			ready = append(ready, p.ID)
		} else {
			missing = append(missing, p.ID)
		}
	}
	if len(ready) > 0 {
		add("providers", "ok", "configured: "+strings.Join(ready, ", "))
	} else {
		add("providers", "warn", "none configured; set an API key with `rnd config set` or enable the offline mock provider (RND_ENABLE_MOCK=1)")
	}
	if rt.Cfg.Get().EnableMock {
		add("mock provider", "ok", "offline mock provider enabled (mock/echo, mock/analyst)")
	}
	if rt.Cfg.Get().UseKeychain {
		if err := config.KeychainAvailable(); err != nil {
			add("keychain", "fail", "use_keychain is enabled but "+err.Error())
		} else {
			add("keychain", "ok", "use_keychain is enabled: provider API keys are stored in the OS keychain")
		}
	}

	// External tools.
	checkTool := func(name, role, fix string, required bool) {
		if _, err := exec.LookPath(name); err != nil {
			status := "warn"
			if required {
				status = "fail"
			}
			add("tool: "+name, status, "not found — "+fix)
			return
		}
		add("tool: "+name, "ok", role)
	}
	checkTool("pdftotext", "PDF full-text extraction uses pdftotext (a built-in reader is the fallback)", "optional; the built-in PDF reader is used, and poppler-utils (e.g. `sudo apt install poppler-utils`) gives better layout and complex-PDF support", false)
	checkTool("rg", "faster project search available", "optional; install ripgrep for faster project search (built-in fallback is used)", false)
	checkTool("git", "repository metadata available", "optional; install git to record repository remotes", false)
	opener := "xdg-open"
	switch runtime.GOOS {
	case "darwin":
		opener = "open"
	case "windows":
		opener = "rundll32"
	}
	checkTool(opener, "opening the GUI in a browser is supported", "optional; pass `--no-open` to `rnd gui` and open the URL manually", false)
	return checks
}

func newBackupCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "backup [file]",
		Short: "Save a consistent single-file snapshot of the rnd database",
		Long: "Write a consistent snapshot of the SQLite database (projects, library, notes,\n" +
			"sessions, messages and documents) to a single file. The default file name is\n" +
			"rnd-backup-YYYYMMDD-HHMMSS.db in the current directory.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withRuntime(func(rt *Runtime) error {
				dest := ""
				if len(args) == 1 {
					dest = args[0]
				} else {
					dest = fmt.Sprintf("rnd-backup-%s.db", time.Now().Format("20060102-150405"))
				}
				abs, err := filepath.Abs(dest)
				if err != nil {
					return err
				}
				if err := rt.Store.BackupTo(abs); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Backed up %s to %s\n", rt.Cfg.DBPath(), abs)
				return nil
			})
		},
	}
}

func newRestoreCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "restore <file>",
		Short: "Replace the rnd database with a backup (keeps a safety copy of the current one)",
		Long:  "Validate a backup produced by `rnd backup` and restore it as the active rnd\ndatabase. Any existing database is snapshotted to a *.before-restore-* file first.\nStop other rnd processes before restoring.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			src, err := filepath.Abs(args[0])
			if err != nil {
				return err
			}
			if err := store.ValidateDatabase(src); err != nil {
				return fmt.Errorf("invalid backup: %w", err)
			}
			if st, err := os.Stat(src + "-wal"); err == nil && st.Size() > 0 {
				return fmt.Errorf("backup has an associated -wal file; create a single-file snapshot with `rnd backup` first")
			}
			cfg, err := config.LoadManager()
			if err != nil {
				return err
			}
			target := cfg.DBPath()
			if srcInfo, err := os.Stat(src); err == nil {
				if targetInfo, err := os.Stat(target); err == nil && os.SameFile(srcInfo, targetInfo) {
					return errors.New("backup file is already the active database")
				}
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return err
			}

			safety := ""
			if _, err := os.Stat(target); err == nil {
				safety = target + ".before-restore-" + time.Now().Format("20060102-150405")
				cur, err := store.Open(target)
				if err != nil {
					return fmt.Errorf("open current database for safety copy: %w", err)
				}
				backupErr := cur.BackupTo(safety)
				cur.Close()
				if backupErr != nil {
					return fmt.Errorf("save safety copy of current database: %w", backupErr)
				}
			}

			tmp, err := os.CreateTemp(filepath.Dir(target), ".rnd-restore-*")
			if err != nil {
				return err
			}
			tmpPath := tmp.Name()
			cleanup := func() { _ = os.Remove(tmpPath) }
			in, err := os.Open(src)
			if err != nil {
				tmp.Close()
				cleanup()
				return err
			}
			_, copyErr := io.Copy(tmp, in)
			in.Close()
			if copyErr == nil {
				copyErr = tmp.Sync()
			}
			closeErr := tmp.Close()
			if copyErr == nil {
				copyErr = closeErr
			}
			if copyErr != nil {
				cleanup()
				return copyErr
			}
			if err := os.Chmod(tmpPath, 0o600); err != nil {
				cleanup()
				return err
			}
			_ = os.Remove(target + "-wal")
			_ = os.Remove(target + "-shm")
			if err := os.Rename(tmpPath, target); err != nil {
				cleanup()
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Restored %s from %s\n", target, src)
			if safety != "" {
				fmt.Fprintf(cmd.OutOrStdout(), "Previous database saved to %s\n", safety)
			}
			return nil
		},
	}
}
