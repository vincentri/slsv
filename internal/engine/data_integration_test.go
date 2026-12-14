//go:build integration

package engine

import (
	"context"
	"fmt"
	"github.com/vincentri/slsv/internal/plugin/fakeapi"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vincentri/slsv/internal/config"
)

// sdkDir is the Node SDK in this repo, linked into fixture apps as node_modules/@slsv/sdk.
var sdkDir, _ = filepath.Abs("../../sdks/node")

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
	t.Cleanup(func() { Destroy(ctx, app, dir, "local", true, io.Discard) })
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
	if err := exec.Command("cp", "-R", "../../templates/demo/.", dir).Run(); err != nil {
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

// A cloud stage, pointed at Floci through AWS_ENDPOINT_URL: exercises the S3 state backend,
// the SSM passphrase and the real-AWS provider path without an AWS account.
func TestCloudStageStateLivesInItsAccount(t *testing.T) {
	if _, err := http.Get(FlociURL); err != nil {
		t.Skip("Floci not running on :4566")
	}
	t.Setenv("AWS_ENDPOINT_URL", FlociURL)
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_REGION", "eu-west-3") // must be ignored: slsv.yml pins the region
	t.Setenv("AWS_PROFILE", "")
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "src"), 0o755)
	os.WriteFile(filepath.Join(dir, "src/api.ts"), []byte(`export const handler = async () => ({ statusCode: 200, body: "ok" });`), 0o644)
	app, problems := config.ParseStage([]byte(`
app: itcloud
provider: aws
aws: { region: us-east-1 }
queues:
  jobs: {}
buckets:
  files: {}
functions:
  api: { handler: src/api.handler, runtime: node22, http: [{ method: GET, path: /health }] }
`), "staging")
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	ctx := context.Background()
	out, err := Deploy(ctx, app, dir, "staging", false, os.Stdout)
	if err != nil {
		t.Fatal(err)
	}
	if out.APIURL == "" {
		t.Error("no API URL")
	}
	if _, err := os.Stat(filepath.Join(dir, ".slsv", "state")); err == nil {
		t.Error("cloud stage state must not be local")
	}
	resp, err := http.Get(FlociURL + "/slsv-itcloud-000000000000-us-east-1/.pulumi/stacks/slsv-itcloud/staging.json")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("state not in the app's bucket: %v %v", err, resp)
	}
	withoutQueue := app
	withoutQueue.Queues = nil
	if _, err := Deploy(ctx, withoutQueue, dir, "staging", false, io.Discard); err == nil || !strings.Contains(err.Error(), "jobs") {
		t.Errorf("dropping a queue must need --allow-delete, got %v", err)
	}
	if err := Destroy(ctx, app, dir, "staging", false, io.Discard); err == nil || !strings.Contains(err.Error(), "--allow-delete") {
		t.Errorf("destroy must need --allow-delete, got %v", err)
	}
	if _, err := Deploy(ctx, withoutQueue, dir, "staging", true, io.Discard); err != nil {
		t.Fatalf("--allow-delete must drop the queue: %v", err)
	}
	put, _ := http.NewRequest("PUT", FlociURL+"/itcloud-staging-files/a.txt", strings.NewReader("data"))
	if resp, err := http.DefaultClient.Do(put); err != nil || resp.StatusCode != 200 {
		t.Fatalf("put object: %v %v", err, resp)
	}
	if err := Destroy(ctx, withoutQueue, dir, "staging", true, io.Discard); err != nil {
		t.Fatalf("destroy --allow-delete with a non-empty bucket: %v", err)
	}
}

