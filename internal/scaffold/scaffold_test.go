package scaffold

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vincentri/slsv/internal/config"
	"github.com/vincentri/slsv/internal/lint"
)

func TestMinimalAppIsValidAndRuns(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my-shop")
	if err := Init(dir, "my-shop", false); err != nil {
		t.Fatal(err)
	}
	assertValid(t, dir, "my-shop")
	for _, f := range []string{"AGENTS.md", ".gitignore", "tsconfig.json", ".env.example"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	pkg, _ := os.ReadFile(filepath.Join(dir, "package.json"))
	if !strings.Contains(string(pkg), `"@slsv/sdk": "^0.`) || !strings.Contains(string(pkg), `"name": "my-shop"`) {
		t.Errorf("package.json %s", pkg)
	}
}

func TestDemoAppIsValidWithItsName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "acme")
	if err := Init(dir, "acme", true); err != nil {
		t.Fatal(err)
	}
	assertValid(t, dir, "acme")
	pkg, _ := os.ReadFile(filepath.Join(dir, "package.json"))
	if strings.Contains(string(pkg), "workspace:") || !strings.Contains(string(pkg), `"name": "acme"`) {
		t.Errorf("package.json must be standalone: %s", pkg)
	}
	if _, err := os.Stat(filepath.Join(dir, "frontend", "src", "App.tsx")); err != nil {
		t.Error("demo frontend missing")
	}
	if _, err := os.Stat(filepath.Join(dir, "frontend", "node_modules")); err == nil {
		t.Error("node_modules must never be scaffolded")
	}
}

func TestInitRefusesANonEmptyFolder(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "slsv.yml"), []byte("app: x\n"), 0o644)
	if err := Init(dir, "x", false); err == nil {
		t.Error("must not overwrite an existing app")
	}
}

// assertValid parses slsv.yml and lints it, skipping checks that need node_modules.
func assertValid(t *testing.T, dir, name string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "slsv.yml"))
	if err != nil {
		t.Fatal(err)
	}
	app, problems := config.ParseStage(data, "local")
	if app.Name != name {
		t.Errorf("app: %q, want %q", app.Name, name)
	}
	for _, p := range append(problems, lint.Check(app, dir, "local")...) {
		if p.Severity == config.Error {
			t.Errorf("%s: %s", p.Path, p.Message)
		}
	}
}

func TestPackageManager(t *testing.T) {
	none := func(string) bool { return false }
	only := func(want string) func(string) bool { return func(pm string) bool { return pm == want } }
	for _, c := range []struct {
		agent     string
		installed func(string) bool
		want      string
	}{
		{"pnpm/10.0.0 npm/? node/v24", none, "pnpm"},
		{"bun/1.2.0", only("pnpm"), "bun"},
		{"", only("yarn"), "yarn"},
		{"", none, "npm"},
	} {
		if got := PackageManager(c.agent, c.installed); got != c.want {
			t.Errorf("%q: got %s, want %s", c.agent, got, c.want)
		}
	}
}

func TestInitNeverOverwritesFiles(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"mine"}`), 0o644)
	if err := Init(dir, "x", false); err == nil || !strings.Contains(err.Error(), "package.json") {
		t.Fatalf("got %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "package.json")); string(b) != `{"name":"mine"}` {
		t.Error("package.json was overwritten")
	}
}
