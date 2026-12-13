package dev

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"path/filepath"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/vincentri/slsv/internal/build"
	"github.com/vincentri/slsv/internal/config"
	"github.com/vincentri/slsv/internal/engine"
)

const stage = "local"

var floci = aws.Config{
	Region:       "us-east-1",
	Credentials:  credentials.NewStaticCredentialsProvider("test", "test", ""),
	BaseEndpoint: aws.String(engine.FlociURL),
}

// Logs streams a stage's function logs to w until ctx ends: one function, or all when
// function is empty. The local stage reads Floci, cloud stages their AWS account.
func Logs(ctx context.Context, app config.App, logStage, function string, w io.Writer) error {
	cfg := floci
	if logStage != stage {
		var err error
		if cfg, err = engine.AWSConfig(ctx, app); err != nil {
			return err
		}
	}
	functions := sortedKeys(app.Functions)
	if function != "" {
		functions = []string{function}
	}
	tail(ctx, cloudwatchlogs.NewFromConfig(cfg), "/aws/lambda/"+engine.Name(app, logStage, ""), functions, w)
	return nil
}

// Run deploys app to Floci, then keeps it in sync until ctx ends: source edits push new
// function code directly, slsv.yml and .env edits re-run the engine. Function logs stream
// to w. load parses and lints slsv.yml, printing any problems; ok is false on errors.
func Run(ctx context.Context, dir string, load func() (config.App, bool), w io.Writer) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	app, ok := load()
	if !ok {
		return errors.New("fix the problems above, then run `slsv dev` again")
	}
	apiURL, err := deploy(ctx, app, dir, w)
	if err != nil {
		return err
	}
	stopSites := startSites(app, dir, apiURL, w)
	defer stopSites()
	fns := lambda.NewFromConfig(floci)
	stopTail := startTail(ctx, app, w)

	// ponytail: the watch prunes with the startup app's sites; a site added mid-session is
	// watched until the next `slsv dev`, and classify still ignores its edits.
	initial := app
	changes, err := watch(ctx, dir, func(p string) bool { return ignored(initial, dir, p) }, w)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "\nWatching %s...\n", dir)
	swapped := map[string][32]byte{} // last code pushed by hotSwap since the last deploy
	pending := false                 // a config change hasn't deployed yet: keep retrying it
	for {
		select {
		case <-ctx.Done():
			return nil
		case paths := <-changes:
			todo := classify(app, dir, paths)
			if pending && todo != nothing {
				todo = redeploy
			}
			if todo == nothing {
				continue
			}
			next, ok := load()
			if !ok {
				pending = pending || todo == redeploy
				fmt.Fprintln(w, "NOT deployed: the previous version is still running. Fix the above to reload.")
				continue
			}
			if todo == swap {
				app = next
				hotSwap(ctx, fns, app, dir, swapped, w)
				continue
			}
			fmt.Fprintln(w, "\nConfig changed, redeploying...")
			if _, err := deploy(ctx, next, dir, w); err != nil {
				pending = true
				fmt.Fprintln(w, "deploy failed:", err)
				continue
			}
			pending = false
			clear(swapped)
			stopTail() // functions or the app name may have changed
			stopTail = startTail(ctx, next, w)
			app = next
		}
	}
}

func startTail(ctx context.Context, app config.App, w io.Writer) context.CancelFunc {
	ctx, cancel := context.WithCancel(ctx)
	go tail(ctx, cloudwatchlogs.NewFromConfig(floci), "/aws/lambda/"+engine.Name(app, stage, ""), sortedKeys(app.Functions), w)
	return cancel
}

func deploy(ctx context.Context, app config.App, dir string, w io.Writer) (apiURL string, err error) {
	out, err := engine.Up(ctx, app, dir, stage, w)
	if err != nil {
		return "", err
	}
	if out.APIURL != "" {
		fmt.Fprintln(w, "API ->", out.APIURL)
	}
	return out.APIURL, nil
}

// hotSwap rebundles every function and pushes the ones whose code changed.
// ponytail: rebundles all functions per edit; track each bundle's inputs if that gets slow.
func hotSwap(ctx context.Context, fns *lambda.Client, app config.App, dir string, last map[string][32]byte, w io.Writer) {
	for _, name := range sortedKeys(app.Functions) {
		fn := app.Functions[name]
		a, err := build.Bundle(dir, fn.Handler, len(fn.HTTP) > 0)
		if err != nil {
			fmt.Fprintf(w, "x %s: %v\n", name, err)
			continue
		}
		sum := sha256.Sum256(a.Zip)
		if last[name] == sum {
			continue
		}
		if _, err := fns.UpdateFunctionCode(ctx, &lambda.UpdateFunctionCodeInput{
			FunctionName: aws.String(engine.Name(app, stage, name)), ZipFile: a.Zip,
		}); err != nil {
			fmt.Fprintf(w, "x %s: %v\n", name, err)
			continue
		}
		last[name] = sum
		fmt.Fprintf(w, "updated %s\n", name)
	}
}
