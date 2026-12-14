// Command slsv: one slsv.yml, run locally on Floci, deployed to the cloud with Pulumi.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"syscall"

	"github.com/vincentri/slsv/internal/config"
	"github.com/vincentri/slsv/internal/creds"
	"github.com/vincentri/slsv/internal/dev"
	"github.com/vincentri/slsv/internal/engine"
	"github.com/vincentri/slsv/internal/lint"
	"github.com/vincentri/slsv/internal/plugin"
	"github.com/vincentri/slsv/internal/scaffold"
)

// version is set at release time (-ldflags -X main.version, release.yml).
var version = "dev"

const usage = `usage:
  slsv init [--demo] [name]                     create an app (in ./name, or here)
  slsv setup                                    pre-download the engine and plugins (CI images)
  slsv dev [--once] [dir]                       run the app on Floci, reload on edits
  slsv logs [--stage s] [function] [dir]        stream function logs (default stage: local)
  slsv plan    --stage s [--json] [dir]         preview a cloud deploy
  slsv deploy  --stage s [--json] [--allow-delete] [dir]
  slsv destroy --stage s [--json] [--allow-delete] [dir]
  slsv rollback --stage s [--to build | --list] [--json] [dir]
                                                redeploy an earlier build's function code
  slsv lint [--stage s] [--json] [dir]
  slsv schema                                   JSON Schema of slsv.yml
  slsv version`

