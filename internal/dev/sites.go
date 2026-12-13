package dev

import (
	"bufio"
	"cmp"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/vincentri/slsv/internal/config"
	"github.com/vincentri/slsv/internal/engine"
)

// startSites runs every site's dev server (whatever its provider) with the local API URL in
// its env, prefixing its output with [site]. stop ends them all and waits until they exit.
// ponytail: started once per `slsv dev`; a site added mid-session starts on the next run.
func startSites(app config.App, dir, apiURL string, w io.Writer) (stop func()) {
	var stops []func()
	for _, name := range sortedKeys(app.Sites) {
		site := app.Sites[name]
		root := filepath.Join(dir, site.Path)
		command := cmp.Or(site.Dev, packageManager(dir, root)+" run dev")
		cmd := exec.Command("sh", "-c", command)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), engine.SiteEnv(site, apiURL)...)
		// Own process group, so stop reaches the whole tree, not just sh. Ctrl-C cancels slsv's
		// ctx, whose deferred stop ends them.
		// ponytail: a SIGKILLed or crashed slsv leaves them running; Linux could add Pdeathsig.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		pr, pw := io.Pipe()
		cmd.Stdout, cmd.Stderr = pw, pw
		if err := cmd.Start(); err != nil {
			fmt.Fprintf(w, "[%s] %s: %v\n", name, command, err)
			continue
		}
		fmt.Fprintf(w, "[%s] %s\n", name, command)
		go func() { // must read until EOF, or the dev server blocks writing its output
			r := bufio.NewReader(pr)
			for {
				line, err := r.ReadString('\n')
				if line != "" {
					fmt.Fprintf(w, "[%s] %s\n", name, strings.TrimRight(line, "\n"))
				}
				if err != nil {
					return
				}
			}
		}()
		exited, stopping := make(chan struct{}), make(chan struct{})
		go func() {
			err := cmd.Wait()
			pw.Close()
			select {
			case <-stopping:
			default:
				fmt.Fprintf(w, "[%s] dev server exited: %v\n", name, err)
			}
			close(exited)
		}()
		stops = append(stops, func() {
			close(stopping)
			syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
			select {
			case <-exited:
			case <-time.After(5 * time.Second):
				syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				<-exited
			}
		})
	}
	return func() {
		for _, s := range stops {
			s()
		}
	}
}

// packageManager picks the site's package manager from the nearest lockfile, looking in the
// site folder, then the app folder (monorepos keep one lockfile at the root).
func packageManager(appDir, siteDir string) string {
	for _, d := range []string{siteDir, appDir} {
		for _, pm := range []struct{ lock, name string }{
			{"pnpm-lock.yaml", "pnpm"}, {"yarn.lock", "yarn"}, {"bun.lock", "bun"}, {"bun.lockb", "bun"}, {"package-lock.json", "npm"},
		} {
			if _, err := os.Stat(filepath.Join(d, pm.lock)); err == nil {
				return pm.name
			}
		}
	}
	return "npm"
}
