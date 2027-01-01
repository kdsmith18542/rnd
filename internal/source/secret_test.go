package source

import "testing"

func TestIsSecret(t *testing.T) {
	for p, want := range map[string]bool{
		".env": true, ".ENV": true, "a/.env.local": true, ".env-prod": true, ".envrc": true, ".env~": true, ".env.bak": true, "prod.env": true,
		".env.example": false, ".env.sample": false, ".env.template": false, "env.go": false, "environment.md": false,
		"tls/server.key": true, "tls/server.pem.old": true, "id_rsa": true, "id_ed25519_work": true, "id_rsa.pub": false, "id_rsa_test.go": false,
		".ssh/config": true, ".aws/credentials": true, ".git/config": true, ".github/workflows/ci.yml": false, ".gitignore": false,
		".npmrc": true, ".netrc": true, ".docker/config.json": true, "config.json": false, "keys.md": false, "internal/plan.md": false,
		"infra/prod.tfvars": true, "terraform.tfvars": true, "prod.auto.tfvars.json": true, "x.tfvars.bak": true,
		"example.tfvars": false, "prod.example.tfvars": false, "terraform.tfvars.example": false, "tfvars.go": false,
		"config/secrets.yaml": true, "SECRETS.yml": true, "secrets.yaml.example": false, "secrets.go": false, "docs/secrets.md": false,
		"service-account.json": true, "keys/serviceAccountKey.json": true, "k8s/service-account.yaml": false,
		"application_default_credentials.json": true, ".vault-token": true, ".yarnrc.yml": true, ".yarn/releases/yarn.cjs": false,
		".cargo/credentials.toml": true, ".cargo/credentials": true, ".cargo/config.toml": false, "credentials.toml": false,
		".config/gh/hosts.yml": true, "ansible/hosts.yml": false, "kubeconfig": true, "dev.kubeconfig": true, "pkg/kubeconfig.go": false,
		"pkg/kubeconfig/loader.go": false,
	} {
		if got := IsSecret(p); got != want {
			t.Errorf("IsSecret(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestIsSecretFolder(t *testing.T) {
	for p, want := range map[string]bool{
		"pkg/kubeconfig": false, "KubeConfig": false, ".kube": true, ".ssh/kubeconfig": true, ".ssh": true, ".env": true, "docs": false, ".": false,
	} {
		if got := IsSecretFolder(p); got != want {
			t.Errorf("IsSecretFolder(%q) = %v, want %v", p, got, want)
		}
	}
}