func main() {
	if plugin.Serving() { // the Pulumi engine runs this binary as slsv's own provider
		if err := plugin.Serve(version); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "help", "-h", "--help":
		fmt.Println(usage)
	case "version", "--version":
		fmt.Println(version)
	case "schema":
		os.Stdout.Write(config.JSONSchema())
	case "lint":
		os.Exit(runLint(os.Args[2:]))
	case "dev":
		os.Exit(runDev(os.Args[2:]))
	case "logs":
		os.Exit(runLogs(os.Args[2:]))
	case "init":
		os.Exit(runInit(os.Args[2:]))
	case "setup":
		if err := engine.Setup(context.Background(), os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case "plan", "deploy", "destroy", "rollback":
		os.Exit(runCloud(os.Args[1], os.Args[2:]))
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

var stageName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// runCloud runs plan, deploy or destroy against a cloud stage. With --json, progress goes to
// stderr and stdout carries one JSON result.
func runCloud(cmd string, args []string) int {
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	stage := fs.String("stage", "", "stage to target (e.g. staging, prod)")
	asJSON := fs.Bool("json", false, "print the result as JSON")
	allowDelete := fs.Bool("allow-delete", false, "allow deleting or replacing data stores (tables, buckets, databases, caches, queues)")
	to := fs.String("to", "", "rollback: the build to restore (default: the one before the latest)")
	list := fs.Bool("list", false, "rollback: list the kept builds, newest first")
	fs.Parse(args)
	dir := "."
	if fs.NArg() > 0 {
		dir = fs.Arg(0)
	}
	result := map[string]any{"ok": false}
	progress := io.Writer(os.Stdout)
	if *asJSON {
		progress = os.Stderr
	}
	fail := func(err error) int {
		if *asJSON {
			result["error"] = err.Error()
			json.NewEncoder(os.Stdout).Encode(result)
		} else {
			fmt.Fprintln(os.Stderr, err)
		}
		return 1
	}
	switch {
	case *stage == "":
		return fail(fmt.Errorf("%s needs --stage", cmd))
	case *stage == "local" && cmd != "destroy":
		return fail(errors.New("the local stage runs on Floci: use `slsv dev`"))
	case !stageName.MatchString(*stage):
		return fail(fmt.Errorf("stage %q: use lowercase letters, digits and dashes", *stage))
	}
	app, problems, ok := load(dir, *stage)
	if *asJSON {
		result["problems"] = append([]config.Problem{}, problems...)
	} else {
		printProblems(problems)
	}
	if !ok {
		return fail(errors.New("fix the problems above first"))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	engine.Ask = creds.Terminal()
	var err error
	switch cmd {
	case "plan":
		var changes []engine.Change
		changes, err = engine.Plan(ctx, app, dir, *stage, progress)
		result["changes"] = changes
	case "deploy":
		var out engine.Outputs
		out, err = engine.Deploy(ctx, app, dir, *stage, *allowDelete, progress)
		result["outputs"] = out
		if err == nil && !*asJSON {
			if out.APIURL != "" {
				fmt.Println("API ->", out.APIURL)
			}
			for name, url := range out.Sites {
				fmt.Printf("%s -> %s\n", name, url)
			}
		}
	case "destroy":
		err = engine.Destroy(ctx, app, dir, *stage, *allowDelete, progress)
	case "rollback":
		if *list {
			var ids []string
			ids, err = engine.Builds(ctx, app, *stage)
			result["builds"] = append([]string{}, ids...)
			if err == nil && !*asJSON {
				for _, id := range ids {
					fmt.Println(id)
				}
			}
			break
		}
		var out engine.Outputs
		out, err = engine.Rollback(ctx, app, dir, *stage, *to, progress)
		result["outputs"] = out
	}
	if err != nil {
		return fail(err)
	}
	result["ok"] = true
	if *asJSON {
		json.NewEncoder(os.Stdout).Encode(result)
	}
	return 0
}

// runInit scaffolds an app and installs its dependencies with the user's package manager.
func runInit(args []string) int {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	demo := fs.Bool("demo", false, "scaffold the full demo app (API, queue, jobs, database, cache, site)")
	fs.Parse(args)
	dir, name := ".", ""
	if fs.NArg() > 0 {
		name = fs.Arg(0)
		dir = name
	} else if wd, err := os.Getwd(); err == nil {
		name = filepath.Base(wd)
	}
	if !stageName.MatchString(name) {
		fmt.Fprintf(os.Stderr, "app name %q: use lowercase letters, digits and dashes, starting with a letter\n", name)
		return 1
	}
	pm := scaffold.PackageManager(os.Getenv("npm_config_user_agent"), func(c string) bool { _, err := exec.LookPath(c); return err == nil })
	if err := scaffold.Init(dir, name, *demo, pm); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	folders := []string{dir}
	if *demo {
		folders = append(folders, filepath.Join(dir, "frontend"))
	}
	for _, f := range folders {
		if pm == "yarn" {
			// Yarn Berry defaults to Plug'n'Play (no node_modules, which bundling needs) and treats
			// a nested folder as part of the parent project unless it has its own lockfile.
			os.WriteFile(filepath.Join(f, ".yarnrc.yml"), []byte("nodeLinker: node-modules\n"), 0o644)
			if _, err := os.Stat(filepath.Join(f, "yarn.lock")); err != nil {
				os.WriteFile(filepath.Join(f, "yarn.lock"), nil, 0o644)
			}
		}
		fmt.Printf("%s install (%s)\n", pm, f)
		cmd := exec.Command(pm, "install")
		cmd.Dir, cmd.Stdout, cmd.Stderr = f, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(os.Stderr, "warning: %s install failed in %s: %v (run it yourself)\n", pm, f, err)
		}
	}
	fmt.Printf("\nCreated %s. Next:\n", name)
	if dir != "." {
		fmt.Printf("  cd %s\n", dir)
	}
	fmt.Println("  slsv dev        # runs everything on Floci (see README: start Floci)")
	return 0
}

// runLogs streams local function logs: `slsv logs [function] [dir]`.
func runLogs(args []string) int {
	fs := flag.NewFlagSet("logs", flag.ExitOnError)
	stage := fs.String("stage", "local", "stage whose logs to stream")
	fs.Parse(args)
	fn, dir := "", "."
	if fs.NArg() > 0 {
		fn = fs.Arg(0)
	}
	if fs.NArg() > 1 {
		dir = fs.Arg(1)
	}
	app, problems, ok := load(dir, *stage)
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
	if err := dev.Logs(ctx, app, *stage, fn, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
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
