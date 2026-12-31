// Package server exposes rnd's local HTTP API, SSE event stream and embedded
// web UI. It binds to localhost and protects /api/* with a per-process token.
package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/kdsmith18542/rnd/internal/agent"
	"github.com/kdsmith18542/rnd/internal/config"
	"github.com/kdsmith18542/rnd/internal/events"
	"github.com/kdsmith18542/rnd/internal/llm"
	"github.com/kdsmith18542/rnd/internal/research"
	"github.com/kdsmith18542/rnd/internal/store"
	"github.com/kdsmith18542/rnd/internal/version"
	"github.com/kdsmith18542/rnd/internal/webui"
)

// App wires all services together for the GUI/API server.
type App struct {
	Cfg      *config.Manager
	Store    *store.Store
	Research *research.Service
	Registry *llm.Registry
	Hub      *events.Hub
	Runner   *agent.Runner

	Token  string
	NoAuth bool
	// AllowedHosts lists extra host names accepted in the Host header (IP
	// literals, localhost and this machine's own name are always accepted).
	AllowedHosts []string
}

func NewApp(cfg *config.Manager, st *store.Store, rs *research.Service, reg *llm.Registry, hub *events.Hub, runner *agent.Runner) *App {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return &App{
		Cfg: cfg, Store: st, Research: rs, Registry: reg, Hub: hub, Runner: runner,
		Token: hex.EncodeToString(b),
	}
}

// Handler returns the full HTTP handler (API + embedded UI).
func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	a.registerRoutes(mux)
	mux.HandleFunc("/", a.serveStatic)
	return a.middleware(mux)
}

func (a *App) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if !a.hostAllowed(r.Host) {
			writeErr(w, http.StatusForbidden, "forbidden: unrecognised Host header (use --allow-host to accept this name)")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
			if !originAllowed(r) {
				writeErr(w, http.StatusForbidden, "forbidden: cross-origin request")
				return
			}
			if !a.NoAuth && !a.authorized(r) {
				writeErr(w, http.StatusUnauthorized, "unauthorized: missing or invalid token")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func hostnameOnly(hostport string) string {
	h := hostport
	if name, _, err := net.SplitHostPort(hostport); err == nil {
		h = name
	}
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	return strings.ToLower(strings.TrimSuffix(h, "."))
}

// hostAllowed guards against DNS rebinding: a web page whose domain is
// re-pointed at 127.0.0.1 would otherwise be same-origin with this server and
// could read the API token out of the index page. Such requests always carry
// the attacker's domain name, so only known names and IP literals are served.
func (a *App) hostAllowed(hostport string) bool {
	h := hostnameOnly(hostport)
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return true
	}
	if own, err := os.Hostname(); err == nil && own != "" {
		own = strings.ToLower(own)
		if h == own || h == own+".local" {
			return true
		}
	}
	for _, extra := range a.AllowedHosts {
		if extra = strings.TrimSpace(extra); extra != "" && h == hostnameOnly(extra) {
			return true
		}
	}
	return false
}

// originAllowed rejects API calls made by other websites. This matters most
// with --no-auth, where no token stands between a web page and the API.
// Loopback origins stay allowed for the Vite dev server proxy.
func originAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	h := hostnameOnly(u.Host)
	if h == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(h)
	return err == nil && addr.IsLoopback()
}

func (a *App) authorized(r *http.Request) bool {
	got := ""
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		got = strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	}
	if got == "" {
		got = r.URL.Query().Get("token")
	}
	if got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(a.Token)) == 1
}

func (a *App) serveStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	clean := path.Clean("/" + r.URL.Path)
	name := strings.TrimPrefix(clean, "/")
	if name == "" || strings.HasSuffix(name, ".html") {
		a.serveIndex(w, r)
		return
	}
	if raw, ctype, ok := webui.Asset(name); ok {
		w.Header().Set("Content-Type", ctype)
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		_, _ = w.Write(raw)
		return
	}
	// SPA fallback for client-side routes (no file extension), 404 for missing assets.
	if strings.Contains(path.Base(name), ".") {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	a.serveIndex(w, r)
}

func (a *App) serveIndex(w http.ResponseWriter, r *http.Request) {
	raw, ok := webui.Index()
	if !ok {
		http.Error(w, "UI assets are not built. Run `make build` and rebuild rnd.", http.StatusInternalServerError)
		return
	}
	token := ""
	if !a.NoAuth {
		token = a.Token
	}
	tokenJSON, _ := json.Marshal(token)
	bootstrap := "window.__RND_TOKEN__=" + string(tokenJSON) + ";"
	nonceBytes := make([]byte, 16)
	_, _ = rand.Read(nonceBytes)
	nonce := base64.StdEncoding.EncodeToString(nonceBytes)
	html := strings.Replace(string(raw), "/*__RND_BOOTSTRAP__*/", bootstrap, 1)
	html = strings.ReplaceAll(html, "__RND_NONCE__", nonce)
	csp := "default-src 'self'; script-src 'self' 'nonce-" + nonce + "'; " +
		"style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; " +
		"connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
	w.Header().Set("Content-Security-Policy", csp)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(html))
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

func decodeBody(r *http.Request, dst any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return errors.New("empty request body")
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("invalid JSON body: %v", err)
	}
	return nil
}

func respondErr(w http.ResponseWriter, err error) {
	if err == nil {
		return
	}
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, research.ErrNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, research.ErrUnsupported):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		writeErr(w, http.StatusBadGateway, err.Error())
	}
}