func TestAuthorizerAndCorsOnFloci(t *testing.T) {
	dir := t.TempDir()
	for n, b := range map[string]string{
		"slsv.yml": `
app: itauth
provider: aws
api:
  cors: { origins: ["https://shop.com"] }
  auth: { function: gate, ttl: 0 }
functions:
  api:
    handler: src/api.handler
    runtime: node22
    http:
      - { method: GET, path: /secret }
      - { method: GET, path: /open, auth: false }
  gate: { handler: src/gate.handler, runtime: node22 }
`,
		"src/api.ts":  `export const handler = async () => ({ statusCode: 200, body: "in" });`,
		"src/gate.ts": `export const handler = async (e: any) => ({ isAuthorized: e.headers?.authorization === "letmein" });`,
	} {
		p := filepath.Join(dir, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(b), 0o644)
	}
	out := deploy(t, dir)
	status := func(path, token string) int {
		req, _ := http.NewRequest("GET", out.APIURL+path, nil)
		if token != "" {
			req.Header.Set("Authorization", token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	poll(t, out.APIURL+"/open", "in")
	if got := status("/secret", ""); got != 401 && got != 403 {
		t.Errorf("no token: %d", got)
	}
	if got := status("/secret", "nope"); got != 403 {
		t.Errorf("bad token: %d", got)
	}
	if got := status("/secret", "letmein"); got != 200 {
		t.Errorf("good token: %d", got)
	}
}

func TestStaticSitePublishesToItsBucket(t *testing.T) {
	if _, err := http.Get(FlociURL); err != nil {
		t.Skip("Floci not running on :4566")
	}
	t.Setenv("AWS_ENDPOINT_URL", FlociURL)
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_PROFILE", "")
	dir := t.TempDir()
	write := func(n, b string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, n)), 0o755)
		os.WriteFile(filepath.Join(dir, n), []byte(b), 0o644)
	}
	write("src/api.ts", `export const handler = async () => ({ statusCode: 200, body: "ok" });`)
	// The build proves env injection: it writes the API URL it was given into the page.
	write("web/build.sh", `rm -rf dist && mkdir -p dist/assets && printf '<h1>%s %s</h1>' "$VITE_SLSV_API_URL" "$GREETING" > dist/index.html && echo 'x' > dist/assets/$ASSET`)
	app, problems := config.ParseStage([]byte(`
app: itsite
provider: aws
aws: { region: us-east-1 }
functions:
  api: { handler: src/api.handler, runtime: node22, http: [{ method: GET, path: /x }] }
sites:
  web: { path: web, build: sh build.sh, output: dist, env: { GREETING: hello } }
`), "staging")
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	ctx := context.Background()
	t.Cleanup(func() { Destroy(ctx, app, dir, "staging", true, io.Discard) })
	get := func(key string) (int, string, string) {
		resp, err := http.Get(FlociURL + "/itsite-staging-site-web/" + key)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Content-Type"), string(b)
	}

	t.Setenv("ASSET", "a.js")
	out, err := Deploy(ctx, app, dir, "staging", false, os.Stdout)
	if err != nil {
		t.Fatal(err)
	}
	if out.Sites["web"] == "" {
		t.Errorf("no site URL: %+v", out)
	}
	code, typ, body := get("index.html")
	if code != 200 || !strings.HasPrefix(typ, "text/html") || !strings.Contains(body, out.APIURL) || !strings.Contains(body, "hello") {
		t.Fatalf("index.html: %d %q %q (api %s)", code, typ, body, out.APIURL)
	}
	if code, typ, _ := get("assets/a.js"); code != 200 || !strings.Contains(typ, "javascript") {
		t.Errorf("assets/a.js: %d %q", code, typ)
	}

	t.Setenv("ASSET", "b.js") // the next build no longer has a.js
	if _, err := Deploy(ctx, app, dir, "staging", false, io.Discard); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := get("assets/a.js"); code != 404 {
		t.Errorf("stale a.js should be deleted, got %d", code)
	}
	if code, _, _ := get("assets/b.js"); code != 200 {
		t.Errorf("b.js: %d", code)
	}
}

