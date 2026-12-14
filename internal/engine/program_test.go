package engine

import (
	"encoding/json"
	"fmt"
	"github.com/vincentri/slsv/internal/plugin"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/vincentri/slsv/internal/config"
)

// The Pulumi engine runs this test binary as slsv's provider plugin (Neon, Upstash), the same
// way it runs the slsv binary.
func TestMain(m *testing.M) {
	if plugin.Serving() {
		if err := plugin.Serve("test"); err != nil {
			panic(err)
		}
		return
	}
	os.Exit(m.Run())
}

// recorded is one resource the program registered.
type recorded struct {
	Type, Name string
	Inputs     resource.PropertyMap
	Protect    bool
}

type mocks struct {
	mu  sync.Mutex
	got []recorded
}

func (m *mocks) NewResource(a pulumi.MockResourceArgs) (string, resource.PropertyMap, error) {
	m.mu.Lock()
	m.got = append(m.got, recorded{a.TypeToken, a.Name, a.Inputs, a.RegisterRPC != nil && a.RegisterRPC.GetProtect()})
	m.mu.Unlock()
	out := a.Inputs.Copy()
	out["arn"] = resource.NewStringProperty("arn:aws:mock:::" + a.Name)
	if n, ok := a.Inputs["name"]; ok && n.IsString() {
		out["url"] = resource.NewStringProperty("http://localhost:4566/000000000000/" + n.StringValue())
	}
	out["address"] = resource.NewStringProperty("10.0.0.5")
	out["port"] = resource.NewNumberProperty(5432)
	out["primaryEndpointAddress"] = resource.NewStringProperty("10.0.0.6")
	out["apiEndpoint"] = resource.NewStringProperty("https://abc.execute-api.us-east-1.amazonaws.com")
	if strings.HasPrefix(a.TypeToken, "slsv:index:") {
		out["url"] = resource.NewStringProperty("secret-url-of-" + a.Name)
	}
	if a.TypeToken == "aws:acm/certificate:Certificate" {
		out["domainValidationOptions"] = resource.NewArrayProperty([]resource.PropertyValue{resource.NewObjectProperty(resource.PropertyMap{
			"resourceRecordName": resource.NewStringProperty("_x.api.shop.com."), "resourceRecordType": resource.NewStringProperty("CNAME"),
			"resourceRecordValue": resource.NewStringProperty("_y.acm-validations.aws."),
		})})
	}
	return a.Name + "-id", out, nil
}

func (m *mocks) Call(a pulumi.MockCallArgs) (resource.PropertyMap, error) {
	switch a.Token {
	case "aws:ec2/getVpc:getVpc":
		return resource.PropertyMap{"id": resource.NewStringProperty("vpc-default")}, nil
	case "aws:ec2/getSubnets:getSubnets":
		return resource.PropertyMap{"ids": resource.NewArrayProperty([]resource.PropertyValue{
			resource.NewStringProperty("subnet-a"), resource.NewStringProperty("subnet-b")})}, nil
	}
	return resource.PropertyMap{"accountId": resource.NewStringProperty("000000000000")}, nil
}

// run executes Program against mocks and returns every registered resource.
func run(t *testing.T, yml, stage string) []recorded {
	t.Helper()
	return runWith(t, yml, stage, false)
}

func runWith(t *testing.T, yml, stage string, allowDelete bool) []recorded {
	t.Helper()
	app, problems := config.ParseStage([]byte(yml), stage)
	if len(problems) != 0 {
		t.Fatalf("fixture: %+v", problems)
	}
	m := &mocks{}
	in := Inputs{Artifacts: map[string]string{}, Secrets: map[string]string{}, WorkerImages: map[string]string{},
		ContainerIP: func(name string) (string, error) { return "172.17.0.9", nil }, Region: "eu-west-1", AllowDelete: allowDelete,
		Tokens: map[string]string{"CLOUDFLARE_API_TOKEN": "cf-token"}, Zones: map[string]string{"api.shop.com": "zone-123", "docs.shop.com": "zone-123", "blog.shop.com": "zone-123"}}
	for name := range app.Functions {
		in.Artifacts[name] = "/tmp/" + name + ".zip"
	}
	for _, s := range app.Secrets {
		in.Secrets[s] = "value-of-" + s
	}
	for name := range app.Workers {
		in.WorkerImages[name] = "img-" + name
	}
	if err := pulumi.RunErr(Program(app, stage, in), pulumi.WithMocks(app.Name, stage, m)); err != nil {
		t.Fatal(err)
	}
	return m.got
}

func find(t *testing.T, got []recorded, typ, name string) recorded {
	t.Helper()
	for _, r := range got {
		if r.Type == typ && r.Name == name {
			return r
		}
	}
	var have []string
	for _, r := range got {
		have = append(have, r.Type+" "+r.Name)
	}
	t.Fatalf("no %s %q; registered:\n  %s", typ, name, strings.Join(have, "\n  "))
	return recorded{}
}

