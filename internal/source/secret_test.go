package source

import "testing"

func TestIsSecret(t *testing.T) {
	for p, want := range map[string]bool{
		".env": true, ".ENV": true, "a/.env.local": true, ".env-prod": true, ".envrc": true, ".env~": true, ".env.bak": true, "prod.env": true,
		".env.example": false, ".env.sample": false, ".env.template": false, "env.go": false, "environment.md": false,
		"tls/server.key": true, "tls/server.pem.old": true, "id_rsa": true, "id_ed25519_work": true, "id_rsa.pub": false, "id_rsa_test.go": false,
		".ssh/config": true, ".aws/credentials": true, ".git/config": true, ".github/workflows/ci.yml": false, ".gitignore": false,
		".npmrc": true, ".netrc": true, ".docker/config.json": true, "config.json": false, "keys.md": false, "internal/plan.md": false,
	} {
		if got := IsSecret(p); got != want {
			t.Errorf("IsSecret(%q) = %v, want %v", p, got, want)
		}
	}
}