// A function starts a worker; the worker writes its payload to a bucket through the env
// contract (BUCKET_OUT, AWS_ENDPOINT_URL).
func TestWorkerRunsOnFloci(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("docker not installed")
	}
	dir := t.TempDir()
	for n, b := range map[string]string{
		"slsv.yml": `
app: itworker
provider: aws
buckets:
  out: {}
workers:
  echo: { image: worker }
functions:
  api: { handler: src/api.handler, runtime: node22, http: [{ method: GET, path: /run }] }
`,
		"src/api.ts":        `import { worker } from "@slsv/sdk"; export const handler = async () => ({ statusCode: 200, body: JSON.stringify(await worker("echo").run({ hello: "from-worker" })) });`,
		"worker/Dockerfile": "FROM curlimages/curl:8.11.1\nCMD [\"sh\", \"-c\", \"curl -sf -X PUT --data \\\"$SLSV_PAYLOAD\\\" \\\"$AWS_ENDPOINT_URL/$BUCKET_OUT/job.json\\\"\"]\n",
	} {
		p := filepath.Join(dir, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(b), 0o644)
	}
	linkSDK(t, dir)
	out := deploy(t, dir)
	poll(t, out.APIURL+"/run", "jobId")
	poll(t, FlociURL+"/itworker-local-out/job.json", "from-worker")
}

// A Lambda reaches the local Postgres and MySQL through DATABASE_<NAME>: the env contract
// must name an address reachable from inside the Lambda container, not the host's.
func TestLambdaQueriesLocalSQL(t *testing.T) {
	dir := t.TempDir()
	for n, b := range map[string]string{
		"slsv.yml": `
app: itsql
provider: aws
databases:
  pg: { type: postgres }
  my: { type: mysql }
functions:
  api:
    handler: src/api.handler
    runtime: node22
    timeout: 30
    http: [{ method: GET, path: /sql }]
`,
		"src/api.ts": `import { sql, sqlExpr } from "@slsv/sdk";
export const handler = async () => {
  const pg: any = await sql("pg").execute(sqlExpr` + "`select 40 + 2 as n`" + `);
  const my: any = await sql("my").execute(sqlExpr` + "`select 40 + 2 as n`" + `);
  return { statusCode: 200, body: JSON.stringify({ pg: pg.rows[0].n, my: my[0][0].n }) };
};`,
	} {
		p := filepath.Join(dir, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(b), 0o644)
	}
	linkSDK(t, dir)
	out := deploy(t, dir)
	poll(t, out.APIURL+"/sql", `{"pg":42,"my":42}`)
}

// emit() reaches `on:` subscribers of the same stage, never another stage's.
func TestEventsStayInTheirStage(t *testing.T) {
	dir := t.TempDir()
	for n, b := range map[string]string{
		"slsv.yml": `
app: itev
provider: aws
buckets:
  seen: {}
functions:
  api: { handler: src/api.handler, runtime: node22, http: [{ method: GET, path: /emit }] }
  listener: { handler: src/listener.handler, runtime: node22, on: order.placed }
`,
		"src/api.ts": `import { emit } from "@slsv/sdk";
export const handler = async () => {
  await emit("order.placed", { id: "mine" });
  await emit("order.placed", { id: "theirs" }, { source: "itev.prod" }); // another stage of this app
  return { statusCode: 200, body: "ok" };
};`,
		"src/listener.ts": `import { storage } from "@slsv/sdk";
export const handler = async (e: any) => { await storage("seen").put(e.detail.id, e.source); };`,
	} {
		p := filepath.Join(dir, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(b), 0o644)
	}
	linkSDK(t, dir)
	out := deploy(t, dir)
	poll(t, out.APIURL+"/emit", "ok")
	poll(t, FlociURL+"/itev-local-seen/mine", "itev.local")
	time.Sleep(5 * time.Second) // give a leaked event time to land
	if r, err := http.Get(FlociURL + "/itev-local-seen/theirs"); err == nil && r.StatusCode == 200 {
		t.Error("the local stage received prod's event")
	}
}