const oneRoute = `
app: shop
provider: aws
functions:
  api:
    handler: src/api.handler
    runtime: node22
    http: [{ method: GET, path: /health }]
`

func TestFunctionWithRouteOnLocal(t *testing.T) {
	got := run(t, oneRoute, "local")

	fn := find(t, got, "aws:lambda/function:Function", "api")
	if v := fn.Inputs["name"].StringValue(); v != "shop-local-api" {
		t.Errorf("function name %q", v)
	}
	if v := fn.Inputs["runtime"].StringValue(); v != "nodejs22.x" {
		t.Errorf("runtime %q", v)
	}
	env := fn.Inputs["environment"].ObjectValue()["variables"].ObjectValue()
	for k, want := range map[string]string{"SLSV_CONTRACT": "1", "SLSV_APP": "shop", "SLSV_STAGE": "local", "AWS_ENDPOINT_URL": "http://host.docker.internal:4566"} {
		if env[resource.PropertyKey(k)].StringValue() != want {
			t.Errorf("env %s = %v, want %s", k, env[resource.PropertyKey(k)], want)
		}
	}

	route := find(t, got, "aws:apigatewayv2/route:Route", "api-GET-/health")
	if v := route.Inputs["routeKey"].StringValue(); v != "GET /health" {
		t.Errorf("routeKey %q", v)
	}
	find(t, got, "aws:lambda/permission:Permission", "api-http")
	find(t, got, "aws:apigatewayv2/stage:Stage", "http")
	find(t, got, "aws:cloudwatch/logGroup:LogGroup", "api")
	find(t, got, "pulumi:providers:aws", "floci")
}

func env(t *testing.T, fn recorded) resource.PropertyMap {
	t.Helper()
	return fn.Inputs["environment"].ObjectValue()["variables"].ObjectValue()
}

func TestQueuesTriggersAndGrants(t *testing.T) {
	got := run(t, `
app: shop
provider: aws
queues:
  orders: { fifo: true, dlq: true, maxReceiveCount: 3, aws: { visibilityTimeout: 60 } }
  emails: {}
functions:
  worker:
    handler: src/w.handler
    runtime: node22
    queue: { name: orders, concurrency: 5 }
`, "local")

	q := find(t, got, "aws:sqs/queue:Queue", "orders")
	if v := q.Inputs["name"].StringValue(); v != "shop-local-orders.fifo" {
		t.Errorf("queue name %q", v)
	}
	if q.Inputs["visibilityTimeoutSeconds"].NumberValue() != 60 || !q.Inputs["fifoQueue"].BoolValue() {
		t.Errorf("queue settings %v", q.Inputs)
	}
	dlq := find(t, got, "aws:sqs/queue:Queue", "orders-dlq")
	if v := dlq.Inputs["name"].StringValue(); v != "shop-local-orders-dlq.fifo" {
		t.Errorf("dlq name %q", v)
	}
	find(t, got, "aws:sqs/redrivePolicy:RedrivePolicy", "orders")

	esm := find(t, got, "aws:lambda/eventSourceMapping:EventSourceMapping", "worker-queue")
	if esm.Inputs["scalingConfig"].ObjectValue()["maximumConcurrency"].NumberValue() != 5 {
		t.Errorf("esm %v", esm.Inputs)
	}

	e := env(t, find(t, got, "aws:lambda/function:Function", "worker"))
	if v := e["QUEUE_ORDERS"].StringValue(); v != "http://host.docker.internal:4566/000000000000/shop-local-orders.fifo" {
		t.Errorf("QUEUE_ORDERS = %q", v)
	}
	if _, ok := e["QUEUE_EMAILS"]; !ok {
		t.Errorf("QUEUE_EMAILS missing: %v", e)
	}

	pol := find(t, got, "aws:iam/rolePolicy:RolePolicy", "functions-data")
	doc := pol.Inputs["policy"].StringValue()
	if !strings.Contains(doc, "sqs:SendMessage") || !strings.Contains(doc, `"arn:aws:mock:::orders"`) || !strings.Contains(doc, `"arn:aws:mock:::emails"`) || strings.Contains(doc, "*:*:shop-local-*") {
		t.Errorf("policy %s", doc)
	}
}

