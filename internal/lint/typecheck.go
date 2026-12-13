package lint

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/vincentri/slsv/internal/config"
)

// typecheck runs the app's own `tsc --noEmit`. esbuild bundles an undefined identifier
// without complaint, and Floci then hangs at module load instead of erroring, so type errors
// must fail here. Skipped when the app has no tsconfig.json or no local TypeScript.
// ponytail: cold tsc costs ~1-2s per run; add --incremental with a cached tsbuildinfo if it bites.
func typecheck(dir string) []config.Problem {
	bin := filepath.Join(dir, "node_modules", ".bin", "tsc")
	if runtime.GOOS == "windows" {
		bin += ".cmd"
	}
	if !exists(filepath.Join(dir, "tsconfig.json")) || !exists(bin) {
		return nil
	}
	cmd := exec.Command(bin, "--noEmit", "-p", "tsconfig.json")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	msg := strings.TrimSpace(string(out))
	if msg == "" {
		msg = err.Error()
	}
	return []config.Problem{{Path: "typecheck", Message: msg, Hint: "fix the type errors; slsv won't deploy code that doesn't type-check"}}
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
