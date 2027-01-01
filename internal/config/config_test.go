package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"RND_CONFIG", "RND_DB", "RND_CONFIG_DIR", "RND_DATA_DIR",
		"RND_S2_API_KEY", "SEMANTIC_SCHOLAR_API_KEY",
		"RND_OPENALEX_API_KEY", "OPENALEX_API_KEY", "RND_OPENALEX_EMAIL",
		"OPENCODE_API_KEY", "OPENROUTER_API_KEY", "MIMO_API_KEY",
		"RND_MIMO_BASE_URL", "RND_OPENCODE_BASE_URL", "RND_OPENROUTER_BASE_URL",
		"RND_DEFAULT_MODEL", "RND_ENABLE_MOCK",
	} {
		t.Setenv(k, "")
	}
}

func setTempDirs(t *testing.T) (cfgDir, dataDir string) {
	t.Helper()
	clearConfigEnv(t)
	root := t.TempDir()
	cfgDir = filepath.Join(root, "config")
	dataDir = filepath.Join(root, "data")
	t.Setenv("RND_CONFIG_DIR", cfgDir)
	t.Setenv("RND_DATA_DIR", dataDir)
	return cfgDir, dataDir
}

func TestUserDirPrecedence(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("RND_CONFIG_DIR", "/custom/config")
	t.Setenv("RND_DATA_DIR", "/custom/data")
	if got := UserConfigDir(); got != "/custom/config" {
		t.Fatalf("UserConfigDir override = %q", got)
	}
	if got := UserDataDir(); got != "/custom/data" {
		t.Fatalf("UserDataDir override = %q", got)
	}

	t.Setenv("RND_CONFIG_DIR", "")
	t.Setenv("RND_DATA_DIR", "")
	root := t.TempDir()
	xdgCfg := filepath.Join(root, "xdg-config")
	xdgData := filepath.Join(root, "xdg-data")
	t.Setenv("XDG_CONFIG_HOME", xdgCfg)
	t.Setenv("XDG_DATA_HOME", xdgData)
	// os.UserConfigDir ignores XDG_CONFIG_HOME on macOS and uses the platform path.
	if runtime.GOOS != "darwin" {
		if got, want := UserConfigDir(), filepath.Join(xdgCfg, "rnd"); got != want {
			t.Fatalf("UserConfigDir XDG = %q, want %q", got, want)
		}
	}
	if got, want := UserDataDir(), filepath.Join(xdgData, "rnd"); got != want {
		t.Fatalf("UserDataDir XDG = %q, want %q", got, want)
	}
}