func TestDynamoTables(t *testing.T) {
	got := run(t, `
app: shop
provider: aws
databases:
  orders:
    type: dynamodb
    partitionKey: { name: id, type: S }
    sortKey: { name: createdAt, type: S }
    indexes:
      - { name: byUser, partitionKey: { name: userId, type: S }, sortKey: { name: createdAt, type: S } }
functions:
  api: { handler: src/api.handler, runtime: node22 }
`, "local")
	tbl := find(t, got, "aws:dynamodb/table:Table", "orders")
	in := tbl.Inputs
	if in["name"].StringValue() != "shop-local-orders" || in["hashKey"].StringValue() != "id" || in["rangeKey"].StringValue() != "createdAt" || in["billingMode"].StringValue() != "PAY_PER_REQUEST" {
		t.Errorf("table %v", in)
	}
	if n := len(in["attributes"].ArrayValue()); n != 3 {
		t.Errorf("want 3 distinct attributes (id, createdAt, userId), got %d", n)
	}
	gsi := in["globalSecondaryIndexes"].ArrayValue()[0].ObjectValue()
	ks := gsi["keySchemas"].ArrayValue()
	if gsi["name"].StringValue() != "byUser" || gsi["projectionType"].StringValue() != "ALL" || len(ks) != 2 ||
		ks[0].ObjectValue()["attributeName"].StringValue() != "userId" || ks[1].ObjectValue()["keyType"].StringValue() != "RANGE" {
		t.Errorf("gsi %v", gsi)
	}
	if v := env(t, find(t, got, "aws:lambda/function:Function", "api"))["DATABASE_ORDERS"].StringValue(); v != "shop-local-orders" {
		t.Errorf("DATABASE_ORDERS = %q", v)
	}
	if doc := find(t, got, "aws:iam/rolePolicy:RolePolicy", "functions-data").Inputs["policy"].StringValue(); !strings.Contains(doc, "dynamodb:Query") || !strings.Contains(doc, `"arn:aws:mock:::orders"`) || !strings.Contains(doc, `"arn:aws:mock:::orders/index/*"`) {
		t.Errorf("policy %s", doc)
	}
}

func TestBucketsAndUploadTriggers(t *testing.T) {
	got := run(t, `
app: shop
provider: aws
buckets:
  uploads: {}
  avatars: { public: true, cors: ["https://shop.example"] }
functions:
  thumbs:
    handler: src/t.handler
    runtime: node22
    upload: { bucket: uploads, prefix: raw/, suffix: .jpg, events: [created, removed] }
`, "local")
	if v := find(t, got, "aws:s3/bucket:Bucket", "uploads").Inputs["bucket"].StringValue(); v != "shop-local-uploads" {
		t.Errorf("bucket name %q", v)
	}
	if v := env(t, find(t, got, "aws:lambda/function:Function", "thumbs"))["BUCKET_AVATARS"].StringValue(); v != "shop-local-avatars" {
		t.Errorf("BUCKET_AVATARS = %q", v)
	}
	find(t, got, "aws:s3/bucketPublicAccessBlock:BucketPublicAccessBlock", "avatars")
	if doc := find(t, got, "aws:s3/bucketPolicy:BucketPolicy", "avatars").Inputs["policy"].StringValue(); !strings.Contains(doc, "s3:GetObject") {
		t.Errorf("public policy %s", doc)
	}
	find(t, got, "aws:s3/bucketCorsConfiguration:BucketCorsConfiguration", "avatars")

	n := find(t, got, "aws:s3/bucketNotification:BucketNotification", "uploads")
	lf := n.Inputs["lambdaFunctions"].ArrayValue()[0].ObjectValue()
	ev := lf["events"].ArrayValue()
	if lf["filterPrefix"].StringValue() != "raw/" || lf["filterSuffix"].StringValue() != ".jpg" || len(ev) != 2 || ev[0].StringValue() != "s3:ObjectCreated:*" || ev[1].StringValue() != "s3:ObjectRemoved:*" {
		t.Errorf("notification %v", lf)
	}
	find(t, got, "aws:lambda/permission:Permission", "thumbs-upload")
	if doc := find(t, got, "aws:iam/rolePolicy:RolePolicy", "functions-data").Inputs["policy"].StringValue(); !strings.Contains(doc, `"arn:aws:mock:::uploads/*"`) || !strings.Contains(doc, `"arn:aws:mock:::avatars"`) || strings.Contains(doc, "shop-local-*") {
		t.Errorf("policy %s", doc)
	}
}

