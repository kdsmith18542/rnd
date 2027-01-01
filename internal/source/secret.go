// Package source links local folders to a project: it decides which files are
// indexed, splits them into passages and keeps the index current.
package source

import (
	"path"
	"strings"
)

// SecretDirs names directories that hold credentials (or, for .git, remote URLs that can embed them).
var SecretDirs = map[string]bool{
	".git": true, ".ssh": true, ".aws": true, ".gnupg": true, ".kube": true,
}

var secretNames = map[string]bool{
	".netrc": true, "_netrc": true, ".npmrc": true, ".pypirc": true, ".pgpass": true,
	".git-credentials": true, ".htpasswd": true, ".dockercfg": true,
	"credentials.json": true,
}

var secretExts = map[string]bool{
	".env": true, ".pem": true, ".key": true, ".p12": true, ".pfx": true, ".ppk": true,
	".jks": true, ".keystore": true, ".kdbx": true, ".tfstate": true,
}

// IsSecret reports whether a slash-separated path names a file that
// normally holds credentials. It matches names only, case-insensitively, and
// cannot recognise a password pasted into an ordinary file.
func IsSecret(rel string) bool {
	parts := strings.Split(strings.ToLower(path.Clean(rel)), "/")
	for _, p := range parts {
		if SecretDirs[p] {
			return true
		}
	}
	name := parts[len(parts)-1]
	// A backup of a secret file is still a secret file.
	for trimmed := ""; trimmed != name; {
		trimmed = name
		for _, suffix := range []string{"~", ".bak", ".backup", ".old", ".orig"} {
			name = strings.TrimSuffix(name, suffix)
		}
	}
	if strings.HasPrefix(name, ".env") {
		switch path.Ext(name) {
		case ".example", ".sample", ".template", ".dist":
			return false // placeholders meant to be shared
		}
		return true
	}
	if secretNames[name] || secretExts[path.Ext(name)] {
		return true
	}
	if name == "config.json" && len(parts) > 1 && parts[len(parts)-2] == ".docker" {
		return true
	}
	if path.Ext(name) == "" {
		for _, key := range []string{"id_rsa", "id_dsa", "id_ecdsa", "id_ed25519"} {
			if strings.HasPrefix(name, key) {
				return true
			}
		}
	}
	return false
}