func TestLoadManagerEnvOverridesAndPermissions(t *testing.T) {
	cfgDir, dataDir := setTempDirs(t)
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "config.json")
	in := `{"openrouter_api_key":"file-key","max_steps":12}`
	if err := os.WriteFile(cfgPath, []byte(in), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENROUTER_API_KEY", "env-key")
	t.Setenv("RND_ENABLE_MOCK", "true")
	t.Setenv("RND_DEFAULT_MODEL", "openrouter/env-model")

	m, err := LoadManager()
	if err != nil {
		t.Fatalf("LoadManager: %v", err)
	}
	if m.ConfigPath() != cfgPath {
		t.Errorf("ConfigPath = %q, want %q", m.ConfigPath(), cfgPath)
	}
	if want := filepath.Join(dataDir, "rnd.db"); m.DBPath() != want {
		t.Errorf("DBPath = %q, want %q", m.DBPath(), want)
	}
	got := m.Get()
	if got.OpenRouterAPIKey != "env-key" {
		t.Errorf("env override not applied: %q", got.OpenRouterAPIKey)
	}
	if got.DefaultModel != "openrouter/env-model" {
		t.Errorf("RND_DEFAULT_MODEL = %q", got.DefaultModel)
	}
	if !got.EnableMock {
		t.Error("RND_ENABLE_MOCK=true should enable the mock provider")
	}
	if got.MaxSteps != 12 || got.MimoBaseURL != DefaultMimoBaseURL || got.OpenCodeBaseURL != DefaultOpenCodeBaseURL || got.OpenRouterBaseURL != DefaultOpenRouterBaseURL {
		t.Errorf("defaults/file values not applied: %+v", got)
	}
	// Get returns a copy: mutating it must not affect the manager.
	got.MimoModels = append(got.MimoModels, "mutated")
	if again := m.Get(); len(again.MimoModels) != 0 {
		t.Errorf("Get did not return an isolated copy: %v", again.MimoModels)
	}

	// Update writes the file config without environment overrides.
	updated, err := m.Update(func(c *Config) error {
		c.DefaultModel = "openrouter/file-model"
		return nil
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.DefaultModel != "openrouter/env-model" {
		t.Errorf("effective DefaultModel after Update = %q", updated.DefaultModel)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"file-key"`) || strings.Contains(string(raw), `"env-key"`) {
		t.Errorf("config file leaked env override or lost file key: %s", raw)
	}
	var onDisk map[string]any
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatalf("parse written config: %v", err)
	}
	if onDisk["default_model"] != "openrouter/file-model" {
		t.Errorf("written default_model = %v", onDisk["default_model"])
	}
	st, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Errorf("config file mode = %04o, want 0600", perm)
	}
	dirSt, err := os.Stat(cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := dirSt.Mode().Perm(); perm != 0o700 {
		t.Errorf("config dir mode = %04o, want 0700", perm)
	}
}

func TestLoadManagerPathOverridesAndMissingFile(t *testing.T) {
	setTempDirs(t)
	root := t.TempDir()
	cfgPath := filepath.Join(root, "custom.json")
	dbPath := filepath.Join(root, "custom.db")
	t.Setenv("RND_CONFIG", cfgPath)
	t.Setenv("RND_DB", dbPath)
	m, err := LoadManager()
	if err != nil {
		t.Fatalf("missing config should be fine: %v", err)
	}
	if m.ConfigPath() != cfgPath || m.DBPath() != dbPath {
		t.Errorf("paths = %q, %q", m.ConfigPath(), m.DBPath())
	}
	if m.Get().MaxSteps != DefaultMaxSteps {
		t.Errorf("default MaxSteps = %d", m.Get().MaxSteps)
	}

	if err := os.WriteFile(cfgPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManager(); err == nil {
		t.Fatal("expected error for malformed config")
	}
}

func TestConfigKeysMaskingAndParsing(t *testing.T) {
	c := &Config{}
	for _, key := range []string{
		"semantic_scholar_api_key", "openalex_api_key", "opencode_api_key",
		"openrouter_api_key", "mimo_api_key",
	} {
		if !IsSecretKey(key) {
			t.Errorf("%s should be secret", key)
		}
		if err := SetKey(c, key, "abcdefghijklmnop"); err != nil {
			t.Fatalf("SetKey(%s): %v", key, err)
		}
		masked, err := GetKey(c, key, false)
		if err != nil || masked != "••••mnop" {
			t.Errorf("GetKey(%s masked) = %q, %v", key, masked, err)
		}
		plain, err := GetKey(c, key, true)
		if err != nil || plain != "abcdefghijklmnop" {
			t.Errorf("GetKey(%s reveal) = %q, %v", key, plain, err)
		}
	}
	if IsSecretKey("openalex_email") {
		t.Error("openalex_email should not be secret")
	}
	if MaskSecret("") != "" || MaskSecret("short") != "••••" || MaskSecret("  abcdefghijkl  ") != "••••ijkl" {
		t.Errorf("MaskSecret unexpected: %q %q %q", MaskSecret(""), MaskSecret("short"), MaskSecret("  abcdefghijkl  "))
	}

	if err := SetKey(c, "max_steps", "25"); err != nil || c.MaxSteps != 25 {
		t.Errorf("max_steps: %v %d", err, c.MaxSteps)
	}
	if err := SetKey(c, "max_steps", "0"); err == nil {
		t.Error("max_steps=0 should fail")
	}
	if err := SetKey(c, "max_steps", "abc"); err == nil {
		t.Error("max_steps=abc should fail")
	}
	for _, v := range []string{"1", "true", "yes"} {
		cc := &Config{}
		if err := SetKey(cc, "enable_mock", v); err != nil || !cc.EnableMock {
			t.Errorf("enable_mock %q: %v %v", v, cc.EnableMock, err)
		}
	}
	if err := SetKey(c, "mimo_models", "a, b\nc  d"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"a", "b", "c", "d"}; !reflect.DeepEqual(c.MimoModels, want) {
		t.Errorf("mimo_models = %v, want %v", c.MimoModels, want)
	}
	if v, err := GetKey(c, "mimo_models", false); err != nil || v != "a,b,c,d" {
		t.Errorf("GetKey mimo_models = %q, %v", v, err)
	}
	if err := SetKey(c, "unknown_key", "x"); err == nil {
		t.Error("unknown key should fail")
	}
	if _, err := GetKey(c, "unknown_key", false); err == nil {
		t.Error("unknown key get should fail")
	}
}

// The GUI runs for a long time, and `rnd config set` may change the file
// meanwhile.
func TestUpdateKeepsChangesFromAnotherProcess(t *testing.T) {
	setTempDirs(t)
	gui, err := LoadManager()
	if err != nil {
		t.Fatal(err)
	}
	cli, err := LoadManager()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cli.Update(func(c *Config) error { c.OpenRouterAPIKey = "made-up-key"; return nil }); err != nil {
		t.Fatal(err)
	}
	got, err := gui.Update(func(c *Config) error {
		if c.OpenRouterAPIKey != "made-up-key" {
			t.Error("the change does not see the newer key")
		}
		c.DefaultModel = "openrouter/m"
		return nil
	})
	if err != nil || got.OpenRouterAPIKey != "made-up-key" || gui.Get().OpenRouterAPIKey != "made-up-key" {
		t.Fatalf("after saving: %+v, %v", got, err)
	}
	onDisk, err := LoadManager()
	if err != nil || onDisk.Get().OpenRouterAPIKey != "made-up-key" || onDisk.Get().DefaultModel != "openrouter/m" {
		t.Fatalf("file: %+v, %v", onDisk.Get(), err)
	}

	// A file that cannot be read is left alone rather than replaced.
	if err := os.WriteFile(gui.ConfigPath(), []byte(`{"openrouter_api_key": "made-up`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := gui.Update(func(c *Config) error { c.DefaultModel = "x"; return nil }); err == nil || !strings.Contains(err.Error(), "parse config") {
		t.Errorf("update over a broken file: %v", err)
	}
	if raw, _ := os.ReadFile(gui.ConfigPath()); string(raw) != `{"openrouter_api_key": "made-up` {
		t.Errorf("broken file was replaced: %s", raw)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(gui.ConfigPath()), "*.tmp")); len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}
