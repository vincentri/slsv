package config

import (
	"strings"
	"testing"
)

func TestMinimalAppParsesWithoutProblems(t *testing.T) {
	yaml := `
app: shop
provider: aws
functions:
  api:
    handler: src/api.handler
    runtime: node22
`
	app, problems := Parse([]byte(yaml))
	if len(problems) != 0 {
		t.Fatalf("expected no problems, got %v", problems)
	}
	if app.Name != "shop" || app.Provider != "aws" {
		t.Fatalf("got app %+v", app)
	}
	if app.Functions["api"].Handler != "src/api.handler" {
		t.Fatalf("got functions %+v", app.Functions)
	}
}

func TestMissingProviderIsAProblem(t *testing.T) {
	_, problems := Parse([]byte("app: shop\n"))
	assertProblem(t, problems, "provider", "required")
}

func assertProblem(t *testing.T, problems []Problem, path, phrase string) {
	t.Helper()
	for _, p := range problems {
		if p.Path == path && strings.Contains(p.Message, phrase) {
			return
		}
	}
	t.Fatalf("expected problem at %q containing %q, got %+v", path, phrase, problems)
}

func TestUnknownProviderIsAProblem(t *testing.T) {
	_, problems := Parse([]byte("app: shop\nprovider: gcp\n"))
	assertProblem(t, problems, "provider", `unknown provider "gcp"`)
}

func TestUnknownKeyIsReportedAtItsPath(t *testing.T) {
	yaml := `
app: shop
provider: aws
functions:
  api:
    handler: src/api.handler
    hanlder: typo
fucntions: {}
`
	_, problems := Parse([]byte(yaml))
	assertProblem(t, problems, "fucntions", "unknown field")
	assertProblem(t, problems, "functions.api.hanlder", "unknown field")
}

func TestFunctionRuntimeMustBeKnown(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
functions:
  api:
    handler: src/api.handler
    runtime: nodejs22
`))
	assertProblem(t, problems, "functions.api.runtime", `unknown runtime "nodejs22"`)
}

func TestFunctionHandlerIsRequired(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
functions:
  api:
    runtime: node22
`))
	assertProblem(t, problems, "functions.api.handler", "required")
}

func TestProblemsAreSortedByPath(t *testing.T) {
	yaml := `
app: shop
provider: aws
functions:
  c: { runtime: x }
  a: { runtime: x }
  b: { runtime: x }
`
	for range 20 {
		_, problems := Parse([]byte(yaml))
		var paths []string
		for _, p := range problems {
			paths = append(paths, p.Path)
		}
		want := "functions.a.handler functions.a.runtime functions.b.handler functions.b.runtime functions.c.handler functions.c.runtime"
		if got := strings.Join(paths, " "); got != want {
			t.Fatalf("got  %s\nwant %s", got, want)
		}
	}
}

func TestFunctionTimeoutAndMemoryMustBeInRange(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
functions:
  api: { handler: src/api.handler, timeout: 901, memory: 64 }
`))
	assertProblem(t, problems, "functions.api.timeout", "between 1 and 900")
	assertProblem(t, problems, "functions.api.memory", "between 128 and 10240")
}

func TestWrongTypeIsReportedAtItsPath(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
functions:
  api:
    handler: src/api.handler
    timeout: soon
`))
	assertProblem(t, problems, "functions.api.timeout", "cannot unmarshal")
}

func TestHttpRouteNeedsValidMethodAndPath(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
functions:
  api:
    handler: src/api.handler
    http:
      - { method: FETCH, path: /orders }
      - { method: GET, path: orders }
`))
	assertProblem(t, problems, "functions.api.http[0].method", `unknown method "FETCH"`)
	assertProblem(t, problems, "functions.api.http[1].path", "must start with /")
}

func TestUnknownKeyInsideListIsReportedAtItsPath(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
functions:
  api:
    handler: src/api.handler
    http:
      - { methd: GET, method: GET, path: /orders }
`))
	assertProblem(t, problems, "functions.api.http[0].methd", "unknown field")
}

func TestQueueTriggerConcurrencyMustBeInRange(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
functions:
  worker:
    handler: src/worker.handler
    queue: { name: orders, concurrency: 1 }
`))
	assertProblem(t, problems, "functions.worker.queue.concurrency", "between 2 and 1000")
}

func TestUploadTriggerEventsMustBeKnown(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
functions:
  thumbs:
    handler: src/thumbs.handler
    upload: { bucket: images, suffix: .jpg, events: [created, renamed] }
`))
	assertProblem(t, problems, "functions.thumbs.upload.events[1]", `unknown event "renamed"`)
}