func TestSchedulesEventsAndSecrets(t *testing.T) {
	got := run(t, `
app: shop
provider: aws
secrets: [STRIPE_KEY]
functions:
  nightly: { handler: src/n.handler, runtime: node22, schedule: "rate(1 day)" }
  onOrder: { handler: src/o.handler, runtime: node22, on: order.placed }
  raw: { handler: src/r.handler, runtime: node22, aws: { eventPattern: { source: [billing] } } }
`, "local")
	if v := find(t, got, "aws:cloudwatch/eventRule:EventRule", "nightly-schedule").Inputs["scheduleExpression"].StringValue(); v != "rate(1 day)" {
		t.Errorf("schedule %q", v)
	}
	find(t, got, "aws:cloudwatch/eventTarget:EventTarget", "nightly-schedule")
	find(t, got, "aws:lambda/permission:Permission", "nightly-schedule")
	if v := find(t, got, "aws:cloudwatch/eventRule:EventRule", "onOrder-on").Inputs["eventPattern"].StringValue(); v != `{"detail-type":["order.placed"],"source":[{"suffix":".local"},"shop"]}` {
		t.Errorf("on pattern %s", v)
	}
	if v := find(t, got, "aws:cloudwatch/eventRule:EventRule", "raw-on").Inputs["eventPattern"].StringValue(); v != `{"source":["billing"]}` {
		t.Errorf("raw pattern %s", v)
	}

	sec := find(t, got, "aws:secretsmanager/secret:Secret", "STRIPE_KEY")
	if v := sec.Inputs["name"].StringValue(); v != "shop-local-STRIPE_KEY" {
		t.Errorf("secret name %q", v)
	}
	ver := find(t, got, "aws:secretsmanager/secretVersion:SecretVersion", "STRIPE_KEY")
	if !ver.Inputs["secretString"].ContainsSecrets() {
		t.Errorf("secret value must be marked secret in state: %v", ver.Inputs["secretString"])
	}
	e := env(t, find(t, got, "aws:lambda/function:Function", "nightly"))
	if _, ok := e["SECRET_STRIPE_KEY"]; !ok {
		t.Errorf("SECRET_STRIPE_KEY missing")
	}
	for k, v := range e {
		if strings.Contains(fmt.Sprint(v), "value-of-") {
			t.Errorf("secret value leaked into env %s", k)
		}
	}
	doc := find(t, got, "aws:iam/rolePolicy:RolePolicy", "functions-data").Inputs["policy"].StringValue()
	if !strings.Contains(doc, `"arn:aws:mock:::STRIPE_KEY"`) || !strings.Contains(doc, "events:PutEvents") {
		t.Errorf("policy %s", doc)
	}
}

func TestSQLAndCachesOnLocalRunOnFlociWhateverTheProvider(t *testing.T) {
	got := run(t, `
app: shop
provider: aws
databases:
  main: { type: postgres, provider: neon, name: shopdb }
  legacy: { type: mysql }
caches:
  sessions: { type: valkey, provider: upstash }
functions:
  api: { handler: src/api.handler, runtime: node22 }
`, "local")
	pg := find(t, got, "aws:rds/instance:Instance", "main")
	if pg.Inputs["engine"].StringValue() != "postgres" || pg.Inputs["identifier"].StringValue() != "shop-local-main" || pg.Inputs["dbName"].StringValue() != "shopdb" {
		t.Errorf("postgres %v", pg.Inputs)
	}
	if find(t, got, "aws:rds/instance:Instance", "legacy").Inputs["engine"].StringValue() != "mysql" {
		t.Errorf("mysql engine")
	}
	rg := find(t, got, "aws:elasticache/replicationGroup:ReplicationGroup", "sessions")
	if rg.Inputs["engine"].StringValue() != "valkey" || rg.Inputs["replicationGroupId"].StringValue() != "shop-local-sessions" {
		t.Errorf("cache %v", rg.Inputs)
	}
	e := env(t, find(t, got, "aws:lambda/function:Function", "api"))
	for k, want := range map[string]string{
		"DATABASE_MAIN":   "postgres://slsv:slsv-local@10.0.0.5:5432/shopdb",
		"DATABASE_LEGACY": "mysql://slsv:slsv-local@10.0.0.5:5432/legacy",
		"REDIS_SESSIONS":  "redis://172.17.0.9:6379",
	} {
		if v := e[resource.PropertyKey(k)].StringValue(); v != want {
			t.Errorf("%s = %q, want %q", k, v, want)
		}
	}
}

func TestFunctionSettingsReachTheLambda(t *testing.T) {
	got := run(t, `
app: shop
provider: aws
tags: { team: core }
functions:
  api:
    handler: src/api.handler
    runtime: node22
    env: { FEATURE_X: "on" }
    aws: { ephemeralStorage: 1024, tracing: true, reservedConcurrency: 5 }
`, "local")
	f := find(t, got, "aws:lambda/function:Function", "api")
	if v := env(t, f)["FEATURE_X"].StringValue(); v != "on" {
		t.Errorf("FEATURE_X = %q", v)
	}
	if a := f.Inputs["architectures"].ArrayValue(); len(a) != 1 || a[0].StringValue() != "arm64" {
		t.Errorf("architectures %v", a)
	}
	if f.Inputs["ephemeralStorage"].ObjectValue()["size"].NumberValue() != 1024 ||
		f.Inputs["tracingConfig"].ObjectValue()["mode"].StringValue() != "Active" ||
		f.Inputs["reservedConcurrentExecutions"].NumberValue() != 5 {
		t.Errorf("aws settings dropped: %v", f.Inputs)
	}
	tags := find(t, got, "pulumi:providers:aws", "floci").Inputs["defaultTags"]
	if !strings.Contains(fmt.Sprint(tags), "core") {
		t.Errorf("default tags %v", tags)
	}
}

