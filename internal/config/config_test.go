package config

import (
	"encoding/json"
	"errors"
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
		"RND_DEFAULT_MODEL", "RND_ENABLE_MOCK", "RND_FALLBACK_MODELS",
		"RND_MAX_RUN_TOKENS", "RND_MAX_RUN_COST",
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
	// os.UserConfigDir ignores XDG_CONFIG_HOME on macOS/Windows and uses the
	// platform path; Windows data also uses LOCALAPPDATA instead of XDG.
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		if got, want := UserConfigDir(), filepath.Join(xdgCfg, "rnd"); got != want {
			t.Fatalf("UserConfigDir XDG = %q, want %q", got, want)
		}
	}
	if runtime.GOOS != "windows" {
		if got, want := UserDataDir(), filepath.Join(xdgData, "rnd"); got != want {
			t.Fatalf("UserDataDir XDG = %q, want %q", got, want)
		}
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
	if perm := st.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
		t.Errorf("config file mode = %04o, want 0600", perm)
	}
	dirSt, err := os.Stat(cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := dirSt.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o700 {
		t.Errorf("config dir mode = %04o, want 0700", perm)
	}
}

func TestBudgetAndFallbackEnvOverrides(t *testing.T) {
	setTempDirs(t)
	t.Setenv("RND_FALLBACK_MODELS", "openrouter/a, mimo/b")
	t.Setenv("RND_MAX_RUN_TOKENS", "4200")
	t.Setenv("RND_MAX_RUN_COST", "0.75")
	m, err := LoadManager()
	if err != nil {
		t.Fatal(err)
	}
	got := m.Get()
	if !reflect.DeepEqual(got.FallbackModels, []string{"openrouter/a", "mimo/b"}) || got.MaxRunTokens != 4200 || got.MaxRunCost != 0.75 {
		t.Fatalf("env overrides = %+v", got)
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
	if err := SetKey(c, "max_run_tokens", "150000"); err != nil || c.MaxRunTokens != 150000 {
		t.Errorf("max_run_tokens: %v %d", err, c.MaxRunTokens)
	}
	if err := SetKey(c, "max_run_cost", "2.5"); err != nil || c.MaxRunCost != 2.5 {
		t.Errorf("max_run_cost: %v %v", err, c.MaxRunCost)
	}
	if err := SetKey(c, "fallback_models", "openrouter/m1, mimo/m2"); err != nil || !reflect.DeepEqual(c.FallbackModels, []string{"openrouter/m1", "mimo/m2"}) {
		t.Errorf("fallback_models: %v %v", err, c.FallbackModels)
	}
	if v, err := GetKey(c, "fallback_models", false); err != nil || v != "openrouter/m1,mimo/m2" {
		t.Errorf("GetKey fallback_models = %q, %v", v, err)
	}
	for key, bad := range map[string]string{
		"max_run_tokens": "-1", "max_run_cost": "-0.1", "fallback_models": "not-a-model",
	} {
		cc := &Config{}
		if err := SetKey(cc, key, bad); err == nil {
			t.Errorf("%s=%q should fail", key, bad)
		}
	}
	if _, err := GetKey(c, "max_run_tokens", false); err != nil {
		t.Error(err)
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
type fakeKeychain struct {
	data  map[string]string
	avail error
}

func (f *fakeKeychain) Available() error { return f.avail }
func (f *fakeKeychain) Get(key string) (string, error) {
	if f.avail != nil {
		return "", f.avail
	}
	return f.data[key], nil
}
func (f *fakeKeychain) Set(key, value string) error {
	if f.avail != nil {
		return f.avail
	}
	f.data[key] = value
	return nil
}
func (f *fakeKeychain) Delete(key string) error {
	if f.avail != nil {
		return f.avail
	}
	delete(f.data, key)
	return nil
}

func useFakeKeychain(t *testing.T) *fakeKeychain {
	t.Helper()
	old := newKeychainStore
	t.Cleanup(func() { newKeychainStore = old })
	fk := &fakeKeychain{data: map[string]string{}}
	newKeychainStore = func() keychainStore { return fk }
	return fk
}

func TestKeychainOptInMigrationAndUpdates(t *testing.T) {
	cfgDir, _ := setTempDirs(t)
	fk := useFakeKeychain(t)
	m, err := LoadManager()
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(cfgDir, "config.json")
	if _, err := m.Update(func(c *Config) error {
		c.OpenRouterAPIKey = "legacy-key"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(cfgPath); !strings.Contains(string(raw), "legacy-key") {
		t.Fatalf("legacy key not written: %s", raw)
	}

	// Enabling keychain storage migrates keys out of config.json.
	eff, err := m.Update(func(c *Config) error {
		if err := SetKey(c, "use_keychain", "true"); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !eff.UseKeychain || eff.OpenRouterAPIKey != "legacy-key" {
		t.Fatalf("effective after enabling = %+v", eff)
	}
	if fk.data["openrouter_api_key"] != "legacy-key" {
		t.Fatalf("keychain data = %v", fk.data)
	}
	raw, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(raw), "legacy-key") || !strings.Contains(string(raw), `"use_keychain": true`) {
		t.Fatalf("config after enabling = %s", raw)
	}

	// A fresh manager loads keys from the keychain.
	m2, err := LoadManager()
	if err != nil {
		t.Fatal(err)
	}
	if got := m2.Get(); !got.UseKeychain || got.OpenRouterAPIKey != "legacy-key" {
		t.Fatalf("reloaded config = %+v", got)
	}
	if masked, _ := GetKey(&Config{OpenRouterAPIKey: fk.data["openrouter_api_key"]}, "openrouter_api_key", false); masked != "••••-key" {
		t.Fatalf("masked = %q", masked)
	}

	// Updates go to the keychain and never back to the file.
	if _, err := m2.Update(func(c *Config) error {
		c.OpenRouterAPIKey = "new-key"
		c.OpenCodeAPIKey = "oc-key"
		c.DefaultModel = "openrouter/m"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if fk.data["openrouter_api_key"] != "new-key" || fk.data["opencode_api_key"] != "oc-key" {
		t.Fatalf("updated keychain = %v", fk.data)
	}
	raw, _ = os.ReadFile(cfgPath)
	if strings.Contains(string(raw), "new-key") || strings.Contains(string(raw), "oc-key") || !strings.Contains(string(raw), "openrouter/m") {
		t.Fatalf("config after keychain update = %s", raw)
	}
	if got := m2.Get(); got.OpenRouterAPIKey != "new-key" || got.OpenCodeAPIKey != "oc-key" {
		t.Fatalf("effective after keychain update = %+v", got)
	}

	// Environment variables still win over keychain values.
	t.Setenv("OPENROUTER_API_KEY", "env-key")
	m3, err := LoadManager()
	if err != nil {
		t.Fatal(err)
	}
	if got := m3.Get(); got.OpenRouterAPIKey != "env-key" {
		t.Fatalf("env override = %q", got.OpenRouterAPIKey)
	}
	t.Setenv("OPENROUTER_API_KEY", "")

	// Clearing a secret removes it from the keychain.
	if _, err := m2.Update(func(c *Config) error {
		return SetKey(c, "opencode_api_key", "")
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := fk.data["opencode_api_key"]; ok {
		t.Fatalf("cleared key still in keychain: %v", fk.data)
	}

	// Disabling keychain storage moves secrets back to config.json and removes
	// the keychain copies.
	if _, err := m2.Update(func(c *Config) error {
		return SetKey(c, "use_keychain", "false")
	}); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(cfgPath)
	if !strings.Contains(string(raw), "new-key") || strings.Contains(string(raw), "use_keychain") {
		t.Fatalf("config after disabling keychain = %s", raw)
	}
	if len(fk.data) != 0 {
		t.Fatalf("keychain entries after disabling = %v", fk.data)
	}
	m4, err := LoadManager()
	if err != nil {
		t.Fatal(err)
	}
	if got := m4.Get(); got.UseKeychain || got.OpenRouterAPIKey != "new-key" {
		t.Fatalf("reloaded after disabling = %+v", got)
	}
}

func TestKeychainUnavailable(t *testing.T) {
	cfgDir, _ := setTempDirs(t)
	fk := useFakeKeychain(t)
	fk.avail = errors.New("no secret service")
	m, err := LoadManager()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Update(func(c *Config) error {
		c.OpenCodeAPIKey = "k"
		c.UseKeychain = true
		return nil
	}); err == nil || !strings.Contains(err.Error(), "use_keychain") {
		t.Fatalf("enabling unavailable keychain: %v", err)
	}
	cfgPath := filepath.Join(cfgDir, "config.json")
	if raw, err := os.ReadFile(cfgPath); err == nil && (strings.Contains(string(raw), "use_keychain") || strings.Contains(string(raw), `"k"`)) {
		t.Fatalf("failed update wrote config: %s", raw)
	}

	// A config that already asks for the keychain fails clearly on load.
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"use_keychain": true, "openrouter_api_key": "in-file"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManager(); err == nil || !strings.Contains(err.Error(), "use_keychain") {
		t.Fatalf("loading unavailable keychain: %v", err)
	}
}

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
