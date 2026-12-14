// Package plugin is slsv's own Pulumi provider (package "slsv"): resources for providers whose
// Pulumi packages are deprecated or stale (Neon, Upstash; ADR 0002). The slsv binary serves it
// when started as pulumi-resource-slsv, which Dir puts on the engine's PATH.
package plugin

import (
	"context"
	"os"
	"path/filepath"

	"github.com/blang/semver"

	p "github.com/pulumi/pulumi-go-provider"
	"github.com/pulumi/pulumi-go-provider/infer"
)

// binary is the name the Pulumi engine runs a "slsv" resource plugin by.
const binary = "pulumi-resource-slsv"

// Serving is true when this process was started by the engine as the plugin.
func Serving() bool { return filepath.Base(os.Args[0]) == binary }

// Serve runs the provider until the engine disconnects. version is slsv's; builds without a
// release version (dev, tests) serve 0.0.0.
func Serve(version string) error {
	if _, err := semver.ParseTolerant(version); err != nil {
		version = "0.0.0"
	}
	prov, err := infer.NewProviderBuilder().
		WithResources(infer.Resource(&NeonDatabase{}), infer.Resource(&UpstashRedis{})).
		Build()
	if err != nil {
		return err
	}
	return p.RunProvider(context.Background(), "slsv", version, prov)
}

// Dir returns a directory holding pulumi-resource-slsv, a link to the running binary, for the
// project's plugins.providers (path) setting.
func Dir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "slsv-plugin-")
	if err != nil {
		return "", err
	}
	// ponytail: one temp dir per slsv process, never cleaned (a symlink, a few bytes).
	return dir, os.Symlink(exe, filepath.Join(dir, binary))
}