func TestCloudStageUsesTheStageProfileAndRealEndpoints(t *testing.T) {
	got := run(t, `
app: shop
provider: aws
tags: { team: core }
stages:
  prod:
    aws: { profile: acme-prod }
queues:
  jobs: {}
functions:
  api:
    handler: src/api.handler
    runtime: node22
    http: [{ method: GET, path: /health }]
`, "prod")
	p := find(t, got, "pulumi:providers:aws", "aws")
	if p.Inputs["profile"].StringValue() != "acme-prod" || p.Inputs["region"].StringValue() != "eu-west-1" {
		t.Errorf("provider %v", p.Inputs)
	}
	if !strings.Contains(fmt.Sprint(p.Inputs["defaultTags"]), "core") {
		t.Errorf("default tags %v", p.Inputs["defaultTags"])
	}
	for _, r := range got {
		if r.Type == "pulumi:providers:aws" && r.Name == "floci" {
			t.Fatal("cloud stage must not use Floci")
		}
	}
	e := env(t, find(t, got, "aws:lambda/function:Function", "api"))
	if _, ok := e["AWS_ENDPOINT_URL"]; ok {
		t.Error("AWS_ENDPOINT_URL must only be set on the local stage")
	}
	if v := e["QUEUE_JOBS"].StringValue(); strings.Contains(v, "host.docker.internal") {
		t.Errorf("QUEUE_JOBS = %q", v)
	}
	if find(t, got, "aws:lambda/function:Function", "api").Inputs["name"].StringValue() != "shop-prod-api" {
		t.Error("function name")
	}
}

func TestAPICorsAndAuthorizer(t *testing.T) {
	got := run(t, `
app: shop
provider: aws
api:
  cors: { origins: ["https://shop.com"], credentials: true, headers: [authorization] }
  auth: { function: authorizer, ttl: 60 }
functions:
  api:
    handler: src/api.handler
    runtime: node22
    http:
      - { method: GET, path: /orders }
      - { method: GET, path: /health, auth: false }
  authorizer: { handler: src/auth.handler, runtime: node22 }
`, "local")
	cors := find(t, got, "aws:apigatewayv2/api:Api", "http").Inputs["corsConfiguration"].ObjectValue()
	if cors["allowOrigins"].ArrayValue()[0].StringValue() != "https://shop.com" || !cors["allowCredentials"].BoolValue() ||
		cors["allowMethods"].ArrayValue()[0].StringValue() != "*" || cors["allowHeaders"].ArrayValue()[0].StringValue() != "authorization" {
		t.Errorf("cors %v", cors)
	}
	a := find(t, got, "aws:apigatewayv2/authorizer:Authorizer", "http")
	if a.Inputs["authorizerType"].StringValue() != "REQUEST" || a.Inputs["authorizerResultTtlInSeconds"].NumberValue() != 60 ||
		!a.Inputs["enableSimpleResponses"].BoolValue() || a.Inputs["authorizerPayloadFormatVersion"].StringValue() != "2.0" {
		t.Errorf("authorizer %v", a.Inputs)
	}
	find(t, got, "aws:lambda/permission:Permission", "authorizer-authorize")
	if v := find(t, got, "aws:apigatewayv2/route:Route", "api-GET-/orders").Inputs["authorizationType"].StringValue(); v != "CUSTOM" {
		t.Errorf("guarded route authorizationType %q", v)
	}
	if v, ok := find(t, got, "aws:apigatewayv2/route:Route", "api-GET-/health").Inputs["authorizationType"]; ok && v.StringValue() == "CUSTOM" {
		t.Error("auth: false route must be public")
	}
}

func TestAPIWithoutCorsBlockIsOpen(t *testing.T) {
	got := run(t, `
app: shop
provider: aws
functions:
  api: { handler: src/api.handler, runtime: node22, http: [{ method: GET, path: /x }] }
`, "local")
	cors := find(t, got, "aws:apigatewayv2/api:Api", "http").Inputs["corsConfiguration"].ObjectValue()
	if cors["allowOrigins"].ArrayValue()[0].StringValue() != "*" {
		t.Errorf("cors %v", cors)
	}
}

func TestCloudDataStoresAreProtectedUnlessDeletesAreAllowed(t *testing.T) {
	yml := `
app: shop
provider: aws
queues:
  jobs: {}
buckets:
  uploads: {}
databases:
  items: { type: dynamodb, partitionKey: { name: id, type: S } }
functions:
  api: { handler: src/api.handler, runtime: node22 }
`
	for _, c := range []struct {
		stage   string
		allow   bool
		protect bool
	}{{"prod", false, true}, {"prod", true, false}, {"local", false, false}} {
		got := runWith(t, yml, c.stage, c.allow)
		for _, r := range []recorded{
			find(t, got, "aws:sqs/queue:Queue", "jobs"), find(t, got, "aws:s3/bucket:Bucket", "uploads"),
			find(t, got, "aws:dynamodb/table:Table", "items"),
		} {
			if r.Protect != c.protect {
				t.Errorf("%s allow=%v: %s protect=%v", c.stage, c.allow, r.Name, r.Protect)
			}
		}
		if find(t, got, "aws:lambda/function:Function", "api").Protect {
			t.Error("functions are never protected")
		}
	}
}

