// Package dev is the `slsv dev` loop: deploy the local stage, then keep it in sync with edits.
package dev

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/vincentri/slsv/internal/config"
)

type action int

const (
	nothing  action = iota
	swap            // push new function code, no infra change
	redeploy        // slsv.yml or env values changed: full engine run
)

var envFile = regexp.MustCompile(`^\.env(\..+)?$`)

// classify decides what a batch of changed paths needs. Env values live in function config,
// not the code zip, so .env edits need a redeploy too.
func classify(app config.App, dir string, paths []string) action {
	out := nothing
	for _, p := range paths {
		base := filepath.Base(p)
		if filepath.Dir(p) == dir && (base == "slsv.yml" || envFile.MatchString(base)) {
			return redeploy
		}
		if inWorker(app, dir, p) || inMigrations(app, dir, p) {
			return redeploy // rebuild the image / apply the migration; hot swap only covers functions
		}
		if !ignored(app, dir, p) {
			out = swap
		}
	}
	return out
}

func inMigrations(app config.App, dir, p string) bool {
	for _, db := range app.Databases {
		if db.Migrations == "" {
			continue
		}
		if r, err := filepath.Rel(filepath.Join(dir, db.Migrations), p); err == nil && !strings.HasPrefix(r, "..") {
			return true
		}
	}
	return false
}

func inWorker(app config.App, dir, p string) bool {
	for _, w := range app.Workers {
		if r, err := filepath.Rel(filepath.Join(dir, w.Image), p); err == nil && !strings.HasPrefix(r, "..") {
			return true
		}
	}
	return false
}

// ignored is true for paths that never affect deployed functions: deps, VCS, slsv's own
// output, and sites (their dev server reloads them).
func ignored(app config.App, dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	if err != nil {
		return true
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		switch part {
		case "node_modules", ".git", ".slsv", "dist":
			return true
		}
	}
	for _, s := range app.Sites {
		root := filepath.Join(dir, s.Path)
		if root != dir { // a site at the project root shares it with functions
			if r, err := filepath.Rel(root, p); err == nil && !strings.HasPrefix(r, "..") {
				return true
			}
		}
	}
	return false
}
