//go:build integration

package engine

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vincentri/slsv/internal/config"
)

// sdkDir is the Node SDK in this repo, linked into fixture apps as node_modules/@slsv/sdk.
var sdkDir, _ = filepath.Abs("../../packages/sdk")

func linkSDK(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(sdkDir, "dist", "index.js")); err != nil {
		t.Skip("build the SDK first: pnpm --filter @slsv/sdk build")
	}
	os.MkdirAll(filepath.Join(dir, "node_modules", "@slsv"), 0o755)
	if err := os.Symlink(sdkDir, filepath.Join(dir, "node_modules", "@slsv", "sdk")); err != nil {
		t.Fatal(err)
	}
}

func deploy(t *testing.T, dir string) Outputs {
	t.Helper()
	if _, err := http.Get(FlociURL); err != nil {
		t.Skip("Floci not running on :4566")
	}
	data, _ := os.ReadFile(filepath.Join(dir, "slsv.yml"))
	app, problems := config.ParseStage(data, "local")
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	ctx := context.Background()
	t.Cleanup(func() { Destroy(ctx, app, dir, "local", io.Discard) })
	out, err := Up(ctx, app, dir, "local", os.Stdout)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// poll GETs url until the body contains want, or fails after ~90s.
func poll(t *testing.T, url, want string) {
	t.Helper()
	var last string
	for range 45 {
		if resp, err := http.Get(url); err == nil {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if last = string(b); strings.Contains(last, want) {
				return
			}
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("GET %s: want %q, last body %q", url, want, last)
}

func TestDataPathOnFloci(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"slsv.yml": `
app: itdata
provider: aws
databases:
  items: { type: dynamodb, partitionKey: { name: id, type: S } }
queues:
  jobs: {}
functions:
  api:
    handler: src/api.handler
    runtime: node22
    http:
      - method: GET
        path: /put/{id}
      - method: GET
        path: /get/{id}
      - method: GET
        path: /enqueue/{id}
  worker: { handler: src/worker.handler, runtime: node22, queue: { name: jobs } }
`,
		"src/api.ts": `import { db, queue } from "@slsv/sdk";
export const handler = async (e: any) => {
  const id = e.pathParameters.id;
  if (e.rawPath.includes("/put/")) { await db("items").put({ id, from: "api" }); return { statusCode: 200, body: "put" }; }
  if (e.rawPath.includes("/enqueue/")) { await queue("jobs").send({ id }); return { statusCode: 200, body: "queued" }; }
  const item = await db("items").get({ id });
  return { statusCode: 200, body: JSON.stringify(item ?? null) };
};`,
		"src/worker.ts": `import { db } from "@slsv/sdk";
export const handler = async (e: any) => {
  for (const r of e.Records) { const { id } = JSON.parse(r.body); await db("items").put({ id, from: "worker" }); }
};`,
	}
	for n, b := range files {
		p := filepath.Join(dir, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(b), 0o644)
	}
	linkSDK(t, dir)
	out := deploy(t, dir)

	poll(t, out.APIURL+"/put/a1", "put")
	poll(t, out.APIURL+"/get/a1", `"from":"api"`)
	poll(t, out.APIURL+"/enqueue/w1", "queued")
	poll(t, out.APIURL+"/get/w1", `"from":"worker"`)
}

func TestDemoAppDeploysToFloci(t *testing.T) {
	dir := t.TempDir()
	if err := exec.Command("cp", "-R", "../../packages/cli/templates/demo/.", dir).Run(); err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Join(dir, "node_modules"))
	linkSDK(t, dir)
	os.WriteFile(filepath.Join(dir, ".env.local"), []byte("WEBHOOK_SECRET=itest\n"), 0o644)
	out := deploy(t, dir)
	poll(t, out.APIURL+"/health", `"ok":true`)
	if err := execSQL("postgres", "analytics", "SELECT 1 FROM clicks LIMIT 0;"); err != nil {
		t.Fatalf("seed (schema.sql) didn't run: %v", err)
	}
}