func TestCustomDomainOnCloudStages(t *testing.T) {
	yml := `
app: shop
provider: aws
aws: { region: eu-west-1 }
api:
  domain: api.shop.com
  basePath: /v1
functions:
  api: { handler: src/api.handler, runtime: node22, http: [{ method: GET, path: /x }] }
`
	got := run(t, yml, "prod")
	cert := find(t, got, "aws:acm/certificate:Certificate", "api-domain")
	if cert.Inputs["domainName"].StringValue() != "api.shop.com" || cert.Inputs["validationMethod"].StringValue() != "DNS" {
		t.Errorf("cert %v", cert.Inputs)
	}
	find(t, got, "aws:acm/certificateValidation:CertificateValidation", "api-domain")
	dn := find(t, got, "aws:apigatewayv2/domainName:DomainName", "api-domain")
	if dn.Inputs["domainName"].StringValue() != "api.shop.com" {
		t.Errorf("domain %v", dn.Inputs)
	}
	if v := find(t, got, "aws:apigatewayv2/apiMapping:ApiMapping", "api-domain").Inputs["apiMappingKey"].StringValue(); v != "v1" {
		t.Errorf("basePath mapping key %q", v)
	}
	rec := find(t, got, "cloudflare:index/dnsRecord:DnsRecord", "api-domain")
	if rec.Inputs["zoneId"].StringValue() != "zone-123" || rec.Inputs["type"].StringValue() != "CNAME" || rec.Inputs["name"].StringValue() != "api.shop.com" {
		t.Errorf("dns %v", rec.Inputs)
	}
	find(t, got, "cloudflare:index/dnsRecord:DnsRecord", "api-domain-validation")
	if tok, ok := find(t, got, "pulumi:providers:cloudflare", "cloudflare").Inputs["apiToken"]; ok {
		t.Errorf("the Cloudflare token must stay out of state, got %v", tok)
	}

	for _, r := range run(t, yml, "local") {
		if strings.HasPrefix(r.Type, "cloudflare:") || r.Type == "aws:acm/certificate:Certificate" {
			t.Errorf("local stage must not touch DNS or certificates: %s", r.Type)
		}
	}
}

func TestCustomDomainWithOwnCertificate(t *testing.T) {
	got := run(t, `
app: shop
provider: aws
aws: { region: eu-west-1 }
api:
  domain: api.shop.com
  aws: { certArn: "arn:aws:acm:eu-west-1:1:certificate/x" }
functions:
  api: { handler: src/api.handler, runtime: node22, http: [{ method: GET, path: /x }] }
`, "prod")
	for _, r := range got {
		if r.Type == "aws:acm/certificate:Certificate" {
			t.Error("certArn given: no new certificate")
		}
	}
	dn := find(t, got, "aws:apigatewayv2/domainName:DomainName", "api-domain")
	if !strings.Contains(fmt.Sprint(dn.Inputs["domainNameConfiguration"]), "certificate/x") {
		t.Errorf("domain cert %v", dn.Inputs)
	}
}

func TestStaticSiteWithoutCDNIsAPublicWebsiteBucket(t *testing.T) {
	got := run(t, `
app: shop
provider: aws
aws: { region: eu-west-1 }
sites:
  docs: { path: ./docs, build: npm run build, output: dist }
  web: { path: ./web, provider: vercel }
`, "prod")
	b := find(t, got, "aws:s3/bucket:Bucket", "site-docs")
	if b.Inputs["bucket"].StringValue() != "shop-prod-site-docs" || !b.Inputs["forceDestroy"].BoolValue() || b.Protect {
		t.Errorf("site bucket holds build output only: %v protect=%v", b.Inputs, b.Protect)
	}
	w := find(t, got, "aws:s3/bucketWebsiteConfiguration:BucketWebsiteConfiguration", "site-docs")
	if !strings.Contains(fmt.Sprint(w.Inputs), "index.html") {
		t.Errorf("website %v", w.Inputs)
	}
	if !strings.Contains(find(t, got, "aws:s3/bucketPolicy:BucketPolicy", "site-docs").Inputs["policy"].StringValue(), "s3:GetObject") {
		t.Error("public read policy")
	}
	for _, r := range got {
		if strings.Contains(r.Name, "site-web") || strings.HasPrefix(r.Type, "aws:cloudfront") {
			t.Errorf("unexpected %s %s", r.Type, r.Name)
		}
	}
	for _, r := range run(t, `
app: shop
provider: aws
sites:
  docs: { path: ./docs, build: npm run build, output: dist }
`, "local") {
		if strings.Contains(r.Name, "site-") {
			t.Errorf("local stage serves sites from their dev servers, not S3: %s", r.Name)
		}
	}
}

