package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

const (
	DefaultOpenCodeBaseURL   = "https://opencode.ai/inference/go/v1"
	DefaultOpenRouterBaseURL = "https://openrouter.ai/api/v1"
	DefaultMimoBaseURL       = "https://token-plan-sgp.xiaomimimo.com/v1"
	DefaultMaxSteps          = 40
)

// Config is the on-disk configuration. The effective config additionally has
// environment overrides applied (see Manager).
type Config struct {
	S2APIKey          string              `json:"semantic_scholar_api_key,omitempty"`
	OpenAlexAPIKey    string              `json:"openalex_api_key,omitempty"`
	OpenAlexEmail     string              `json:"openalex_email,omitempty"`
	OpenCodeAPIKey    string              `json:"opencode_api_key,omitempty"`
	OpenRouterAPIKey  string              `json:"openrouter_api_key,omitempty"`
	MimoAPIKey        string              `json:"mimo_api_key,omitempty"`
	MimoBaseURL       string              `json:"mimo_base_url,omitempty"`
	MimoModels        []string            `json:"mimo_models,omitempty"`
	OpenCodeBaseURL   string              `json:"opencode_base_url,omitempty"`
	OpenRouterBaseURL string              `json:"openrouter_base_url,omitempty"`
	ExtraModels       map[string][]string `json:"extra_models,omitempty"`
	DefaultModel      string              `json:"default_model,omitempty"`
	DefaultProjectID  string              `json:"default_project_id,omitempty"`
	MaxSteps          int                 `json:"max_steps,omitempty"`
	MaxRunTokens      int                 `json:"max_run_tokens,omitempty"`
	MaxRunCost        float64             `json:"max_run_cost,omitempty"`
	FallbackModels    []string            `json:"fallback_models,omitempty"`
	EnableMock        bool                `json:"enable_mock,omitempty"`
	UseKeychain       bool                `json:"use_keychain,omitempty"`
}

func (c *Config) applyDefaults() {
	if c.MimoBaseURL == "" {
		c.MimoBaseURL = DefaultMimoBaseURL
	}
	if c.OpenCodeBaseURL == "" {
		c.OpenCodeBaseURL = DefaultOpenCodeBaseURL
	}
	if c.OpenRouterBaseURL == "" {
		c.OpenRouterBaseURL = DefaultOpenRouterBaseURL
	}
	if c.MaxSteps <= 0 {
		c.MaxSteps = DefaultMaxSteps
	}
}

func (c Config) clone() Config {
	out := c
	if c.MimoModels != nil {
		out.MimoModels = append([]string(nil), c.MimoModels...)
	}
	if c.ExtraModels != nil {
		out.ExtraModels = make(map[string][]string, len(c.ExtraModels))
		for k, v := range c.ExtraModels {
			out.ExtraModels[k] = append([]string(nil), v...)
		}
	}
	if c.FallbackModels != nil {
		out.FallbackModels = append([]string(nil), c.FallbackModels...)
	}
	return out
}

func applyEnv(c *Config) {
	set := func(dst *string, envs ...string) {
		for _, e := range envs {
			if v := strings.TrimSpace(os.Getenv(e)); v != "" {
				*dst = v
				return
			}
		}
	}
	set(&c.S2APIKey, "RND_S2_API_KEY", "SEMANTIC_SCHOLAR_API_KEY")
	set(&c.OpenAlexAPIKey, "RND_OPENALEX_API_KEY", "OPENALEX_API_KEY")
	set(&c.OpenAlexEmail, "RND_OPENALEX_EMAIL")
	set(&c.OpenCodeAPIKey, "OPENCODE_API_KEY")
	set(&c.OpenRouterAPIKey, "OPENROUTER_API_KEY")
	set(&c.MimoAPIKey, "MIMO_API_KEY")
	set(&c.MimoBaseURL, "RND_MIMO_BASE_URL")
	set(&c.OpenCodeBaseURL, "RND_OPENCODE_BASE_URL")
	set(&c.OpenRouterBaseURL, "RND_OPENROUTER_BASE_URL")
	set(&c.DefaultModel, "RND_DEFAULT_MODEL")
	if v := strings.TrimSpace(os.Getenv("RND_FALLBACK_MODELS")); v != "" {
		c.FallbackModels = splitList(v)
	}
	if v := strings.TrimSpace(os.Getenv("RND_MAX_RUN_TOKENS")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			c.MaxRunTokens = n
		}
	}
	if v := strings.TrimSpace(os.Getenv("RND_MAX_RUN_COST")); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 && !math.IsNaN(f) && !math.IsInf(f, 0) {
			c.MaxRunCost = f
		}
	}
	if v := strings.TrimSpace(os.Getenv("RND_ENABLE_MOCK")); v == "1" || strings.EqualFold(v, "true") {
		c.EnableMock = true
	}
}

// UserConfigDir returns the rnd config directory.
func UserConfigDir() string {
	if v := strings.TrimSpace(os.Getenv("RND_CONFIG_DIR")); v != "" {
		return v
	}
	if d, err := os.UserConfigDir(); err == nil && d != "" {
		return filepath.Join(d, "rnd")
	}
	return filepath.Join(homeDir(), ".config", "rnd")
}

