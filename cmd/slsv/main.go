// Command slsv. Being built up ticket by ticket under SLSV-8.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/vincentri/slsv/internal/config"
	"github.com/vincentri/slsv/internal/dev"
	"github.com/vincentri/slsv/internal/engine"
	"github.com/vincentri/slsv/internal/lint"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: slsv dev [--once] [dir] | slsv logs [function] [dir] | slsv lint [--stage s] [--json] [dir] | slsv schema")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "schema":
		os.Stdout.Write(config.JSONSchema())
	case "lint":
		os.Exit(runLint(os.Args[2:]))
	case "dev":
		os.Exit(runDev(os.Args[2:]))
	case "logs":
		os.Exit(runLogs(os.Args[2:]))
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		os.Exit(2)
	}
}

// runDev deploys the local stage to Floci and, unless --once, keeps it in sync with edits.
func runDev(args []string) int {
	fs := flag.NewFlagSet("dev", flag.ExitOnError)
	once := fs.Bool("once", false, "deploy to Floci once, without watching")
	fs.Parse(args)
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	if !*once {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		err := dev.Run(ctx, dir, func() (config.App, bool) {
			app, problems, ok := load(dir, "local")
			printProblems(problems)
			return app, ok
		}, os.Stdout)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	app, problems, ok := load(dir, "local")
	printProblems(problems)
	if !ok {
		return 1
	}
	out, err := engine.Up(context.Background(), app, dir, "local", os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if out.APIURL != "" {
		fmt.Println("API ->", out.APIURL)
	}
	return 0
}

// runLogs streams local function logs: `slsv logs [function] [dir]`.
func runLogs(args []string) int {
	fn, dir := "", "."
	if len(args) > 0 {
		fn = args[0]
	}
	if len(args) > 1 {
		dir = args[1]
	}
	app, problems, ok := load(dir, "local")
	printProblems(problems)
	if !ok {
		return 1
	}
	if _, declared := app.Functions[fn]; fn != "" && !declared {
		fmt.Fprintf(os.Stderr, "no function %q in slsv.yml\n", fn)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dev.Logs(ctx, app, fn, os.Stdout)
	return 0
}

// load parses slsv.yml in dir for stage and runs lint; ok is false when any problem is an error.
func load(dir, stage string) (config.App, []config.Problem, bool) {
	data, err := os.ReadFile(filepath.Join(dir, "slsv.yml"))
	if err != nil {
		return config.App{}, []config.Problem{{Path: "slsv.yml", Severity: config.Error, Message: err.Error()}}, false
	}
	app, problems := config.ParseStage(data, stage)
	if !hasErrors(problems) {
		problems = config.Finish(append(problems, lint.Check(app, dir, stage)...))
	}
	return app, problems, !hasErrors(problems)
}

func printProblems(problems []config.Problem) {
	for _, p := range problems {
		fmt.Printf("%-7s %s: %s\n", p.Severity, p.Path, p.Message)
		if p.Hint != "" {
			fmt.Printf("        hint: %s\n", p.Hint)
		}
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
	_, problems, _ := load(dir, *stage)
	if *asJSON {
		if problems == nil {
			problems = []config.Problem{}
		}
		json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": !hasErrors(problems), "problems": problems})
	} else {
		printProblems(problems)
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
