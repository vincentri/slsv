package lint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vincentri/slsv/internal/config"
)

// project writes files into a temp dir and parses its slsv.yml.
func project(t *testing.T, files map[string]string) (config.App, string) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	app, problems := config.Parse([]byte(files["slsv.yml"]))
	if len(problems) != 0 {
		t.Fatalf("fixture slsv.yml has problems: %+v", problems)
	}
	return app, dir
}

func assertProblem(t *testing.T, problems []config.Problem, path, phrase string) {
	t.Helper()
	for _, p := range problems {
		if p.Path == path && strings.Contains(p.Message, phrase) {
			return
		}
	}
	t.Fatalf("expected problem at %q containing %q, got %+v", path, phrase, problems)
}

func errorsOnly(problems []config.Problem) []config.Problem {
	var out []config.Problem
	for _, p := range problems {
		if p.Severity == config.Error {
			out = append(out, p)
		}
	}
	return out
}

func TestHandlerFileMustExist(t *testing.T) {
	app, dir := project(t, map[string]string{
		"slsv.yml": `
app: shop
provider: aws
functions:
  api: { handler: src/api.handler, runtime: node22 }
`,
	})
	assertProblem(t, Check(app, dir, "local"), "functions.api.handler", "src/api.ts not found")
}

func TestHandlerFileMustExportTheHandler(t *testing.T) {
	yml := `
app: shop
provider: aws
functions:
  a: { handler: src/a.handler, runtime: node22 }
  b: { handler: src/b.handler, runtime: node22 }
  c: { handler: src/c.handler, runtime: node22 }
  d: { handler: src/d.handler, runtime: node22 }
`
	app, dir := project(t, map[string]string{
		"slsv.yml": yml,
		"src/a.ts": "export const handlr = async () => {}\n",
		"src/b.ts": "export async function handler() {}\n",
		"src/c.ts": "const run = async () => {}\nexport { run as handler }\n",
		"src/d.ts": "export const handler = 1\n",
	})
	problems := Check(app, dir, "local")
	assertProblem(t, problems, "functions.a.handler", "src/a.ts does not export handler")
	if len(problems) != 1 {
		t.Fatalf("only a should fail, got %+v", problems)
	}
}

func TestSdkCallsMustNameDeclaredResources(t *testing.T) {
	app, dir := project(t, map[string]string{
		"slsv.yml": `
app: shop
provider: aws
functions:
  api: { handler: src/api.handler, runtime: node22 }
queues:
  orders: {}
databases:
  items: { type: dynamodb, partitionKey: { name: id, type: S } }
  main: { type: postgres }
`,
		"src/api.ts": `import { queue, db, sql as pg } from "@slsv/sdk";
export const handler = async () => {
  await queue("orders").send({});
  await queue("ordrs").send({});
  await db("main").get("x");
  await pg("main").select();
};
`,
		"src/other.ts":            `const queue = (n: string) => n; queue("not-sdk");`,
		"node_modules/x/index.ts": `import { queue } from "@slsv/sdk"; queue("ignored");`,
		"src/api.test.ts":         `import { queue } from "@slsv/sdk"; queue("ignored");`,
	})
	problems := errorsOnly(Check(app, dir, "local"))
	assertProblem(t, problems, "src/api.ts:4", `no queue "ordrs" in slsv.yml`)
	assertProblem(t, problems, "src/api.ts:5", `no dynamodb database "main" in slsv.yml`)
	if len(problems) != 2 {
		t.Fatalf("got %+v", problems)
	}
}

func TestSdkCallsThroughANamedWrapperAreChecked(t *testing.T) {
	app, dir := project(t, map[string]string{
		"slsv.yml": `
app: shop
provider: aws
secrets: [STRIPE_KEY]
`,
		"src/keys.ts": `import { secret } from "@slsv/sdk";
async function loadSecret(name: string) {
  return secret(name);
}
export const a = loadSecret("STRIPE_KEY");
export const b = loadSecret("STRIPE_KYE");
`,
	})
	problems := Check(app, dir, "local")
	assertProblem(t, problems, "src/keys.ts:6", `no secret "STRIPE_KYE" in slsv.yml`)
	if len(problems) != 1 {
		t.Fatalf("got %+v", problems)
	}
}

