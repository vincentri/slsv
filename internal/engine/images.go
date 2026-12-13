package engine

import (
	"bytes"
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/vincentri/slsv/internal/config"
)

// buildWorkers builds every worker's image and returns their local image ids. Local tasks
// run on this machine's docker, so they use its architecture; cloud tasks use aws.architecture
// (default arm64), which must match the task definition or Fargate fails with "exec format error".
func buildWorkers(app config.App, dir, stage string) (map[string]string, error) {
	out := map[string]string{}
	for _, name := range sortedKeys(app.Workers) {
		w := app.Workers[name]
		context := filepath.Join(dir, w.Image)
		if _, err := os.Stat(filepath.Join(context, "Dockerfile")); err != nil {
			return nil, fmt.Errorf("workers.%s.image: no Dockerfile in %s", name, context)
		}
		arch := map[string]string{"arm64": "arm64", "x86_64": "amd64"}[cmp.Or(w.AWS.Architecture, "arm64")]
		if stage == "local" {
			arch = runtime.GOARCH
		}
		args := []string{"build", "--platform", "linux/" + arch, "-q", context}
		id, err := docker(nil, args...)
		if err != nil && strings.Contains(err.Error(), "buildx") {
			// ponytail: docker CLIs without the buildx plugin (some lightweight runtimes) fall
			// back to the legacy builder, which still honours --platform.
			id, err = dockerEnv([]string{"DOCKER_BUILDKIT=0"}, nil, args...)
		}
		if err != nil {
			return nil, fmt.Errorf("workers.%s: docker build: %w", name, err)
		}
		out[name] = id
	}
	return out, nil
}

// dockerPush tags a built image as ref and pushes it.
func dockerPush(image, ref string, login RegistryLogin) error {
	if _, err := docker(strings.NewReader(login.Password), "login", "-u", login.User, "--password-stdin", login.Registry); err != nil {
		return fmt.Errorf("docker login %s: %w", login.Registry, err)
	}
	if _, err := docker(nil, "tag", image, ref); err != nil {
		return err
	}
	if _, err := docker(nil, "push", "-q", ref); err != nil {
		return fmt.Errorf("docker push %s: %w", ref, err)
	}
	return nil
}

func docker(stdin *strings.Reader, args ...string) (string, error) {
	return dockerEnv(nil, stdin, args...)
}

func dockerEnv(env []string, stdin *strings.Reader, args ...string) (string, error) {
	cmd := exec.Command("docker", args...)
	cmd.Env = append(os.Environ(), env...)
	if stdin != nil {
		cmd.Stdin = stdin
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}