// UserDataDir returns the rnd data directory (DB, PDFs, extracted text).
func UserDataDir() string {
	if v := strings.TrimSpace(os.Getenv("RND_DATA_DIR")); v != "" {
		return v
	}
	if runtime.GOOS == "windows" {
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return filepath.Join(d, "rnd")
		}
	}
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "rnd")
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(homeDir(), "Library", "Application Support", "rnd")
	}
	return filepath.Join(homeDir(), ".local", "share", "rnd")
}

func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	return "."
}

// Manager loads, saves and hands out snapshots of configuration.
// Environment overrides are never written back to the config file.
type Manager struct {
	mu       sync.RWMutex
	fileCfg  Config
	secrets  Config // provider keys loaded from the OS keychain
	eff      Config
	cfgPath  string
	dataDir  string
	dbPath   string
	keychain keychainStore
}

func LoadManager() (*Manager, error) {
	cfgDir := UserConfigDir()
	dataDir := UserDataDir()
	cfgPath := filepath.Join(cfgDir, "config.json")
	if v := strings.TrimSpace(os.Getenv("RND_CONFIG")); v != "" {
		cfgPath = v
	}
	dbPath := filepath.Join(dataDir, "rnd.db")
	if v := strings.TrimSpace(os.Getenv("RND_DB")); v != "" {
		dbPath = v
	}
	m := &Manager{cfgPath: cfgPath, dataDir: dataDir, dbPath: dbPath, keychain: newKeychainStore()}
	var err error
	if m.fileCfg, err = readFile(cfgPath); err != nil {
		return nil, err
	}
	if m.fileCfg.UseKeychain {
		if m.secrets, err = m.loadKeychainSecrets(); err != nil {
			return nil, err
		}
	}
	m.recompute()
	return m, nil
}

// readFile loads the config file; a missing one gives the defaults.
func readFile(path string) (Config, error) {
	var c Config
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return c, fmt.Errorf("read config %s: %w", path, err)
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &c); err != nil {
			return c, fmt.Errorf("parse config %s: %w", path, err)
		}
	}
	c.applyDefaults()
	return c, nil
}

func (m *Manager) recompute() {
	eff := m.fileCfg.clone()
	if eff.UseKeychain {
		// With keychain storage enabled, provider keys come from the OS
		// keychain, never from config.json.
		clearSecretFields(&eff)
		overlaySecretFields(&eff, &m.secrets)
	}
	applyEnv(&eff)
	eff.applyDefaults()
	m.eff = eff
}

// Get returns a snapshot of the effective configuration.
func (m *Manager) Get() Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.eff.clone()
}

// Update mutates the on-disk config via fn, saves it, and refreshes effective
// values. The file is read again first, because another rnd process may have
// changed it since; fn sees those changes.
func (m *Manager) Update(fn func(*Config) error) (Config, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	next, err := readFile(m.cfgPath)
	if err != nil {
		return Config{}, err
	}
	wasKeychain := next.UseKeychain
	var loaded Config
	if wasKeychain {
		if loaded, err = m.loadKeychainSecrets(); err != nil {
			return Config{}, err
		}
		// The callback sees the current provider keys, wherever they live.
		clearSecretFields(&next)
		overlaySecretFields(&next, &loaded)
	}
	if err := fn(&next); err != nil {
		return Config{}, err
	}
	next.applyDefaults()
	var newSecrets Config
	if next.UseKeychain {
		before := loaded
		if !wasKeychain {
			// Enabling keychain storage migrates keys from config.json.
			before = Config{}
		}
		if err := m.applyKeychainChanges(&before, &next); err != nil {
			return Config{}, err
		}
		newSecrets = next
		clearSecretFields(&next)
	}
	if err := writePrivateJSON(m.cfgPath, &next); err != nil {
		return Config{}, err
	}
	if wasKeychain && !next.UseKeychain {
		// Keys moved back into config.json; remove the keychain copies.
		for _, key := range secretKeyOrder {
			_ = m.keychain.Delete(key)
		}
	}
	m.fileCfg = next
	m.secrets = newSecrets
	m.recompute()
	return m.eff.clone(), nil
}

func writePrivateJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	// CreateTemp uses mode 0600 and a name of its own, so two rnd processes
	// saving at once do not write into the same file.
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

func (m *Manager) ConfigPath() string { return m.cfgPath }
func (m *Manager) DataDir() string    { return m.dataDir }
func (m *Manager) DBPath() string     { return m.dbPath }

// MaskSecret returns a display-safe hint for a secret.
func MaskSecret(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "••••"
	}
	return "••••" + s[len(s)-4:]
}

// ValidConfigKeys lists keys accepted by `rnd config set/get`.
var ValidConfigKeys = []string{
	"semantic_scholar_api_key",
	"openalex_api_key",
	"openalex_email",
	"opencode_api_key",
	"openrouter_api_key",
	"mimo_api_key",
	"mimo_base_url",
	"mimo_models",
	"opencode_base_url",
	"openrouter_base_url",
	"default_model",
	"default_project_id",
	"max_steps",
	"max_run_tokens",
	"max_run_cost",
	"fallback_models",
	"enable_mock",
	"use_keychain",
}