func TestScheduleMustBeRateOrCron(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
functions:
  nightly: { handler: src/n.handler, schedule: "every 5 minutes" }
  ok1: { handler: src/n.handler, runtime: node22, schedule: "rate(5 minutes)" }
  ok2: { handler: src/n.handler, runtime: node22, schedule: "cron(0 3 * * ? *)" }
`))
	assertProblem(t, problems, "functions.nightly.schedule", "rate(...) or cron(...)")
	for _, p := range problems {
		if strings.HasPrefix(p.Path, "functions.ok") {
			t.Fatalf("unexpected problem %+v", p)
		}
	}
}

func TestFunctionAwsBlockHoldsAwsOnlySettings(t *testing.T) {
	app, problems := Parse([]byte(`
app: shop
provider: aws
functions:
  api:
    handler: src/api.handler
    aws: { architecture: sparc, reservedConcurrency: 5, timeout: 3 }
`))
	assertProblem(t, problems, "functions.api.aws.architecture", `unknown architecture "sparc"`)
	assertProblem(t, problems, "functions.api.aws.timeout", "unknown field")
	if rc := app.Functions["api"].AWS.ReservedConcurrency; rc == nil || *rc != 5 {
		t.Fatalf("reservedConcurrency not parsed: %+v", app.Functions["api"].AWS)
	}
}

func TestQueueSettings(t *testing.T) {
	app, problems := Parse([]byte(`
app: shop
provider: aws
queues:
  orders: { fifo: true, dlq: true, maxReceiveCount: 0 }
  emails: { dlq: emails-dead, aws: { visibilityTimeout: 60 } }
`))
	assertProblem(t, problems, "queues.orders.maxReceiveCount", "between 1 and 1000")
	if len(problems) != 1 {
		t.Fatalf("expected only the maxReceiveCount problem, got %+v", problems)
	}
	if q := app.Queues["orders"]; !q.FIFO || !q.DLQ.Enabled || q.DLQ.Name != "" {
		t.Fatalf("orders: %+v", q)
	}
	if q := app.Queues["emails"]; q.DLQ.Name != "emails-dead" || *q.AWS.VisibilityTimeout != 60 {
		t.Fatalf("emails: %+v", q)
	}
}

func TestReferencesMustNameDeclaredResources(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
queues:
  orders: {}
functions:
  worker: { handler: src/w.handler, queue: { name: ordrs } }
  thumbs: { handler: src/t.handler, upload: { bucket: imgs } }
`))
	assertProblem(t, problems, "functions.worker.queue.name", `queue "ordrs" is not declared in queues`)
	assertProblem(t, problems, "functions.thumbs.upload.bucket", `bucket "imgs" is not declared in buckets`)
}

func TestFunctionRuntimeIsRequired(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
functions:
  api: { handler: src/api.handler }
`))
	assertProblem(t, problems, "functions.api.runtime", "required")
}

func TestDatabaseTypeAndKeys(t *testing.T) {
	app, problems := Parse([]byte(`
app: shop
provider: aws
databases:
  main: { type: postgres, seed: db/seed.sql, aws: { instanceClass: db.t4g.micro } }
  items: { type: dynamodb, partitionKey: { name: id, type: X } }
  carts: { type: dynamodb }
  logs: { type: mongo }
  blank: {}
`))
	assertProblem(t, problems, "databases.items.partitionKey.type", `unknown key type "X"`)
	assertProblem(t, problems, "databases.carts.partitionKey", "required for dynamodb")
	assertProblem(t, problems, "databases.logs.type", `unknown database type "mongo"`)
	assertProblem(t, problems, "databases.blank.type", "required")
	if db := app.Databases["main"]; db.Seed != "db/seed.sql" || db.AWS.InstanceClass != "db.t4g.micro" {
		t.Fatalf("main: %+v", db)
	}
}

func TestCacheTypeAndNodes(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
caches:
  sessions: { type: memcached }
  hot: { type: valkey, aws: { nodes: 9, nodeType: cache.t4g.micro } }
`))
	assertProblem(t, problems, "caches.sessions.type", `unknown cache type "memcached"`)
	assertProblem(t, problems, "caches.hot.aws.nodes", "between 1 and 5")
	if len(problems) != 2 {
		t.Fatalf("got %+v", problems)
	}
}

func TestProviderMustHostTheResourceKind(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: vercel
queues:
  orders: {}
caches:
  sessions: { type: redis, provider: neon }
  ok: { type: redis, provider: upstash }
databases:
  legacy: { type: mysql, provider: neon }
  main: { type: postgres, provider: neon }
  bogus: { type: postgres, provider: gcp }
`))
	assertProblem(t, problems, "queues.orders", "vercel cannot host queues")
	assertProblem(t, problems, "caches.sessions.provider", "neon cannot host caches")
	assertProblem(t, problems, "databases.legacy.provider", "neon cannot host mysql")
	assertProblem(t, problems, "databases.bogus.provider", `unknown provider "gcp"`)
	for _, p := range problems {
		if p.Path == "caches.ok.provider" || p.Path == "databases.main.provider" {
			t.Fatalf("unexpected %+v", p)
		}
	}
}

func TestBucketSettingsParse(t *testing.T) {
	app, problems := Parse([]byte(`
app: shop
provider: aws
buckets:
  avatars: { public: true, cors: ["https://shop.example"] }
`))
	if len(problems) != 0 || !app.Buckets["avatars"].Public || app.Buckets["avatars"].CORS[0] != "https://shop.example" {
		t.Fatalf("problems %+v, buckets %+v", problems, app.Buckets)
	}
}

func TestWorkerCpuAndMemoryMustFitTheGrid(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
workers:
  odd: { image: ./w, cpu: 300 }
  tight: { image: ./w, cpu: 1024, memory: 1024 }
  fine: { image: ./w, cpu: 512, memory: 2048, env: { MODE: batch }, aws: { architecture: arm64 } }
  noimage: { cpu: 256 }
`))
	assertProblem(t, problems, "workers.odd.cpu", "cpu 300 is not a Fargate size")
	assertProblem(t, problems, "workers.tight.memory", "cpu 1024 allows memory 2048-8192 MB in 1024 MB steps")
	assertProblem(t, problems, "workers.noimage.image", "required")
	for _, p := range problems {
		if strings.HasPrefix(p.Path, "workers.fine") {
			t.Fatalf("unexpected %+v", p)
		}
	}
}

