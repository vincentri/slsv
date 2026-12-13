package lint

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/vincentri/slsv/internal/config"
)

// accessorLabel names the slsv.yml section each SDK accessor resolves against.
var accessorLabel = map[string]string{
	"db": "dynamodb database", "sql": "postgres/mysql database", "queue": "queue",
	"cache": "cache", "storage": "bucket", "secret": "secret", "worker": "worker",
}

var skipDirs = []string{"node_modules", "dist", "build", ".git", ".slsv"}

var sdkImport = regexp.MustCompile(`import\s*\{([^}]*)\}\s*from\s*['"]@slsv/sdk['"]`)

// declaredNames lists, per accessor, the resource names slsv.yml declares.
func declaredNames(app config.App) map[string][]string {
	names := map[string][]string{}
	for n, d := range app.Databases {
		if d.Type == "dynamodb" {
			names["db"] = append(names["db"], n)
		} else {
			names["sql"] = append(names["sql"], n)
		}
	}
	for n := range app.Queues {
		names["queue"] = append(names["queue"], n)
	}
	for n := range app.Caches {
		names["cache"] = append(names["cache"], n)
	}
	for n := range app.Buckets {
		names["storage"] = append(names["storage"], n)
	}
	for n := range app.Workers {
		names["worker"] = append(names["worker"], n)
	}
	names["secret"] = app.Secrets
	return names
}

// checkSDKCalls reports SDK accessor calls whose literal name slsv.yml doesn't declare, and
// returns every name code uses, per accessor.
func checkSDKCalls(app config.App, dir string) ([]config.Problem, map[string][]string) {
	names := declaredNames(app)
	used := map[string][]string{}
	var ps []config.Problem
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if slices.Contains(skipDirs, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".ts") || strings.HasSuffix(name, ".d.ts") || strings.HasSuffix(name, ".test.ts") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		ps = append(ps, checkFile(string(src), filepath.ToSlash(rel), names, used)...)
		return nil
	})
	return ps, used
}

var envRead = regexp.MustCompile(`\bprocess\.env\.([A-Za-z_][A-Za-z0-9_]*)`)

func checkFile(src, rel string, names, used map[string][]string) []config.Problem {
	for _, m := range envRead.FindAllStringSubmatch(src, -1) {
		used["secret"] = append(used["secret"], m[1]) // reading the env var directly counts as use
	}
	m := sdkImport.FindStringSubmatch(src)
	if m == nil {
		return nil
	}
	var ps []config.Problem
	for _, item := range strings.Split(m[1], ",") {
		parts := strings.Fields(item) // "queue" or "queue as q"
		if len(parts) == 0 {
			continue
		}
		accessor, local := parts[0], parts[len(parts)-1]
		label, ok := accessorLabel[accessor]
		if !ok {
			continue
		}
		callers := append([]string{local}, wrappers(src, local)...)
		for _, loc := range literalCalls(src, callers) {
			name := src[loc[2]:loc[3]]
			used[accessor] = append(used[accessor], name)
			if slices.Contains(names[accessor], name) {
				continue
			}
			line := strings.Count(src[:loc[0]], "\n") + 1
			ps = append(ps, config.Problem{
				Path:    fmt.Sprintf("%s:%d", rel, line),
				Message: fmt.Sprintf("%s(%q): no %s %q in slsv.yml", local, name, label, name),
			})
		}
	}
	return ps
}

var funcDecl = regexp.MustCompile(`(?:async\s+)?function\s+([A-Za-z_$][\w$]*)\s*\(\s*([A-Za-z_$][\w$]*)\b[^)]*\)\s*[^{}]*\{([^}]*)\}`)

// wrappers finds named functions that pass their first parameter straight to accessor,
// like `function loadSecret(name) { return secret(name) }`.
// ponytail: one level of named-function wrapping; arrow wrappers and deeper indirection
// aren't followed until a real app needs them.
func wrappers(src, accessor string) []string {
	var out []string
	for _, m := range funcDecl.FindAllStringSubmatch(src, -1) {
		name, param, body := m[1], m[2], m[3]
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(accessor) + `\s*\(\s*` + regexp.QuoteMeta(param) + `\s*\)`).MatchString(body) {
			out = append(out, name)
		}
	}
	return out
}

// literalCalls returns submatch indexes of every `caller("literal")` call.
func literalCalls(src string, callers []string) [][]int {
	var all [][]int
	for _, c := range callers {
		re := regexp.MustCompile(`\b` + regexp.QuoteMeta(c) + `\s*\(\s*['"]([^'"]+)['"]`)
		all = append(all, re.FindAllStringSubmatchIndex(src, -1)...)
	}
	return all
}

// sections maps each accessor to the slsv.yml section its resources are declared in.
var sections = map[string]string{
	"db": "databases", "sql": "databases", "queue": "queues", "cache": "caches",
	"storage": "buckets", "secret": "secrets", "worker": "workers",
}

// unused warns about declared resources nothing uses: no code calls them and no trigger
// reads from them.
func unused(app config.App, used map[string][]string) []config.Problem {
	for _, fn := range app.Functions {
		if fn.Queue != nil {
			used["queue"] = append(used["queue"], fn.Queue.Name)
		}
		if fn.Upload != nil {
			used["storage"] = append(used["storage"], fn.Upload.Bucket)
		}
	}
	var ps []config.Problem
	for accessor, names := range declaredNames(app) {
		for _, n := range names {
			if !slices.Contains(used[accessor], n) {
				ps = append(ps, config.Problem{
					Path:     sections[accessor] + "." + n,
					Severity: config.Warning,
					Message:  fmt.Sprintf("%s %q is declared but never used in code", accessorLabel[accessor], n),
				})
			}
		}
	}
	return ps
}