func (a *App) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	ch, unsub := a.Hub.Subscribe()
	defer unsub()
	hello, _ := json.Marshal(map[string]any{"type": "hello", "time": time.Now(), "version": version.Version})
	_, _ = fmt.Fprintf(w, "data: %s\n\n", hello)
	fl.Flush()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-ch:
			if !ok {
				return
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return
			}
			fl.Flush()
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

// Listen binds the configured TCP address.
func Listen(host, port string) (net.Listener, error) {
	return net.Listen("tcp", net.JoinHostPort(host, port))
}

// Serve runs the HTTP server until ctx is cancelled or the listener fails.
func (a *App) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler:           a.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	err := srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// OpenBrowser opens a URL in the user's default browser (best effort).
func OpenBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// GitInfo describes a project's git working tree state (for the UI).
type GitInfo struct {
	IsGit     bool   `json:"is_git"`
	Branch    string `json:"branch,omitempty"`
	Status    string `json:"status,omitempty"`
	Diff      string `json:"diff,omitempty"`
	Untracked string `json:"untracked,omitempty"`
}

// inspectGit returns read-only git information about a directory.
func inspectGit(ctx context.Context, dir string) GitInfo {
	info := GitInfo{}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		// Could be a worktree or subdirectory inside a repo; try git rev-parse quickly.
		if out, err := runGit(ctx, dir, "rev-parse", "--is-inside-work-tree"); err != nil || strings.TrimSpace(out) != "true" {
			return info
		}
	}
	info.IsGit = true
	filterEnv, err := disableRepoFilters(ctx, dir)
	if err != nil {
		// Fail closed: status and diff could run a repository's filter commands.
		return info
	}
	runGit := func(ctx context.Context, dir string, args ...string) (string, error) {
		return runGitEnv(ctx, dir, filterEnv, args...)
	}
	if out, err := runGit(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		info.Branch = strings.TrimSpace(out)
	}
	if out, err := runGit(ctx, dir, "status", "--porcelain=v1", "-b", "--ignore-submodules=dirty"); err == nil {
		lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
		if len(lines) > 0 && strings.HasPrefix(lines[0], "## ") {
			lines = lines[1:]
		}
		status := strings.Join(lines, "\n")
		status = strings.TrimSpace(status)
		if status != "" {
			info.Status = research.TruncateText(status, 4000)
		}
	}
	if out, err := runGit(ctx, dir, "diff", "--no-color", "--no-ext-diff", "--no-textconv", "--submodule=short", "--ignore-submodules=dirty", "HEAD"); err == nil {
		info.Diff = research.TruncateText(out, 60000)
	} else if out, err := runGit(ctx, dir, "diff", "--no-color", "--no-ext-diff", "--no-textconv", "--submodule=short", "--ignore-submodules=dirty"); err == nil {
		info.Diff = research.TruncateText(out, 60000)
	}
	if out, err := runGit(ctx, dir, "ls-files", "--others", "--exclude-standard"); err == nil {
		info.Untracked = research.TruncateText(strings.TrimSpace(out), 4000)
	}
	return info
}

// disableRepoFilters returns environment overrides that turn off every filter
// driver (filter.<name>.clean/smudge/process) defined by the repository's own
// config. git runs those commands during status and diff. Drivers defined only
// in the user's global config, such as Git LFS, keep working.
func disableRepoFilters(ctx context.Context, dir string) ([]string, error) {
	out, err := runGit(ctx, dir, "config", "-z", "--includes", "--show-scope", "--name-only", "--get-regexp", `^filter\.`)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return nil, nil // no filters configured
		}
		return nil, err
	}
	// Append to any GIT_CONFIG_COUNT entries the user already exports.
	n, _ := strconv.Atoi(os.Getenv("GIT_CONFIG_COUNT"))
	var env []string
	set := func(key, value string) {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", n, key), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", n, value))
		n++
	}
	seen := map[string]bool{}
	fields := strings.Split(out, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		scope, key := fields[i], fields[i+1]
		dot := strings.LastIndex(key, ".")
		if (scope != "local" && scope != "worktree") || dot < 0 || seen[key[:dot]] {
			continue
		}
		driver := key[:dot]
		seen[driver] = true
		set(driver+".clean", "")
		set(driver+".smudge", "")
		set(driver+".process", "")
		set(driver+".required", "false")
	}
	return append(env, fmt.Sprintf("GIT_CONFIG_COUNT=%d", n)), nil
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	return runGitEnv(ctx, dir, nil, args...)
}

func runGitEnv(ctx context.Context, dir string, extraEnv []string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cleanDir := filepath.Clean(dir)
	if abs, err := filepath.Abs(cleanDir); err == nil {
		cleanDir = abs
	}
	// The project directory is a user-selected local path, not a command
	// argument: pass it via cmd.Dir and keep git arguments fixed. Disable
	// repository-controlled helpers (fsmonitor, external diff, textconv, pager,
	// prompts, lazy fetches from promisor remotes) so inspecting an untrusted
	// repository cannot execute commands. Content filters need extraEnv from
	// disableRepoFilters; submodules, which have their own config, are not entered.
	gitArgs := append([]string{"--no-pager", "-c", "core.fsmonitor=false"}, args...)
	cmd := exec.CommandContext(cctx, "git", gitArgs...)
	cmd.Dir = cleanDir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1")
	cmd.Env = append(cmd.Env, extraEnv...)
	out, err := cmd.Output()
	return string(out), err
}