func TestSitesDependOnTheirProvider(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
sites:
  landing: { path: ./landing, build: npm run build }
  web: { path: ./web, provider: vercel, output: out, aws: { cloudfront: true } }
  docs: { build: npm run build, output: dist, aws: { cloudfront: true, cacheTtl: 60 } }
  ok: { path: ./ok, provider: vercel, domain: app.shop.example, env: { NEXT_PUBLIC_X: "1" }, dev: pnpm dev }
`))
	assertProblem(t, problems, "sites.landing.output", "required for aws sites")
	assertProblem(t, problems, "sites.web.output", "vercel builds the site itself")
	assertProblem(t, problems, "sites.web.aws", "only for aws sites")
	assertProblem(t, problems, "sites.docs.path", "required")
	for _, p := range problems {
		if strings.HasPrefix(p.Path, "sites.ok") {
			t.Fatalf("unexpected %+v", p)
		}
	}
}

func TestApiSettings(t *testing.T) {
	app, problems := Parse([]byte(`
app: shop
provider: aws
functions:
  api: { handler: src/api.handler, runtime: node22, env: { LOG: debug } }
api:
  domain: api.shop.example
  basePath: v1
  cors: { origins: ["https://shop.example"], credentials: true }
  auth: { function: authorizr, ttl: 300 }
  aws: { certArn: "arn:aws:acm:x", identitySource: ["$request.header.Authorization"] }
`))
	assertProblem(t, problems, "api.auth.function", `function "authorizr" is not declared in functions`)
	assertProblem(t, problems, "api.basePath", "must start with /")
	if app.API.CORS.Origins[0] != "https://shop.example" || app.Functions["api"].Env["LOG"] != "debug" {
		t.Fatalf("api %+v", app.API)
	}
}

func TestTopLevelSettings(t *testing.T) {
	app, problems := Parse([]byte(`
app: My_Shop
provider: aws
secrets: [STRIPE_KEY]
tags: { team: core }
logRetentionDays: 10
`))
	assertProblem(t, problems, "app", "lowercase letters, digits and dashes")
	assertProblem(t, problems, "logRetentionDays", "not a CloudWatch retention")
	if app.Secrets[0] != "STRIPE_KEY" || app.Tags["team"] != "core" {
		t.Fatalf("%+v", app)
	}
	_, problems = Parse([]byte("provider: aws\n"))
	assertProblem(t, problems, "app", "required")
}

func TestHandlerMustNameFileAndExport(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
functions:
  api: { handler: src/api, runtime: node22 }
`))
	assertProblem(t, problems, "functions.api.handler", "<file>.<export>")
}

func TestResourceNamesMustNotCollideInTheEnvContract(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
queues:
  order-items: {}
  order_items: {}
`))
	assertProblem(t, problems, "queues.order_items", "QUEUE_ORDER_ITEMS")
}

func TestOnAndEventPatternAreExclusive(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
functions:
  f: { handler: src/f.handler, runtime: node22, on: order.placed, aws: { eventPattern: { source: [stripe] } } }
`))
	assertProblem(t, problems, "functions.f.aws.eventPattern", "combined with `on`")
}

func TestBasePathNeedsADomain(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
api: { basePath: /v1 }
`))
	assertProblem(t, problems, "api.basePath", "needs api.domain")
}

func TestSiteNamesAreBucketSafe(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
sites:
  Web_App: { path: web, build: "true", output: dist }
`))
	assertProblem(t, problems, "sites.Web_App", "lowercase")
}

func TestWorkerNamesAndVPCs(t *testing.T) {
	_, problems := Parse([]byte(`
app: shop
provider: aws
workers:
  Clipper: { image: ./w }
  ok: { image: ./w, aws: { vpc: { assignPublicIp: false } } }
`))
	assertProblem(t, problems, "workers.Clipper", "lowercase")
	assertProblem(t, problems, "workers.ok.aws.vpc.subnets", "at least one subnet")
}

func TestSiteBucketPrefixIsReserved(t *testing.T) {
	_, problems := Parse([]byte("app: shop\nprovider: aws\nbuckets:\n  site-web: {}\n"))
	assertProblem(t, problems, "buckets.site-web", "reserved for sites")
}