func TestStaticSiteWithDomainGoesBehindCloudFront(t *testing.T) {
	got := run(t, `
app: shop
provider: aws
aws: { region: eu-west-1 }
sites:
  blog: { path: ./blog, build: "true", output: dist, domain: blog.shop.com }
  docs:
    path: ./docs
    build: npm run build
    output: dist
    domain: docs.shop.com
    aws: { cacheTtl: 60 }
`, "prod")
	dist := find(t, got, "aws:cloudfront/distribution:Distribution", "site-docs")
	in := fmt.Sprint(dist.Inputs)
	for _, want := range []string{"docs.shop.com", "index.html", "redirect-to-https", "404", "60"} {
		if !strings.Contains(in, want) {
			t.Errorf("distribution should mention %s: %s", want, in)
		}
	}
	find(t, got, "aws:cloudfront/originAccessControl:OriginAccessControl", "site-docs")
	pol := find(t, got, "aws:s3/bucketPolicy:BucketPolicy", "site-docs").Inputs["policy"].StringValue()
	if !strings.Contains(pol, "cloudfront.amazonaws.com") {
		t.Errorf("bucket readable by CloudFront only: %s", pol)
	}
	for _, r := range got {
		if r.Type == "aws:s3/bucketWebsiteConfiguration:BucketWebsiteConfiguration" {
			t.Error("CloudFront sites keep the bucket private")
		}
	}
	cert := find(t, got, "aws:acm/certificate:Certificate", "site-docs-domain")
	if cert.Inputs["domainName"].StringValue() != "docs.shop.com" {
		t.Errorf("cert %v", cert.Inputs)
	}
	find(t, got, "pulumi:providers:aws", "us-east-1") // CloudFront certificates live there
	rec := find(t, got, "cloudflare:index/dnsRecord:DnsRecord", "site-docs-domain")
	if rec.Inputs["name"].StringValue() != "docs.shop.com" {
		t.Errorf("dns %v", rec.Inputs)
	}
}

func TestWorkersOnACloudStage(t *testing.T) {
	got := run(t, `
app: shop
provider: aws
aws: { region: eu-west-1 }
buckets:
  videos: {}
workers:
  clipper:
    image: ./worker
    cpu: 2048
    maxRuntime: 900
    env: { HF_HOME: /models, BUCKET_VIDEOS: overridden }
    aws: { ephemeralStorage: 100 }
functions:
  api: { handler: src/api.handler, runtime: node22 }
  worker-clipper: { handler: src/api.handler, runtime: node22 }
`, "prod")
	find(t, got, "aws:ecs/cluster:Cluster", "workers")
	repo := find(t, got, "aws:ecr/repository:Repository", "clipper")
	if repo.Inputs["name"].StringValue() != "shop-prod-clipper" || !repo.Inputs["forceDelete"].BoolValue() {
		t.Errorf("repo %v", repo.Inputs)
	}
	td := find(t, got, "aws:ecs/taskDefinition:TaskDefinition", "clipper")
	if td.Inputs["family"].StringValue() != "shop-prod-clipper" || td.Inputs["cpu"].StringValue() != "2048" ||
		td.Inputs["memory"].StringValue() != "4096" || td.Inputs["networkMode"].StringValue() != "awsvpc" {
		t.Errorf("task definition %v", td.Inputs)
	}
	if v := fmt.Sprint(td.Inputs["runtimePlatform"]); !strings.Contains(v, "ARM64") {
		t.Errorf("runtimePlatform %s", v)
	}
	if v := fmt.Sprint(td.Inputs["ephemeralStorage"]); !strings.Contains(v, "100") {
		t.Errorf("ephemeralStorage %s", v)
	}
	var containers []map[string]any
	if err := json.Unmarshal([]byte(td.Inputs["containerDefinitions"].StringValue()), &containers); err != nil || len(containers) != 1 {
		t.Fatalf("containers %v %v", containers, err)
	}
	c := containers[0]
	if c["name"] != "app" || !strings.HasSuffix(fmt.Sprint(c["image"]), "/shop-prod-clipper:img-clipper") {
		t.Errorf("container %v", c)
	}
	envs := map[string]string{}
	for _, e := range c["environment"].([]any) {
		kv := e.(map[string]any)
		envs[kv["name"].(string)] = kv["value"].(string)
	}
	if envs["SLSV_MAX_RUNTIME"] != "900" || envs["HF_HOME"] != "/models" || envs["SLSV_STAGE"] != "prod" ||
		envs["BUCKET_VIDEOS"] != "shop-prod-videos" {
		t.Errorf("worker env (slsv bindings must win over env:): %v", envs)
	}
	if !strings.Contains(fmt.Sprint(c["logConfiguration"]), "awslogs") {
		t.Errorf("logs %v", c["logConfiguration"])
	}
	find(t, got, "aws:ec2/securityGroup:SecurityGroup", "workers")

	spec := map[string]any{}
	raw := env(t, find(t, got, "aws:lambda/function:Function", "api"))["WORKER_CLIPPER"].StringValue()
	if err := json.Unmarshal([]byte(raw), &spec); err != nil {
		t.Fatalf("WORKER_CLIPPER %q: %v", raw, err)
	}
	if spec["container"] != "app" || spec["cluster"] != "shop-prod-workers" || !strings.Contains(fmt.Sprint(spec["subnets"]), "subnet-a") ||
		spec["assignPublicIp"] != true || len(spec["securityGroups"].([]any)) != 1 {
		t.Errorf("spec %v", spec)
	}
	fp := find(t, got, "aws:iam/rolePolicy:RolePolicy", "functions-data").Inputs["policy"].StringValue()
	if !strings.Contains(fp, "ecs:RunTask") || !strings.Contains(fp, "iam:PassRole") {
		t.Errorf("functions must be able to start workers: %s", fp)
	}
	wp := find(t, got, "aws:iam/rolePolicy:RolePolicy", "workers-data").Inputs["policy"].StringValue()
	if !strings.Contains(wp, "s3:PutObject") {
		t.Errorf("workers get the same data grants: %s", wp)
	}
}

