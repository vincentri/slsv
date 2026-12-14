// Package lint checks that slsv.yml matches the project's code and the target stage.
package lint

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/vincentri/slsv/internal/config"
)

// Check reports every mismatch between the parsed app, the code in dir, and the stage.
// It expects an app that config.Parse accepted without problems.
func Check(app config.App, dir, stage string) []config.Problem {
	var ps []config.Problem
	for name, fn := range app.Functions {
		path := "functions." + name + ".handler"
		dot := strings.LastIndex(fn.Handler, ".")
		if dot < 1 {
			continue // config.Parse reports it
		}
		file, export := fn.Handler[:dot]+".ts", fn.Handler[dot+1:]
		src, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			ps = append(ps, config.Problem{Path: path, Message: file + " not found"})
			continue
		}
		if !exports(string(src), export) {
			ps = append(ps, config.Problem{Path: path, Message: fmt.Sprintf("%s does not export %s", file, export)})
		}
	}
	for name, db := range app.Databases {
		for key, p := range map[string]string{"seed": db.Seed, "migrations": db.Migrations} {
			if _, err := os.Stat(filepath.Join(dir, p)); p != "" && err != nil {
				ps = append(ps, config.Problem{Path: "databases." + name + "." + key, Message: p + " not found"})
			}
		}
	}
	sdkProblems, used := checkSDKCalls(app, dir)
	ps = append(ps, sdkProblems...)
	ps = append(ps, unused(app, used)...)
	ps = append(ps, typecheck(dir)...)
	if stage != "local" {
		ps = append(ps, awsNativeUnreachable(app, stage)...)
		for name := range app.Sites {
			if b := app.Name + "-" + stage + "-site-" + name; len(b) > 63 {
				ps = append(ps, config.Problem{Path: "sites." + name, Message: fmt.Sprintf("bucket name %s is longer than S3's 63 characters", b),
					Hint: "shorten the app, stage or site name"})
			}
		}
		if app.AWS.Region == "" {
			ps = append(ps, config.Problem{Path: "aws.region", Message: fmt.Sprintf("stage %s needs an AWS region", stage),
				Hint: "set aws.region (e.g. under stages." + stage + ".aws) so every deploy targets the same region and state"})
		}
	}
	return config.Finish(ps)
}

// awsNativeUnreachable rejects RDS and ElastiCache outside the local stage: functions run
// outside a VPC and can't reach them (ADR 0004).
func awsNativeUnreachable(app config.App, stage string) []config.Problem {
	var ps []config.Problem
	add := func(path, what, hint string) {
		ps = append(ps, config.Problem{
			Path:    path + ".provider",
			Message: fmt.Sprintf("functions can't reach an AWS-hosted %s on stage %q (no VPC)", what, stage),
			Hint:    hint,
		})
	}
	for name, db := range app.Databases {
		if cmp.Or(db.Provider, app.Provider) == "aws" && db.Type != "dynamodb" {
			hint := "use `provider: neon`, or put a connection string in `secrets:`"
			if db.Type == "mysql" {
				hint = "put a hosted MySQL connection string in `secrets:`"
			}
			add("databases."+name, db.Type, hint)
		}
	}
	for name, c := range app.Caches {
		if cmp.Or(c.Provider, app.Provider) == "aws" {
			add("caches."+name, c.Type, "use `provider: upstash`, or put a connection string in `secrets:`")
		}
	}
	return ps
}

var exportBlock = regexp.MustCompile(`export\s*\{([^}]*)\}`)

// exports reports whether src has a top-level export named name.
// ponytail: regex, not a parser; `export * from` re-exports and computed exports slip
// through. Fine for handler files; switch to esbuild's metafile exports if that bites.
func exports(src, name string) bool {
	q := regexp.QuoteMeta(name)
	if regexp.MustCompile(`export\s+(async\s+)?(function|const|let|var|class)\s+` + q + `\b`).MatchString(src) {
		return true
	}
	for _, m := range exportBlock.FindAllStringSubmatch(src, -1) {
		for _, item := range strings.Split(m[1], ",") {
			parts := strings.Fields(item)
			if len(parts) > 0 && parts[len(parts)-1] == name {
				return true
			}
		}
	}
	return false
}
