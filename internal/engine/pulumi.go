package engine

import (
	"context"
	"fmt"
	"io"
	"runtime/debug"
	"slices"
	"strings"
	"sync"

	"github.com/pulumi/pulumi/sdk/v3/go/auto"
)

var (
	cliMu sync.Mutex
	cli   auto.PulumiCommand
)

// pulumiCLI is the Pulumi CLI slsv drives: the version matching its Go SDK, installed under
// ~/.pulumi/versions/<v> on first use, so users never install Pulumi themselves. A failed
// install isn't remembered: the next call retries.
func pulumiCLI(ctx context.Context) (auto.PulumiCommand, error) {
	cliMu.Lock()
	defer cliMu.Unlock()
	if cli == nil {
		cmd, err := auto.InstallPulumiCommand(ctx, nil)
		if err != nil {
			return nil, fmt.Errorf("installing the Pulumi engine: %w", err)
		}
		cli = cmd
	}
	return cli, nil
}

// plugins are the Pulumi providers slsv's programs use, at the versions compiled in.
var plugins = map[string]string{
	"aws":        "github.com/pulumi/pulumi-aws/sdk/v7",
	"cloudflare": "github.com/pulumi/pulumi-cloudflare/sdk/v6",
}

// Setup downloads everything a first deploy would: the Pulumi engine and provider plugins,
// so CI images and first runs don't pay for it mid-deploy.
func Setup(ctx context.Context, w io.Writer) error {
	cmd, err := pulumiCLI(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintln(w, "pulumi", cmd.Version())
	ws, err := auto.NewLocalWorkspace(ctx, auto.Pulumi(cmd))
	if err != nil {
		return err
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return fmt.Errorf("no build info: can't tell which plugin versions this slsv uses")
	}
	for _, name := range sortedKeys(plugins) {
		i := slices.IndexFunc(info.Deps, func(m *debug.Module) bool { return m.Path == plugins[name] })
		if i < 0 {
			return fmt.Errorf("plugin %s: %s isn't in this build; update engine.plugins", name, plugins[name])
		}
		dep := info.Deps[i]
		if dep.Replace != nil {
			dep = dep.Replace
		}
		fmt.Fprintf(w, "plugin %s %s\n", name, dep.Version)
		if err := ws.InstallPlugin(ctx, name, strings.TrimPrefix(dep.Version, "v")); err != nil {
			return fmt.Errorf("plugin %s: %w", name, err)
		}
	}
	return nil
}
