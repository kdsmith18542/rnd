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
	"credentials.json": true, "application_default_credentials.json": true,
	"service-account.json": true, "service_account.json": true, "serviceaccount.json": true,
	"service-account-key.json": true, "service_account_key.json": true, "serviceaccountkey.json": true,
	"secrets.yaml": true, "secrets.yml": true, "secrets.json": true, "secrets.toml": true,
	".vault-token": true, ".yarnrc.yml": true,
	kubeconfig: true, "kubeconfig.yaml": true, "kubeconfig.yml": true,
}

const kubeconfig = "kubeconfig"

// secretIn lists names that hold credentials only in a certain folder.
var secretIn = map[string]bool{
	".docker/config.json": true, ".cargo/credentials": true, ".cargo/credentials.toml": true, "gh/hosts.yml": true,
}

var secretExts = map[string]bool{
	".env": true, ".pem": true, ".key": true, ".p12": true, ".pfx": true, ".ppk": true,
	".jks": true, ".keystore": true, ".kdbx": true, ".tfstate": true,
	".kubeconfig": true,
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
	if stem, ok := strings.CutSuffix(strings.TrimSuffix(name, ".json"), ".tfvars"); ok {
		// example.tfvars and prod.example.tfvars are placeholders, like .env.example.
		switch strings.TrimPrefix(path.Ext("."+stem), ".") {
		case "example", "sample", "template":
			return false
		}
		return true
	}
	if secretNames[name] || secretExts[path.Ext(name)] {
		return true
	}
	if len(parts) > 1 && secretIn[parts[len(parts)-2]+"/"+name] {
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

// IsSecretFolder is IsSecret for a path known to be a folder. A folder named
// kubeconfig usually holds source code.
func IsSecretFolder(rel string) bool {
	rel = path.Clean(rel)
	if strings.EqualFold(path.Base(rel), kubeconfig) {
		rel = path.Dir(rel)
	}
	return IsSecret(rel)
}