// Rollback redeploys the previous build's function code without rebuilding it.
func TestRollbackRestoresThePreviousBuild(t *testing.T) {
	if _, err := http.Get(FlociURL); err != nil {
		t.Skip("Floci not running on :4566")
	}
	t.Setenv("AWS_ENDPOINT_URL", FlociURL)
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_PROFILE", "")
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "src"), 0o755)
	src := filepath.Join(dir, "src/api.ts")
	app, _ := config.ParseStage([]byte(`
app: itroll
provider: aws
aws: { region: us-east-1 }
functions:
  api: { handler: src/api.handler, runtime: node22, http: [{ method: GET, path: /v }] }
`), "staging")
	ctx := context.Background()
	Destroy(ctx, app, dir, "staging", true, io.Discard) // leftovers of an interrupted run
	for _, v := range []string{"v1", "v2"} {
		os.WriteFile(src, []byte(`export const handler = async () => ({ statusCode: 200, body: "`+v+`" });`), 0o644)
		out, err := Deploy(ctx, app, dir, "staging", false, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		poll(t, onFloci(out.APIURL)+"/v", v)
	}
	builds, err := Builds(ctx, app, "staging")
	if err != nil || len(builds) != 2 {
		t.Fatalf("builds %v %v", builds, err)
	}
	os.Remove(src) // a rollback never rebuilds: the source is gone
	out, err := Rollback(ctx, app, dir, "staging", "", os.Stdout)
	if err != nil {
		t.Fatal(err)
	}
	poll(t, onFloci(out.APIURL)+"/v", "v1")
	if _, err := Rollback(ctx, app, dir, "staging", "nope", io.Discard); err == nil {
		t.Error("an unknown build must fail")
	}
	if err := Destroy(ctx, app, dir, "staging", true, io.Discard); err != nil {
		t.Fatal(err)
	}
	if builds, err := Builds(ctx, app, "staging"); err != nil || len(builds) != 0 {
		t.Errorf("destroy must remove the builds: %v %v", builds, err)
	}
}

// onFloci turns a cloud stage's real API URL (https://<id>.execute-api...) into Floci's.
func onFloci(apiURL string) string {
	id := strings.SplitN(strings.TrimPrefix(apiURL, "https://"), ".", 2)[0]
	return FlociURL + "/execute-api/" + id + "/$default"
}

// Migrations apply in filename order, each exactly once, on Postgres and MySQL; drizzle-kit's
// statement-breakpoint markers are accepted.
func TestMigrationsApplyOnce(t *testing.T) {
	dir := t.TempDir()
	for n, b := range map[string]string{
		"slsv.yml": `
app: itmig
provider: aws
databases:
  pg: { type: postgres, migrations: ./drizzle }
  my: { type: mysql, migrations: ./drizzle }
functions:
  api:
    handler: src/api.handler
    runtime: node22
    timeout: 30
    http: [{ method: GET, path: /n }]
`,
		"drizzle/0000_init.sql":      "CREATE TABLE t (n int);\n--> statement-breakpoint\nINSERT INTO t VALUES (1);\n",
		"drizzle/0001_more.sql":      "INSERT INTO t VALUES (10);\n",
		"drizzle/meta/_journal.json": "{}",
		"src/api.ts": `import { sql, sqlExpr } from "@slsv/sdk";
export const handler = async () => {
  const pg: any = await sql("pg").execute(sqlExpr` + "`select sum(n)::int as n from t`" + `);
  const my: any = await sql("my").execute(sqlExpr` + "`select cast(sum(n) as signed) as n from t`" + `);
  return { statusCode: 200, body: JSON.stringify({ pg: pg.rows[0].n, my: Number(my[0][0].n) }) };
};`,
	} {
		p := filepath.Join(dir, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(b), 0o644)
	}
	linkSDK(t, dir)
	out := deploy(t, dir)
	poll(t, out.APIURL+"/n", `{"pg":11,"my":11}`)
	// A new migration applies on the next deploy; the old ones don't run again.
	os.WriteFile(filepath.Join(dir, "drizzle/0002_again.sql"), []byte("INSERT INTO t VALUES (100);\n"), 0o644)
	out = deploy(t, dir)
	poll(t, out.APIURL+"/n", `{"pg":111,"my":111}`)
}

