package engine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pulumi/pulumi/sdk/v3/go/auto"
	"github.com/pulumi/pulumi/sdk/v3/go/auto/events"
	"github.com/pulumi/pulumi/sdk/v3/go/auto/optdestroy"
	"github.com/pulumi/pulumi/sdk/v3/go/auto/optpreview"
	"github.com/pulumi/pulumi/sdk/v3/go/auto/optup"
	"github.com/pulumi/pulumi/sdk/v3/go/common/tokens"
	"github.com/pulumi/pulumi/sdk/v3/go/common/workspace"
	"github.com/vincentri/slsv/internal/build"
	"github.com/vincentri/slsv/internal/config"
)

// Outputs are what a deployed stage exposes.
type Outputs struct {
	APIURL string            `json:"apiUrl,omitempty"`
	Sites  map[string]string `json:"sites,omitempty"` // site name -> URL
}

// Up bundles every function in dir and deploys app to stage, streaming progress to w.
// It's the local-stage path; cloud stages go through Deploy.
func Up(ctx context.Context, app config.App, dir, stage string, w io.Writer) (Outputs, error) {
	s, err := prepare(ctx, app, dir, stage, false, nil, w)
	if err != nil {
		return Outputs{}, err
	}
	out, _, err := up(ctx, s, app, dir, w)
	return out, err
}

func up(ctx context.Context, s auto.Stack, app config.App, dir string, w io.Writer) (Outputs, auto.OutputMap, error) {
	ch, done := make(chan events.EngineEvent), make(chan map[string]bool, 1)
	go createdSQL(ch, done)
	res, upErr := s.Up(ctx, optup.ProgressStreams(w), optup.EventStreams(ch))
	created, _ := receive(done)
	if upErr == nil { // migrations are tracked, so a failed update just applies them next run
		if err := migrate(app, dir, w); err != nil {
			return Outputs{}, nil, err
		}
	}
	// Seed even when a later resource failed: next run sees the database as unchanged and
	// would never seed it.
	if err := seed(app, dir, created); err != nil {
		return Outputs{}, nil, errors.Join(upErr, err)
	}
	if upErr != nil {
		return Outputs{}, nil, upErr
	}
	out := Outputs{Sites: map[string]string{}}
	out.APIURL, _ = res.Outputs["apiUrl"].Value.(string)
	for k, v := range res.Outputs {
		if name, ok := strings.CutSuffix(k, ".url"); ok {
			out.Sites[strings.TrimPrefix(name, "site-")], _ = v.Value.(string)
		}
	}
	return out, res.Outputs, nil
}

// Plan previews deploying app to stage and returns what would change.
func Plan(ctx context.Context, app config.App, dir, stage string, w io.Writer) ([]Change, error) {
	s, err := prepare(ctx, app, dir, stage, false, nil, w)
	if err != nil {
		return nil, err
	}
	return preview(ctx, s, w)
}

func preview(ctx context.Context, s auto.Stack, w io.Writer) ([]Change, error) {
	ch, done := make(chan events.EngineEvent), make(chan []Change, 1)
	go collectChanges(ch, done)
	_, err := s.Preview(ctx, optpreview.ProgressStreams(w), optpreview.EventStreams(ch))
	changes, ok := receive(done)
	if err == nil && !ok {
		err = errors.New("preview reported no changes list")
	}
	return changes, err
}

// Deploy deploys app to a cloud stage. Data stores are protected in Pulumi, so the engine
// itself refuses to delete or replace them unless allowDelete; the preview before it only
// turns that refusal into a readable list.
func Deploy(ctx context.Context, app config.App, dir, stage string, allowDelete bool, w io.Writer) (Outputs, error) {
	artifacts, err := bundleAll(app, dir)
	if err != nil {
		return Outputs{}, err
	}
	out, raw, err := deployCode(ctx, app, dir, stage, allowDelete, artifacts, w)
	if err != nil {
		return Outputs{}, err
	}
	if err := saveBuild(ctx, app, stage, artifacts); err != nil {
		fmt.Fprintf(w, "warning: deployed, but keeping this build for `slsv rollback` failed: %v\n", err)
	}
	return out, publishSites(ctx, app, dir, stage, out, raw, w)
}