var secretKeys = map[string]bool{
	"semantic_scholar_api_key": true,
	"openalex_api_key":         true,
	"opencode_api_key":         true,
	"openrouter_api_key":       true,
	"mimo_api_key":             true,
}

// IsSecretKey reports whether a config key holds a secret.
func IsSecretKey(k string) bool { return secretKeys[k] }

// SetKey sets a single config value from its string form. It is used by the CLI.
func SetKey(c *Config, key, value string) error {
	key = strings.TrimSpace(key)
	value = strings.TrimSpace(value)
	switch key {
	case "semantic_scholar_api_key":
		c.S2APIKey = value
	case "openalex_api_key":
		c.OpenAlexAPIKey = value
	case "openalex_email":
		c.OpenAlexEmail = value
	case "opencode_api_key":
		c.OpenCodeAPIKey = value
	case "openrouter_api_key":
		c.OpenRouterAPIKey = value
	case "mimo_api_key":
		c.MimoAPIKey = value
	case "mimo_base_url":
		c.MimoBaseURL = value
	case "opencode_base_url":
		c.OpenCodeBaseURL = value
	case "openrouter_base_url":
		c.OpenRouterBaseURL = value
	case "mimo_models":
		c.MimoModels = splitList(value)
	case "default_model":
		c.DefaultModel = value
	case "default_project_id":
		c.DefaultProjectID = value
	case "max_steps":
		var n int
		if _, err := fmt.Sscanf(value, "%d", &n); err != nil || n <= 0 {
			return fmt.Errorf("max_steps must be a positive integer")
		}
		c.MaxSteps = n
	case "max_run_tokens":
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 {
			return fmt.Errorf("max_run_tokens must be a non-negative integer (0 = unlimited)")
		}
		c.MaxRunTokens = n
	case "max_run_cost":
		f, err := strconv.ParseFloat(value, 64)
		if err != nil || f < 0 || math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("max_run_cost must be a non-negative number of USD (0 = unlimited)")
		}
		c.MaxRunCost = f
	case "fallback_models":
		var list []string
		for _, ref := range splitList(value) {
			if !strings.Contains(ref, "/") || strings.ContainsAny(ref, " \t\r\n") {
				return fmt.Errorf("invalid model %q in fallback_models: use provider/model", ref)
			}
			list = append(list, ref)
		}
		c.FallbackModels = list
	case "enable_mock":
		c.EnableMock = value == "1" || strings.EqualFold(value, "true") || strings.EqualFold(value, "yes")
	case "use_keychain":
		switch strings.ToLower(value) {
		case "1", "true", "yes", "on":
			c.UseKeychain = true
		case "0", "false", "no", "off":
			c.UseKeychain = false
		default:
			return fmt.Errorf("use_keychain must be true or false")
		}
	default:
		return fmt.Errorf("unknown config key %q (valid: %s)", key, strings.Join(ValidConfigKeys, ", "))
	}
	return nil
}

// GetKey returns a config value in string form (file config, secrets masked unless reveal).
func GetKey(c *Config, key string, reveal bool) (string, error) {
	var v string
	switch key {
	case "semantic_scholar_api_key":
		v = c.S2APIKey
	case "openalex_api_key":
		v = c.OpenAlexAPIKey
	case "openalex_email":
		v = c.OpenAlexEmail
	case "opencode_api_key":
		v = c.OpenCodeAPIKey
	case "openrouter_api_key":
		v = c.OpenRouterAPIKey
	case "mimo_api_key":
		v = c.MimoAPIKey
	case "mimo_base_url":
		v = c.MimoBaseURL
	case "opencode_base_url":
		v = c.OpenCodeBaseURL
	case "openrouter_base_url":
		v = c.OpenRouterBaseURL
	case "mimo_models":
		v = strings.Join(c.MimoModels, ",")
	case "default_model":
		v = c.DefaultModel
	case "default_project_id":
		v = c.DefaultProjectID
	case "max_steps":
		v = fmt.Sprintf("%d", c.MaxSteps)
	case "max_run_tokens":
		v = fmt.Sprintf("%d", c.MaxRunTokens)
	case "max_run_cost":
		v = strconv.FormatFloat(c.MaxRunCost, 'f', -1, 64)
	case "fallback_models":
		v = strings.Join(c.FallbackModels, ",")
	case "enable_mock":
		v = fmt.Sprintf("%t", c.EnableMock)
	case "use_keychain":
		v = fmt.Sprintf("%t", c.UseKeychain)
	default:
		return "", fmt.Errorf("unknown config key %q (valid: %s)", key, strings.Join(ValidConfigKeys, ", "))
	}
	if IsSecretKey(key) && !reveal {
		return MaskSecret(v), nil
	}
	return v, nil
}

func splitList(s string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' }) {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}
