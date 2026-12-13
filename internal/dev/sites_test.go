package dev

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPackageManagerFromLockfile(t *testing.T) {
	for lock, want := range map[string]string{"pnpm-lock.yaml": "pnpm", "yarn.lock": "yarn", "bun.lock": "bun", "package-lock.json": "npm", "": "npm"} {
		app := t.TempDir()
		site := filepath.Join(app, "web")
		os.MkdirAll(site, 0o755)
		if lock != "" {
			os.WriteFile(filepath.Join(app, lock), nil, 0o644) // monorepo: lockfile at the app root
		}
		if got := packageManager(app, site); got != want {
			t.Errorf("%q: got %s, want %s", lock, got, want)
		}
	}
}
