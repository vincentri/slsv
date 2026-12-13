// Command slsv. SLSV-7 scope: `lint` and `schema` only; the full CLI lands in SLSV-8.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/vincentri/slsv/internal/config"
	"github.com/vincentri/slsv/internal/lint"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: slsv lint [--stage s] [--json] [dir] | slsv schema")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "schema":
		os.Stdout.Write(config.JSONSchema())
	case "lint":
		os.Exit(runLint(os.Args[2:]))
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		os.Exit(2)
	}
}

func runLint(args []string) int {
	fs := flag.NewFlagSet("lint", flag.ExitOnError)
	stage := fs.String("stage", "local", "stage to check against")
	asJSON := fs.Bool("json", false, "print problems as JSON")
	fs.Parse(args)
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	data, err := os.ReadFile(filepath.Join(dir, "slsv.yml"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	app, problems := config.ParseStage(data, *stage)
	if !hasErrors(problems) {
		problems = config.Finish(append(problems, lint.Check(app, dir, *stage)...))
	}
	if *asJSON {
		if problems == nil {
			problems = []config.Problem{}
		}
		json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": !hasErrors(problems), "problems": problems})
	} else {
		for _, p := range problems {
			fmt.Printf("%-7s %s: %s\n", p.Severity, p.Path, p.Message)
			if p.Hint != "" {
				fmt.Printf("        hint: %s\n", p.Hint)
			}
		}
	}
	if hasErrors(problems) {
		return 1
	}
	return 0
}

func hasErrors(ps []config.Problem) bool {
	for _, p := range ps {
		if p.Severity == config.Error {
			return true
		}
	}
	return false
}
