package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vincentri/slsv/internal/config"
)

func TestSecretValuesComeFromEnvFilesInPrecedenceOrder(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		".env":           "A=shared\nB=shared\nC=shared\n",
		".env.prod":      "A=prod\nB=prod\n",
		".env.local":     "A=laptop\n",
		".env.local.bak": "IGNORED=1\n",
	}
	for n, b := range files {
		os.WriteFile(filepath.Join(dir, n), []byte(b), 0o644)
	}
	app := config.App{Secrets: []string{"A", "B", "C"}}

	local, err := secretValues(app, dir, "local")
	if err != nil || local["A"] != "laptop" || local["B"] != "shared" {
		t.Fatalf("local: %v %v", local, err)
	}
	prod, err := secretValues(app, dir, "prod")
	if err != nil || prod["A"] != "prod" || prod["B"] != "prod" || prod["C"] != "shared" {
		t.Fatalf(".env.local must not apply to prod: %v %v", prod, err)
	}
	_, err = secretValues(config.App{Secrets: []string{"MISSING", "ALSO"}}, dir, "prod")
	if err == nil || !strings.Contains(err.Error(), "MISSING, ALSO") || !strings.Contains(err.Error(), ".env.prod") {
		t.Fatalf("expected a missing-secrets error naming the files, got %v", err)
	}
}

func TestProcessEnvOverridesEnvFiles(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".env.prod"), []byte("STRIPE_KEY=from-file\n"), 0o644)
	t.Setenv("STRIPE_KEY", "from-ci")
	got, err := secretValues(config.App{Secrets: []string{"STRIPE_KEY"}}, dir, "prod")
	if err != nil || got["STRIPE_KEY"] != "from-ci" {
		t.Errorf("CI passes secrets as env vars: %v %v", got, err)
	}
}