// deployCode updates a cloud stage with the given function code, refusing data loss unless allowed.
func deployCode(ctx context.Context, app config.App, dir, stage string, allowDelete bool, artifacts map[string]string, w io.Writer) (Outputs, auto.OutputMap, error) {
	s, err := prepare(ctx, app, dir, stage, allowDelete, artifacts, w)
	if err != nil {
		return Outputs{}, nil, err
	}
	if allowDelete {
		if err := allowDataLoss(ctx, s); err != nil {
			return Outputs{}, nil, err
		}
	} else {
		changes, err := preview(ctx, s, w)
		if lossErr := CheckDataLoss(changes, false); lossErr != nil {
			return Outputs{}, nil, lossErr
		}
		if err != nil {
			return Outputs{}, nil, err
		}
	}
	return up(ctx, s, app, dir, w)
}

// prepare opens the stack with everything the program needs. artifacts are the functions'
// zips; nil bundles them from source.
func prepare(ctx context.Context, app config.App, dir, stage string, allowDelete bool, artifacts map[string]string, w io.Writer) (auto.Stack, error) {
	for _, s := range notDeployedYet(app) {
		fmt.Fprintf(w, "warning: %s isn't deployed yet\n", s)
	}
	if artifacts == nil {
		var err error
		if artifacts, err = bundleAll(app, dir); err != nil {
			return auto.Stack{}, err
		}
	}
	secrets, err := secretValues(app, dir, stage)
	if err != nil {
		return auto.Stack{}, err
	}
	images, err := buildWorkers(app, dir, stage)
	if err != nil {
		return auto.Stack{}, err
	}
	in := Inputs{Artifacts: artifacts, Secrets: secrets, ContainerIP: containerIP, AllowDelete: allowDelete,
		WorkerImages: images, Push: dockerPush}
	if stage != "local" {
		if err := domainInputs(ctx, app, stage, &in); err != nil {
			return auto.Stack{}, err
		}
	}
	return stack(ctx, app, dir, stage, in)
}

// allowDataLoss lifts protection from every resource in s's state and lets buckets be
// emptied on delete, so data stores the program dropped can actually be deleted.
func allowDataLoss(ctx context.Context, s auto.Stack) error {
	dep, err := s.Export(ctx)
	if err != nil {
		return err
	}
	var state map[string]any
	if err := json.Unmarshal(dep.Deployment, &state); err != nil {
		return err
	}
	resources, _ := state["resources"].([]any)
	for _, r := range resources {
		res, _ := r.(map[string]any)
		if res == nil {
			continue
		}
		delete(res, "protect")
		if res["type"] == "aws:s3/bucket:Bucket" {
			for _, k := range []string{"inputs", "outputs"} {
				if props, ok := res[k].(map[string]any); ok {
					props["forceDestroy"] = true
				}
			}
		}
	}
	if dep.Deployment, err = json.Marshal(state); err != nil {
		return err
	}
	return s.Import(ctx, dep)
}

// receive waits for an event collector's result. Pulumi closes the event stream only once it
// opened it, so give up after a short wait when it never did (e.g. the stack was locked).
func receive[T any](done <-chan T) (T, bool) {
	select {
	case v := <-done:
		return v, true
	case <-time.After(5 * time.Second):
		var zero T
		return zero, false
	}
}

