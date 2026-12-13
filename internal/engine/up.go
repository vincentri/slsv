package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/pulumi/pulumi/sdk/v3/go/auto"
	"github.com/pulumi/pulumi/sdk/v3/go/auto/events"
	"github.com/pulumi/pulumi/sdk/v3/go/auto/optdestroy"
	"github.com/pulumi/pulumi/sdk/v3/go/auto/optup"
	"github.com/pulumi/pulumi/sdk/v3/go/common/tokens"
	"github.com/pulumi/pulumi/sdk/v3/go/common/workspace"
	"github.com/vincentri/slsv/internal/build"
	"github.com/vincentri/slsv/internal/config"
)

// Outputs are what a deployed stage exposes.
type Outputs struct {
	APIURL string
}

// Up bundles every function in dir and deploys app to stage, streaming progress to w.
func Up(ctx context.Context, app config.App, dir, stage string, w io.Writer) (Outputs, error) {
	for _, s := range notDeployedYet(app) {
		fmt.Fprintf(w, "warning: %s isn't deployed yet\n", s)
	}
	artifacts, err := bundleAll(app, dir)
	if err != nil {
		return Outputs{}, err
	}
	secrets, err := secretValues(app, dir, stage)
	if err != nil {
		return Outputs{}, err
	}
	s, err := stack(ctx, app, dir, stage, Inputs{Artifacts: artifacts, Secrets: secrets, ContainerIP: containerIP})
	if err != nil {
		return Outputs{}, err
	}
	ch, done := make(chan events.EngineEvent), make(chan map[string]bool, 1)
	go createdSQL(ch, done)
	res, upErr := s.Up(ctx, optup.ProgressStreams(w), optup.EventStreams(ch))
	var created map[string]bool
	select {
	case created = <-done:
	case <-time.After(5 * time.Second): // Pulumi never opened the event stream (e.g. stack locked)
	}
	// Seed even when a later resource failed: next run sees the database as unchanged and
	// would never seed it.
	if err := seed(app, dir, created); err != nil {
		return Outputs{}, errors.Join(upErr, err)
	}
	if upErr != nil {
		return Outputs{}, upErr
	}
	out := Outputs{}
	if v, ok := res.Outputs["apiUrl"]; ok {
		out.APIURL, _ = v.Value.(string)
	}
	return out, nil
}

// notDeployedYet lists declared sections the engine doesn't build yet.
func notDeployedYet(app config.App) []string {
	var out []string
	if len(app.Workers) > 0 {
		out = append(out, "workers (SLSV-17)")
	}
	if len(app.Sites) > 0 {
		out = append(out, "sites (SLSV-16)")
	}
	if app.API != nil {
		out = append(out, "api settings: domain, basePath, cors, auth (SLSV-15)")
	}
	return out
}

// Destroy deletes every resource of app on stage.
func Destroy(ctx context.Context, app config.App, dir, stage string, w io.Writer) error {
	s, err := stack(ctx, app, dir, stage, Inputs{})
	if err != nil {
		return err
	}
	_, err = s.Destroy(ctx, optdestroy.ProgressStreams(w))
	return err
}

// bundleAll writes each function's zip under <dir>/.slsv/build and returns their paths.
func bundleAll(app config.App, dir string) (map[string]string, error) {
	out := filepath.Join(dir, ".slsv", "build")
	if err := os.MkdirAll(out, 0o755); err != nil {
		return nil, err
	}
	paths := map[string]string{}
	for name, fn := range app.Functions {
		a, err := build.Bundle(dir, fn.Handler, len(fn.HTTP) > 0)
		if err != nil {
			return nil, fmt.Errorf("function %s: %w", name, err)
		}
		p := filepath.Join(out, name+".zip")
		if err := os.WriteFile(p, a.Zip, 0o644); err != nil {
			return nil, err
		}
		paths[name] = p
	}
	return paths, nil
}

// stack opens the Pulumi stack for app/stage. The local stage keeps state in
// <dir>/.slsv/state; other stages get their S3 backend in SLSV-15.
// ponytail: fixed passphrase — local state holds no real secrets (Floci uses test creds).
func stack(ctx context.Context, app config.App, dir, stage string, in Inputs) (auto.Stack, error) {
	if stage != "local" {
		return auto.Stack{}, fmt.Errorf("stage %q: only the local stage is supported yet", stage)
	}
	state := filepath.Join(dir, ".slsv", "state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		return auto.Stack{}, err
	}
	env := map[string]string{"PULUMI_BACKEND_URL": "file://" + state, "PULUMI_CONFIG_PASSPHRASE": "slsv-local"}
	proj := workspace.Project{Name: tokens.PackageName("slsv-" + app.Name), Runtime: workspace.NewProjectRuntimeInfo("go", nil)}
	return auto.UpsertStackInlineSource(ctx, stage, proj.Name.String(), Program(app, stage, in),
		auto.Project(proj), auto.EnvVars(env))
}