// A cloud stage runs Neon and Upstash through slsv's own provider plugin and hands their URLs
// to functions; destroy deletes them. Fake provider APIs, Floci for AWS.
func TestNeonAndUpstashOnACloudStage(t *testing.T) {
	if _, err := http.Get(FlociURL); err != nil {
		t.Skip("Floci not running on :4566")
	}
	f := &fakeapi.Server{}
	srv := httptest.NewServer(f)
	defer srv.Close()
	for k, v := range map[string]string{"AWS_ENDPOINT_URL": FlociURL, "AWS_ACCESS_KEY_ID": "test", "AWS_SECRET_ACCESS_KEY": "test", "AWS_PROFILE": "",
		"NEON_API_KEY": "nkey", "SLSV_NEON_API": srv.URL + "/neon", "UPSTASH_TOKEN": "me@example.com:ukey", "SLSV_UPSTASH_API": srv.URL + "/upstash"} {
		t.Setenv(k, v)
	}
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "src"), 0o755)
	os.WriteFile(filepath.Join(dir, "src/api.ts"), []byte(`export const handler = async () => ({ statusCode: 200, body: process.env.DATABASE_ORDERS + " " + process.env.REDIS_CACHE });`), 0o644)
	app, problems := config.ParseStage([]byte(`
app: shop
provider: aws
aws: { region: us-east-1 }
databases:
  orders: { type: postgres, provider: neon }
caches:
  cache: { type: valkey, provider: upstash }
functions:
  api: { handler: src/api.handler, runtime: node22, http: [{ method: GET, path: /urls }] }
`), "staging")
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	ctx := context.Background()
	Destroy(ctx, app, dir, "staging", true, io.Discard) // leftovers of an interrupted run
	out, err := Deploy(ctx, app, dir, "staging", false, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	poll(t, onFloci(out.APIURL)+"/urls", "postgresql://slsv:pw@ep-x-pooler.neon.tech/orders rediss://default:pw@fun-cat-1234.upstash.io:6379")
	if err := Destroy(ctx, app, dir, "staging", false, io.Discard); err == nil {
		t.Error("destroying Neon and Upstash data needs --allow-delete")
	}
	if err := Destroy(ctx, app, dir, "staging", true, io.Discard); err != nil {
		t.Fatal(err)
	}
	calls := strings.Join(f.Calls(), "\n")
	for _, want := range []string{"DELETE /neon/projects/p1/branches/br-1", "DELETE /upstash/redis/database/db1"} {
		if !strings.Contains(calls, want) {
			t.Errorf("destroy didn't call %s:\n%s", want, calls)
		}
	}
}

// Cloud stages migrate Neon over a Postgres connection string. A throwaway postgres:16
// container with a published port stands in for Neon (Floci's databases have none).
func TestPostgresURLRunnerMigrates(t *testing.T) {
	id, err := docker(nil, "run", "-d", "--rm", "-e", "POSTGRES_PASSWORD=pw", "-p", "127.0.0.1::5432", "postgres:16-alpine")
	if err != nil {
		t.Skip("docker unavailable: ", err)
	}
	t.Cleanup(func() { docker(nil, "rm", "-f", id) })
	port, err := docker(nil, "port", id, "5432/tcp")
	if err != nil {
		t.Fatal(err)
	}
	url := postgresURL{context.Background(), fmt.Sprintf("postgres://postgres:pw@%s/postgres?sslmode=disable", strings.Split(port, "\n")[0])}
	for i := 0; ; i++ { // wait for postgres to accept connections
		if _, err := url.query("SELECT 1"); err == nil {
			break
		} else if i == 60 {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
	}
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "m"), 0o755)
	os.WriteFile(filepath.Join(dir, "m/0001.sql"), []byte("CREATE TABLE t (n int);\n--> statement-breakpoint\nINSERT INTO t VALUES (7);"), 0o644)
	app := config.App{Databases: map[string]config.Database{"pg": {Type: "postgres", Migrations: "./m"}}}
	for range 2 { // the second run applies nothing
		if err := migrate(app, dir, func(string) sqlRunner { return url }, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := url.query("SELECT n FROM t"); err != nil || got != "7" {
		t.Errorf("got %q %v", got, err)
	}
}
