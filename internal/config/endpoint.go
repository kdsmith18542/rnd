package config

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

// endpoint ties a provider's base URL to the key sent to it.
type endpoint struct {
	name     string
	keyName  string
	keyEnv   string
	urlEnv   string
	official []string // the first entry is the default
	baseURL  func(*Config) string
	key      func(*Config) string
}

var endpoints = []endpoint{
	{
		name: "OpenCode Go", keyName: "opencode_api_key", keyEnv: "OPENCODE_API_KEY", urlEnv: "RND_OPENCODE_BASE_URL",
		official: []string{DefaultOpenCodeBaseURL},
		baseURL:  func(c *Config) string { return c.OpenCodeBaseURL },
		key:      func(c *Config) string { return c.OpenCodeAPIKey },
	},
	{
		name: "OpenRouter", keyName: "openrouter_api_key", keyEnv: "OPENROUTER_API_KEY", urlEnv: "RND_OPENROUTER_BASE_URL",
		official: []string{DefaultOpenRouterBaseURL},
		baseURL:  func(c *Config) string { return c.OpenRouterBaseURL },
		key:      func(c *Config) string { return c.OpenRouterAPIKey },
	},
	{
		name: "MiMo Token Plan", keyName: "mimo_api_key", keyEnv: "MIMO_API_KEY", urlEnv: "RND_MIMO_BASE_URL",
		official: []string{DefaultMimoBaseURL, "https://token-plan-ams.xiaomimimo.com/v1", "https://token-plan-cn.xiaomimimo.com/v1"},
		baseURL:  func(c *Config) string { return c.MimoBaseURL },
		key:      func(c *Config) string { return c.MimoAPIKey },
	},
}

func (e endpoint) address(c *Config) string {
	if u := strings.TrimRight(strings.TrimSpace(e.baseURL(c)), "/"); u != "" {
		return u
	}
	return e.official[0]
}

// KeyAddressError reports a base URL change that would send an existing key to
// a new address.
type KeyAddressError struct{ msg string }

func (e *KeyAddressError) Error() string { return e.msg }

// CheckKeyAddresses refuses a base URL change that would send an existing key
// to an address it was not entered for. Moving between a provider's own
// addresses is allowed, and so is entering or removing the key in the same
// change; entered holds the names of the keys that the change sets.
func CheckKeyAddresses(prev, next *Config, entered map[string]bool) error {
	for _, e := range endpoints {
		from, to := e.address(prev), e.address(next)
		if from == to || slices.Contains(e.official, from) && slices.Contains(e.official, to) {
			continue
		}
		if strings.TrimSpace(os.Getenv(e.keyEnv)) != "" {
			return &KeyAddressError{fmt.Sprintf("the %s key comes from %s, so set its base URL with %s as well", e.name, e.keyEnv, e.urlEnv)}
		}
		if e.key(prev) != "" && !entered[e.keyName] {
			return &KeyAddressError{fmt.Sprintf("enter the %s key again to change its base URL: a saved key is only sent to the address it was saved for", e.name)}
		}
	}
	return nil
}