func collectChanges(ch <-chan events.EngineEvent, done chan<- []Change) {
	var out []Change
	for e := range ch {
		if p := e.ResourcePreEvent; p != nil && p.Metadata.Op != "same" && !strings.HasPrefix(p.Metadata.Type, "pulumi:") {
			out = append(out, Change{Op: string(p.Metadata.Op), Type: p.Metadata.Type, Name: p.Metadata.URN[strings.LastIndex(p.Metadata.URN, "::")+2:]})
		}
	}
	done <- out
}

// notDeployedYet lists declared sections the engine doesn't build yet.
func notDeployedYet(app config.App) []string {
	var out []string
	for _, name := range sortedKeys(app.Sites) {
		if p := cmp.Or(app.Sites[name].Provider, app.Provider); p != "aws" {
			out = append(out, fmt.Sprintf("sites.%s on %s (SLSV-9)", name, p))
		}
	}
	return out
}

// Destroy deletes every resource of app on stage. Like Deploy, it refuses to delete data
// stores unless allowDelete.
func Destroy(ctx context.Context, app config.App, dir, stage string, allowDelete bool, w io.Writer) error {
	var in Inputs
	if stage != "local" {
		if err := domainInputs(ctx, app, stage, &in); err != nil { // DNS records need the current token
			return err
		}
	}
	s, err := stack(ctx, app, dir, stage, in)
	if err != nil {
		return err
	}
	if allowDelete {
		if err := allowDataLoss(ctx, s); err != nil {
			return err
		}
	} else if stage != "local" { // local data is disposable: Floci state, never protected
		// Protection makes the engine refuse anyway; the preview names what's protected.
		ch, done := make(chan events.EngineEvent), make(chan []Change, 1)
		go collectChanges(ch, done)
		_, err := s.PreviewDestroy(ctx, optdestroy.EventStreams(ch))
		changes, ok := receive(done)
		if lossErr := CheckDataLoss(changes, false); lossErr != nil {
			return lossErr
		}
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("destroy preview reported no changes list")
		}
	}
	if _, err = s.Destroy(ctx, optdestroy.ProgressStreams(w), optdestroy.Remove()); err != nil { // state goes too
		return err
	}
	if stage == "local" {
		return nil
	}
	return deleteBuilds(ctx, app, stage)
}

// bundleAll writes each function's zip under <dir>/.slsv/build and returns their paths.
func bundleAll(app config.App, dir string) (map[string]string, error) {
	dir, err := filepath.Abs(dir) // Pulumi runs the program from a temp dir
	if err != nil {
		return nil, err
	}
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
// <dir>/.slsv/state; cloud stages keep it in their AWS account (cloudState).
// ponytail: fixed local passphrase, since local state holds only Floci test values.
func stack(ctx context.Context, app config.App, dir, stage string, in Inputs) (auto.Stack, error) {
	env := map[string]string{}
	dir, err := filepath.Abs(dir) // Pulumi runs the program from a temp dir
	if err != nil {
		return auto.Stack{}, err
	}
	if stage == "local" {
		state := filepath.Join(dir, ".slsv", "state")
		if err := os.MkdirAll(state, 0o755); err != nil {
			return auto.Stack{}, err
		}
		env["PULUMI_BACKEND_URL"], env["PULUMI_CONFIG_PASSPHRASE"] = "file://"+state, "slsv-local"
	} else {
		c, err := cloudState(ctx, app)
		if err != nil {
			return auto.Stack{}, err
		}
		env, in.Region = c.env, c.region
		if in.CloudflareToken != "" {
			env["CLOUDFLARE_API_TOKEN"] = in.CloudflareToken
		}
	}
	proj := workspace.Project{Name: tokens.PackageName("slsv-" + app.Name), Runtime: workspace.NewProjectRuntimeInfo("go", nil)}
	cli, err := pulumiCLI(ctx)
	if err != nil {
		return auto.Stack{}, err
	}
	return auto.UpsertStackInlineSource(ctx, stage, proj.Name.String(), Program(app, stage, in),
		auto.Project(proj), auto.EnvVars(env), auto.Pulumi(cli))
}
