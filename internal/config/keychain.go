package config

import (
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

// keychainStore is the small interface used by the config manager to keep API
// keys in the operating system's credential store. Only the five provider keys
// are stored there; all other settings stay in config.json.
type keychainStore interface {
	Available() error
	Get(key string) (string, error)
	Set(key, value string) error
	Delete(key string) error
}

// secretKeyOrder is the stable order used for keychain operations and errors.
var secretKeyOrder = []string{
	"semantic_scholar_api_key",
	"openalex_api_key",
	"opencode_api_key",
	"openrouter_api_key",
	"mimo_api_key",
}

// newKeychainStore is replaced in tests.
var newKeychainStore = newSystemKeychain

type unavailableKeychain struct {
	err error
}

func (u unavailableKeychain) Available() error           { return u.err }
func (u unavailableKeychain) Get(string) (string, error) { return "", u.err }
func (u unavailableKeychain) Set(string, string) error   { return u.err }
func (u unavailableKeychain) Delete(string) error        { return u.err }

// cliKeychain talks to libsecret's secret-tool on Linux or the security tool
// on macOS. Both are standard system tools and keep the dependency footprint
// at zero.
type cliKeychain struct {
	kind string // "secret-tool" or "security"
	path string
}

func newSystemKeychain() keychainStore {
	switch runtime.GOOS {
	case "linux":
		if path, err := exec.LookPath("secret-tool"); err == nil {
			return &cliKeychain{kind: "secret-tool", path: path}
		}
		return unavailableKeychain{errors.New("keychain storage requires Secret Service (install libsecret-tools to get `secret-tool`)")}
	case "darwin":
		if path, err := exec.LookPath("security"); err == nil {
			return &cliKeychain{kind: "security", path: path}
		}
		return unavailableKeychain{errors.New("keychain storage requires the macOS `security` tool")}
	default:
		return unavailableKeychain{fmt.Errorf("OS keychain storage is not supported on %s; set use_keychain=false and keep keys in the config file", runtime.GOOS)}
	}
}

func (k *cliKeychain) Available() error {
	if k == nil || k.path == "" {
		return errors.New("OS keychain tool is not available")
	}
	return nil
}

func (k *cliKeychain) command(args ...string) *exec.Cmd {
	return exec.Command(k.path, args...)
}

// notFound reports whether an error from the system tool means "no such item"
// rather than a real failure (locked keyring, missing service, ...).
func (k *cliKeychain) notFound(err error) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	code := exitErr.ExitCode()
	if k.kind == "security" {
		return code == 44 // errSecItemNotFound
	}
	return code == 1 // secret-tool lookup exits 1 when nothing matches
}

func (k *cliKeychain) Get(key string) (string, error) {
	if err := k.Available(); err != nil {
		return "", err
	}
	var cmd *exec.Cmd
	if k.kind == "security" {
		cmd = k.command("find-generic-password", "-s", "rnd", "-a", key, "-w")
	} else {
		cmd = k.command("lookup", "service", "rnd", "key", key)
	}
	out, err := cmd.Output()
	if err != nil {
		if k.notFound(err) {
			return "", nil
		}
		return "", fmt.Errorf("keychain lookup for %s failed", key)
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}

func (k *cliKeychain) Set(key, value string) error {
	if err := k.Available(); err != nil {
		return err
	}
	if k.kind == "security" {
		// security takes the password as an argument; there is no stdin form.
		cmd := k.command("add-generic-password", "-U", "-s", "rnd", "-a", key, "-w", value)
		if _, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("keychain store for %s failed", key)
		}
		return nil
	}
	cmd := k.command("store", "--label=rnd: "+key, "service", "rnd", "key", key)
	cmd.Stdin = strings.NewReader(value)
	if _, err := cmd.Output(); err != nil {
		return fmt.Errorf("keychain store for %s failed", key)
	}
	return nil
}

func (k *cliKeychain) Delete(key string) error {
	if err := k.Available(); err != nil {
		return err
	}
	var cmd *exec.Cmd
	if k.kind == "security" {
		cmd = k.command("delete-generic-password", "-s", "rnd", "-a", key)
	} else {
		cmd = k.command("clear", "service", "rnd", "key", key)
	}
	if _, err := cmd.Output(); err != nil && !k.notFound(err) {
		return fmt.Errorf("keychain delete for %s failed", key)
	}
	return nil
}

// KeychainAvailable reports whether keys can be stored in the OS keychain on
// this machine.
func KeychainAvailable() error {
	return newKeychainStore().Available()
}

func secretValue(c *Config, key string) string {
	switch key {
	case "semantic_scholar_api_key":
		return c.S2APIKey
	case "openalex_api_key":
		return c.OpenAlexAPIKey
	case "opencode_api_key":
		return c.OpenCodeAPIKey
	case "openrouter_api_key":
		return c.OpenRouterAPIKey
	case "mimo_api_key":
		return c.MimoAPIKey
	}
	return ""
}

func setSecretValue(c *Config, key, value string) {
	switch key {
	case "semantic_scholar_api_key":
		c.S2APIKey = value
	case "openalex_api_key":
		c.OpenAlexAPIKey = value
	case "opencode_api_key":
		c.OpenCodeAPIKey = value
	case "openrouter_api_key":
		c.OpenRouterAPIKey = value
	case "mimo_api_key":
		c.MimoAPIKey = value
	}
}

func clearSecretFields(c *Config) {
	for _, key := range secretKeyOrder {
		setSecretValue(c, key, "")
	}
}

func overlaySecretFields(dst, src *Config) {
	for _, key := range secretKeyOrder {
		if v := secretValue(src, key); v != "" {
			setSecretValue(dst, key, v)
		}
	}
}

func (m *Manager) loadKeychainSecrets() (Config, error) {
	var sec Config
	if err := m.keychain.Available(); err != nil {
		return sec, fmt.Errorf("use_keychain is enabled but %v", err)
	}
	for _, key := range secretKeyOrder {
		value, err := m.keychain.Get(key)
		if err != nil {
			return sec, err
		}
		setSecretValue(&sec, key, value)
	}
	return sec, nil
}

// applyKeychainChanges writes or clears the entries whose values changed
// between before and next.
func (m *Manager) applyKeychainChanges(before, next *Config) error {
	if err := m.keychain.Available(); err != nil {
		return fmt.Errorf("use_keychain is enabled but %v", err)
	}
	for _, key := range secretKeyOrder {
		cur, prev := secretValue(next, key), secretValue(before, key)
		if cur == prev {
			continue
		}
		if cur == "" {
			if err := m.keychain.Delete(key); err != nil {
				return err
			}
		} else if err := m.keychain.Set(key, cur); err != nil {
			return err
		}
	}
	return nil
}
