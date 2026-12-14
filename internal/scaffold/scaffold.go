// Package scaffold creates new slsv apps (`slsv init`).
package scaffold

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/vincentri/slsv"
)

// Init creates app name in dir: the demo app, or a minimal one HTTP function, plus CI
// workflows that install with package manager pm. It refuses to overwrite any file.
func Init(dir, name string, demo bool, pm string) error {
	if _, err := os.Stat(filepath.Join(dir, "slsv.yml")); err == nil {
		return fmt.Errorf("%s already has an slsv.yml", dir)
	}
	var meta struct{ Version string }
	if err := json.Unmarshal(slsv.SDKPackage, &meta); err != nil {
		return err
	}
	files := map[string]string{}
	if demo {
		err := fs.WalkDir(slsv.Demo, slsv.DemoRoot, func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			b, err := slsv.Demo.ReadFile(p)
			files[strings.TrimPrefix(p, slsv.DemoRoot+"/")] = string(b)
			return err
		})
		if err != nil {
			return err
		}
		files["slsv.yml"] = strings.Replace(files["slsv.yml"], "app: demo\n", "app: "+name+"\n", 1)
		files["package.json"] = strings.NewReplacer(`"name": "demo"`, `"name": "`+name+`"`,
			`"@slsv/sdk": "workspace:*"`, `"@slsv/sdk": "^`+meta.Version+`"`).Replace(files["package.json"])
	} else {
		agents, err := slsv.Demo.ReadFile(path.Join(slsv.DemoRoot, "AGENTS.md"))
		if err != nil {
			return err
		}
		files = minimal(name, meta.Version)
		files["AGENTS.md"] = string(agents)
	}
	for rel, body := range ciWorkflows(pm) {
		files[rel] = body
	}
	var clash []string
	for rel := range files {
		if _, err := os.Stat(filepath.Join(dir, rel)); err == nil {
			clash = append(clash, rel)
		}
	}
	if len(clash) > 0 {
		sort.Strings(clash)
		return fmt.Errorf("%s already has %s: run slsv init in an empty folder", dir, strings.Join(clash, ", "))
	}
	for rel, body := range files {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func minimal(name, sdkVersion string) map[string]string {
	return map[string]string{
		"slsv.yml": `app: ` + name + `
provider: aws

functions:
  api:
    handler: src/api.handler
    runtime: node24
    http:
      - method: GET
        path: /health

# Cloud stages: ` + "`slsv deploy --stage prod`" + ` needs a region.
# stages:
#   prod:
#     aws: { region: us-east-1 }
`,
		"src/api.ts": `import { router, get, json } from "@slsv/sdk";

export const handler = router([get("/health", () => json({ ok: true }))]);
`,
		"package.json": `{
  "name": "` + name + `",
  "private": true,
  "type": "module",
  "dependencies": {
    "@slsv/sdk": "^` + sdkVersion + `"
  },
  "devDependencies": {
    "@types/node": "^26.0.0",
    "typescript": "^7.0.0"
  }
}
`,
		"tsconfig.json": `{
  "compilerOptions": {
    "target": "ES2023",
    "module": "ESNext",
    "moduleResolution": "bundler",
    "strict": true,
    "skipLibCheck": true,
    "noEmit": true
  },
  "include": ["src"]
}
`,
		".gitignore":   "node_modules\n.env\n.env.*\n!.env*.example\n.slsv\n",
		".env.example": "# Secret values for `secrets:` go in .env.local (local stage) or .env.<stage>.\n",
	}
}

// PackageManager is the one the user ran slsv through (npx, pnpm dlx, bunx, yarn dlx set
// npm_config_user_agent), else the first installed of pnpm, bun, yarn, else npm.
func PackageManager(userAgent string, installed func(string) bool) string {
	for _, pm := range []string{"pnpm", "bun", "yarn", "npm"} {
		if strings.HasPrefix(userAgent, pm+"/") {
			return pm
		}
	}
	for _, pm := range []string{"pnpm", "bun", "yarn"} {
		if installed(pm) {
			return pm
		}
	}
	return "npm"
}
