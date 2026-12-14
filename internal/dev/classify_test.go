package dev

import (
	"testing"

	"github.com/vincentri/slsv/internal/config"
)

func TestClassify(t *testing.T) {
	app := config.App{Sites: map[string]config.Site{"web": {Path: "frontend"}}, Workers: map[string]config.Worker{"clip": {Image: "./worker"}},
		Databases: map[string]config.Database{"main": {Type: "postgres", Migrations: "./drizzle"}}}
	for _, c := range []struct {
		name  string
		paths []string
		want  action
	}{
		{"handler edit swaps code", []string{"/app/src/api.ts"}, swap},
		{"slsv.yml redeploys", []string{"/app/src/api.ts", "/app/slsv.yml"}, redeploy},
		{".env redeploys", []string{"/app/.env.local"}, redeploy},
		{"stage env redeploys", []string{"/app/.env.prod"}, redeploy},
		{"deps ignored", []string{"/app/node_modules/x/index.js"}, nothing},
		{"own output ignored", []string{"/app/.slsv/build/api.zip", "/app/.git/index"}, nothing},
		{"site has its own dev server", []string{"/app/frontend/src/App.tsx"}, nothing},
		{"envy source file is code", []string{"/app/src/.envy.ts"}, swap},
		{"worker edit rebuilds its image", []string{"/app/worker/main.py"}, redeploy},
		{"new migration applies", []string{"/app/drizzle/0003_x.sql"}, redeploy},
		{"nested .env is just a file", []string{"/app/src/.env"}, swap},
	} {
		if got := classify(app, "/app", c.paths); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSiteAtProjectRootIgnoresNothing(t *testing.T) {
	app := config.App{Sites: map[string]config.Site{"web": {Path: "."}}}
	if got := classify(app, "/app", []string{"/app/src/api.ts"}); got != swap {
		t.Errorf("source edit: got %v", got)
	}
	if got := classify(app, "/app", []string{"/app/slsv.yml"}); got != redeploy {
		t.Errorf("slsv.yml edit: got %v", got)
	}
}