func TestAwsNativeSqlAndCachesAreLocalOnly(t *testing.T) {
	app, dir := project(t, map[string]string{
		"slsv.yml": `
app: shop
provider: aws
databases:
  main: { type: postgres }
  legacy: { type: mysql }
  hosted: { type: postgres, provider: neon }
  items: { type: dynamodb, partitionKey: { name: id, type: S } }
caches:
  sessions: { type: valkey }
  hot: { type: redis, provider: upstash }
aws: { region: eu-west-1 }
`,
	})
	if p := errorsOnly(Check(app, dir, "local")); len(p) != 0 {
		t.Fatalf("local stage should allow everything, got %+v", p)
	}
	problems := errorsOnly(Check(app, dir, "prod"))
	assertProblem(t, problems, "databases.main.provider", "can't reach")
	assertProblem(t, problems, "databases.legacy.provider", "can't reach")
	assertProblem(t, problems, "caches.sessions.provider", "can't reach")
	if len(problems) != 3 {
		t.Fatalf("got %+v", problems)
	}
}

func TestDeclaredButUnusedResourcesAreWarnings(t *testing.T) {
	app, dir := project(t, map[string]string{
		"slsv.yml": `
app: shop
provider: aws
functions:
  api: { handler: src/api.handler, runtime: node22 }
  thumbs: { handler: src/api.handler, runtime: node22, upload: { bucket: images } }
  worker: { handler: src/api.handler, runtime: node22, queue: { name: jobs } }
queues:
  jobs: {}
  orphan: {}
buckets:
  images: {}
secrets: [STRIPE_KEY, OLD_KEY]
`,
		"src/api.ts": `export const handler = async () => process.env.STRIPE_KEY;`,
	})
	problems := Check(app, dir, "local")
	var warned []string
	for _, p := range problems {
		if p.Severity != config.Warning {
			t.Fatalf("expected only warnings, got %+v", p)
		}
		warned = append(warned, p.Path)
	}
	if strings.Join(warned, " ") != "queues.orphan secrets.OLD_KEY" {
		t.Fatalf("warned about %v", warned)
	}
}

func TestTypeErrorsFromTheAppsOwnTscAreProblems(t *testing.T) {
	app, dir := project(t, map[string]string{
		"slsv.yml":              "app: shop\nprovider: aws\n",
		"tsconfig.json":         "{}",
		"node_modules/.bin/tsc": "#!/bin/sh\necho 'src/api.ts(3,7): error TS2304: Cannot find name gettt.'\nexit 2\n",
	})
	os.Chmod(filepath.Join(dir, "node_modules/.bin/tsc"), 0o755)
	assertProblem(t, Check(app, dir, "local"), "typecheck", "Cannot find name gettt")

	app, dir = project(t, map[string]string{"slsv.yml": "app: shop\nprovider: aws\n"})
	if p := Check(app, dir, "local"); len(p) != 0 {
		t.Fatalf("no tsconfig: typecheck must be skipped, got %+v", p)
	}
}

func TestCloudStagesNeedAnAWSRegion(t *testing.T) {
	app, dir := project(t, map[string]string{"slsv.yml": "app: shop\nprovider: aws\n"})
	if p := errorsOnly(Check(app, dir, "local")); len(p) != 0 {
		t.Fatalf("local runs on Floci, no region needed: %+v", p)
	}
	assertProblem(t, errorsOnly(Check(app, dir, "prod")), "aws.region", "region")
}

func TestSiteBucketNamesFitS3(t *testing.T) {
	app, dir := project(t, map[string]string{"slsv.yml": `
app: a-rather-long-application-name
provider: aws
aws: { region: eu-west-1 }
sites:
  marketing-website: { path: web, build: "true", output: dist }
`})
	assertProblem(t, errorsOnly(Check(app, dir, "production")), "sites.marketing-website", "63")
}