func TestWorkersOnLocalUseFlocisDefaultVPC(t *testing.T) {
	got := run(t, `
app: shop
provider: aws
workers:
  clipper: { image: ./worker, aws: { vpc: { subnets: [subnet-x] } } }
functions:
  api: { handler: src/api.handler, runtime: node22 }
`, "local")
	raw := env(t, find(t, got, "aws:lambda/function:Function", "api"))["WORKER_CLIPPER"].StringValue()
	if strings.Contains(raw, "subnet-x") || !strings.Contains(raw, "subnet-a") {
		t.Errorf("local uses Floci's default VPC, never the cloud subnets: %s", raw)
	}
}

func TestWorkerOwnVPC(t *testing.T) {
	got := run(t, `
app: shop
provider: aws
aws: { region: eu-west-1 }
workers:
  clipper: { image: ./worker, aws: { vpc: { subnets: [subnet-x], securityGroups: [sg-1], assignPublicIp: false } } }
functions:
  api: { handler: src/api.handler, runtime: node22 }
`, "prod")
	raw := env(t, find(t, got, "aws:lambda/function:Function", "api"))["WORKER_CLIPPER"].StringValue()
	if !strings.Contains(raw, "subnet-x") || !strings.Contains(raw, "sg-1") || !strings.Contains(raw, `"assignPublicIp":false`) {
		t.Errorf("spec %s", raw)
	}
}

func TestTracingGrantsXRay(t *testing.T) {
	got := run(t, `
app: shop
provider: aws
functions:
  api: { handler: src/api.handler, runtime: node22, aws: { tracing: true } }
  other: { handler: src/api.handler, runtime: node22 }
`, "local")
	if a := find(t, got, "aws:iam/rolePolicyAttachment:RolePolicyAttachment", "functions-xray"); !strings.Contains(a.Inputs["policyArn"].StringValue(), "AWSXRayDaemonWriteAccess") {
		t.Errorf("xray %v", a.Inputs)
	}
}

func TestNeonAndUpstashOnCloudStages(t *testing.T) {
	yml := `
app: shop
provider: aws
aws: { region: eu-west-1 }
databases:
  orders: { type: postgres, provider: neon, name: orders_db }
caches:
  hot: { type: valkey, provider: upstash }
functions:
  api: { handler: src/api.handler, runtime: node22 }
`
	got := run(t, yml, "prod")
	db := find(t, got, "slsv:index:NeonDatabase", "orders")
	if db.Inputs["project"].StringValue() != "slsv-shop" || db.Inputs["branch"].StringValue() != "prod-orders" ||
		db.Inputs["database"].StringValue() != "orders_db" || db.Inputs["region"].StringValue() != "eu-west-1" || !db.Protect {
		t.Errorf("neon %v protect=%v", db.Inputs, db.Protect)
	}
	cache := find(t, got, "slsv:index:UpstashRedis", "hot")
	if cache.Inputs["name"].StringValue() != "shop-prod-hot" || cache.Inputs["region"].StringValue() != "eu-west-1" || !cache.Protect {
		t.Errorf("upstash %v", cache.Inputs)
	}
	e := env(t, find(t, got, "aws:lambda/function:Function", "api"))
	if e["DATABASE_ORDERS"].StringValue() != "secret-url-of-orders" || e["REDIS_HOT"].StringValue() != "secret-url-of-hot" {
		t.Errorf("env %v", e)
	}
	// Locally the same app runs on Floci (ADR 0003).
	local := run(t, yml, "local")
	find(t, local, "aws:rds/instance:Instance", "orders")
	find(t, local, "aws:elasticache/replicationGroup:ReplicationGroup", "hot")
}
