package config

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Providers slsv can deploy to.
var Providers = []string{"aws", "vercel", "upstash", "neon"}

// Methods an HTTP route can use; ANY matches all of them.
var Methods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "ANY"}

// UploadEvents an upload trigger can react to.
var UploadEvents = []string{"created", "removed"}

// Architectures a function can run on.
var Architectures = []string{"x86_64", "arm64"}

// DatabaseTypes a database can be.
var DatabaseTypes = []string{"postgres", "mysql", "dynamodb"}

// CacheTypes a cache can be.
var CacheTypes = []string{"redis", "valkey"}

// KeyTypes a DynamoDB key attribute can have.
var KeyTypes = []string{"S", "N", "B"}

// Hosts lists what each provider can run: resource sections, plus database engines.
var Hosts = map[string][]string{
	"aws":     {"functions", "queues", "buckets", "caches", "postgres", "mysql", "dynamodb", "sites", "workers"},
	"vercel":  {"sites"},
	"upstash": {"caches"},
	"neon":    {"postgres"},
}

// Size is the worker's Fargate CPU units and memory (MB), with their defaults: 1 vCPU and the
// smallest memory that CPU allows.
func (w Worker) Size() (cpu, memory int) {
	cpu = 1024
	if w.CPU != nil {
		cpu = *w.CPU
	}
	memory = fargateMemory[cpu][0]
	if w.Memory != nil {
		memory = *w.Memory
	}
	return cpu, memory
}

// fargateMemory maps each Fargate CPU size to its allowed memory: min, max, step (MB).
var fargateMemory = map[int][3]int{
	256: {512, 2048, 512}, 512: {1024, 4096, 1024}, 1024: {2048, 8192, 1024},
	2048: {4096, 16384, 1024}, 4096: {8192, 30720, 1024}, 8192: {16384, 61440, 4096},
	16384: {32768, 122880, 8192},
}

// logRetentions are the retention periods CloudWatch Logs accepts (0 = never expire).
var logRetentions = []int{0, 1, 3, 5, 7, 14, 30, 60, 90, 120, 150, 180, 365, 400, 545, 731, 1096, 1827, 2192, 2557, 2922, 3288, 3653}

var appName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// Runtimes a function can use; each provider maps them to its own name.
var Runtimes = []string{"node22", "node24"}

func (app App) validate() []Problem {
	var ps problems
	if app.Name == "" {
		ps.add("app", "app is required", "e.g. `app: shop`")
	} else if !appName.MatchString(app.Name) {
		ps.add("app", fmt.Sprintf("%q must use lowercase letters, digits and dashes, starting with a letter", app.Name), "it prefixes every resource name")
	}
	if r := app.LogRetentionDays; r != nil && !slices.Contains(logRetentions, *r) {
		ps.add("logRetentionDays", fmt.Sprintf("%d is not a CloudWatch retention period", *r), fmt.Sprint("one of ", logRetentions))
	}
	if app.Provider == "" {
		ps.add("provider", "provider is required (there is no default)", "add `provider: aws` at the top level")
	} else {
		ps.oneOf("provider", "provider", app.Provider, Providers)
	}
	for name, fn := range app.Functions {
		path := "functions." + name
		ps.hosted(path, "", app.Provider, "functions")
		if dot := strings.LastIndex(fn.Handler, "."); dot < 1 || dot == len(fn.Handler)-1 {
			msg := "handler is required"
			if fn.Handler != "" {
				msg = fmt.Sprintf("handler %q must be <file>.<export>", fn.Handler)
			}
			ps.add(path+".handler", msg, "e.g. `handler: src/api.handler` (file without extension, then export name)")
		}
		if fn.Runtime == "" {
			ps.add(path+".runtime", "runtime is required (there is no default)", "one of: "+strings.Join(Runtimes, ", "))
		} else {
			ps.oneOf(path+".runtime", "runtime", fn.Runtime, Runtimes)
		}
		for i, r := range fn.HTTP {
			rp := fmt.Sprintf("%s.http[%d]", path, i)
			ps.oneOf(rp+".method", "method", r.Method, Methods)
			if !strings.HasPrefix(r.Path, "/") {
				ps.add(rp+".path", fmt.Sprintf("must start with /, got %q", r.Path), "")
			}
		}
		if fn.Queue != nil {
			declared(&ps, path+".queue.name", "queue", fn.Queue.Name, app.Queues, "queues")
			ps.between(path+".queue.concurrency", fn.Queue.Concurrency, 2, 1000)
		}
		if fn.Upload != nil {
			declared(&ps, path+".upload.bucket", "bucket", fn.Upload.Bucket, app.Buckets, "buckets")
			for i, e := range fn.Upload.Events {
				ps.oneOf(fmt.Sprintf("%s.upload.events[%d]", path, i), "event", e, UploadEvents)
			}
		}
		if s := fn.Schedule; s != "" && !(isWrapped(s, "rate(") || isWrapped(s, "cron(")) {
			ps.add(path+".schedule", fmt.Sprintf("must be rate(...) or cron(...), got %q", s), "e.g. `rate(5 minutes)` or `cron(0 3 * * ? *)`")
		}
		if fn.On != "" && fn.AWS.EventPattern != nil {
			ps.add(path+".aws.eventPattern", "can't be combined with `on`", "use `on` for one detail-type, or move it into the pattern")
		}
		if a := fn.AWS.Architecture; a != "" {
			ps.oneOf(path+".aws.architecture", "architecture", a, Architectures)
		}
		ps.between(path+".aws.ephemeralStorage", fn.AWS.EphemeralStorage, 512, 10240)
		ps.between(path+".timeout", fn.Timeout, 1, 900)
		ps.between(path+".memory", fn.Memory, 128, 10240)
	}
	for name, q := range app.Queues {
		path := "queues." + name
		ps.hosted(path, "", app.Provider, "queues")
		ps.between(path+".maxReceiveCount", q.MaxReceiveCount, 1, 1000)
		ps.between(path+".aws.visibilityTimeout", q.AWS.VisibilityTimeout, 0, 43200)
	}
	for name, db := range app.Databases {
		path := "databases." + name
		if db.Type == "" {
			ps.add(path+".type", "type is required", "one of: "+strings.Join(DatabaseTypes, ", "))
			continue
		}
		ps.oneOf(path+".type", "database type", db.Type, DatabaseTypes)
		if slices.Contains(DatabaseTypes, db.Type) {
			ps.hosted(path, db.Provider, app.Provider, db.Type)
		}
		if (db.Seed != "" || db.Migrations != "") && db.Type == "dynamodb" {
			ps.add(path, "seed and migrations are for postgres and mysql", "")
		}
		if db.Type == "dynamodb" && db.PartitionKey == nil {
			ps.add(path+".partitionKey", "partitionKey is required for dynamodb", "e.g. `partitionKey: { name: id, type: S }`")
		}
		ps.key(path+".partitionKey", db.PartitionKey)
		ps.key(path+".sortKey", db.SortKey)
		for i, ix := range db.Indexes {
			ps.key(fmt.Sprintf("%s.indexes[%d].partitionKey", path, i), ix.PartitionKey)
			ps.key(fmt.Sprintf("%s.indexes[%d].sortKey", path, i), ix.SortKey)
		}
		ps.between(path+".aws.storage", db.AWS.Storage, 20, 65536)
	}
	for name, c := range app.Caches {
		path := "caches." + name
		ps.hosted(path, c.Provider, app.Provider, "caches")
		if c.Type == "" {
			ps.add(path+".type", "type is required", "one of: "+strings.Join(CacheTypes, ", "))
		} else {
			ps.oneOf(path+".type", "cache type", c.Type, CacheTypes)
		}
		ps.between(path+".aws.nodes", c.AWS.Nodes, 1, 5)
	}
	for name, w := range app.Workers {
		path := "workers." + name
		if !appName.MatchString(name) {
			ps.add(path, fmt.Sprintf("worker name %q must use lowercase letters, digits and dashes, starting with a letter", name), "it names the worker's image repository")
		}
		if w.AWS.VPC != nil && len(w.AWS.VPC.Subnets) == 0 {
			ps.add(path+".aws.vpc.subnets", "at least one subnet is required with aws.vpc", "omit aws.vpc to run in the default VPC")
		}
		ps.hosted(path, "", app.Provider, "workers")
		if w.Image == "" {
			ps.add(path+".image", "image is required", "a folder containing a Dockerfile, e.g. `image: ./worker`")
		}
		if a := w.AWS.Architecture; a != "" {
			ps.oneOf(path+".aws.architecture", "architecture", a, Architectures)
		}
		ps.between(path+".aws.ephemeralStorage", w.AWS.EphemeralStorage, 21, 200)
		cpu := 1024
		if w.CPU != nil {
			cpu = *w.CPU
		}
		grid, ok := fargateMemory[cpu]
		if !ok {
			ps.add(path+".cpu", fmt.Sprintf("cpu %d is not a Fargate size", cpu), "one of 256, 512, 1024, 2048, 4096, 8192, 16384")
			continue
		}
		if m := w.Memory; m != nil && (*m < grid[0] || *m > grid[1] || (*m-grid[0])%grid[2] != 0) {
			ps.add(path+".memory", fmt.Sprintf("cpu %d allows memory %d-%d MB in %d MB steps, got %d", cpu, grid[0], grid[1], grid[2], *m), "")
		}
	}
	for name, site := range app.Sites {
		path := "sites." + name
		if !appName.MatchString(name) {
			ps.add(path, fmt.Sprintf("site name %q must use lowercase letters, digits and dashes, starting with a letter", name), "it names the site's bucket")
		}
		ps.hosted(path, site.Provider, app.Provider, "sites")
		if site.Path == "" {
			ps.add(path+".path", "path is required", "the site's project folder, e.g. `path: ./web`")
		}
		provider := cmp.Or(site.Provider, app.Provider)
		switch provider {
		case "aws":
			for field, v := range map[string]string{"build": site.Build, "output": site.Output} {
				if v == "" {
					ps.add(path+"."+field, field+" is required for aws sites", "aws serves static files: set `build` and `output` (Next.js needs `output: 'export'`)")
				}
			}
		case "vercel":
			for field, v := range map[string]string{"build": site.Build, "output": site.Output} {
				if v != "" {
					ps.add(path+"."+field, "remove "+field+": vercel builds the site itself", "")
				}
			}
			if site.AWS != nil {
				ps.add(path+".aws", "the aws block is only for aws sites", "")
			}
		}
	}
	if api := app.API; api != nil {
		if api.BasePath != "" && !strings.HasPrefix(api.BasePath, "/") {
			ps.add("api.basePath", fmt.Sprintf("must start with /, got %q", api.BasePath), "")
		}
		if api.BasePath != "" && api.Domain == "" {
			ps.add("api.basePath", "needs api.domain", "basePath mounts the API under a path of its custom domain")
		}
		if api.Auth != nil {
			declared(&ps, "api.auth.function", "function", api.Auth.Function, app.Functions, "functions")
			ps.between("api.auth.ttl", api.Auth.TTL, 0, 3600)
		}
	}
	envCollisions(&ps, "QUEUE", "queues", app.Queues)
	envCollisions(&ps, "BUCKET", "buckets", app.Buckets)
	for name := range app.Buckets {
		if strings.HasPrefix(name, "site-") {
			ps.add("buckets."+name, "bucket names starting with site- are reserved for sites:", "rename the bucket")
		}
	}
	envCollisions(&ps, "DATABASE", "databases", app.Databases)
	envCollisions(&ps, "REDIS", "caches", app.Caches)
	envCollisions(&ps, "WORKER", "workers", app.Workers)
	return ps
}

// ContractVersion is the env contract version slsv injects as SLSV_CONTRACT
// (docs/reference/env-contract.md).
const ContractVersion = 1

// EnvKey is the env contract variable for a resource: PREFIX_NAME, uppercased, - to _.
func EnvKey(prefix, name string) string {
	return prefix + "_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
}

func envCollisions[V any](ps *problems, prefix, section string, in map[string]V) {
	names := slices.Sorted(maps.Keys(in))
	seen := map[string]string{}
	for _, n := range names {
		key := EnvKey(prefix, n)
		if first, dup := seen[key]; dup {
			ps.add(section+"."+n, fmt.Sprintf("%s and %s both become %s", first, n, key), "rename one of them")
			continue
		}
		seen[key] = n
	}
}

func (ps *problems) key(path string, k *Key) {
	if k != nil {
		ps.oneOf(path+".type", "key type", k.Type, KeyTypes)
	}
}

type problems []Problem

func (ps *problems) add(path, message, hint string) {
	*ps = append(*ps, Problem{Path: path, Message: message, Hint: hint})
}

func (ps *problems) oneOf(path, what, value string, allowed []string) {
	if !slices.Contains(allowed, value) {
		ps.add(path, fmt.Sprintf("unknown %s %q", what, value), "one of: "+strings.Join(allowed, ", "))
	}
}

func (ps *problems) between(path string, v *int, lo, hi int) {
	if v != nil && (*v < lo || *v > hi) {
		ps.add(path, fmt.Sprintf("must be between %d and %d, got %d", lo, hi, *v), "")
	}
}

func isWrapped(s, prefix string) bool {
	return strings.HasPrefix(s, prefix) && strings.HasSuffix(s, ")")
}

func declared[V any](ps *problems, path, kind, name string, in map[string]V, section string) {
	if _, ok := in[name]; !ok {
		ps.add(path, fmt.Sprintf("%s %q is not declared in %s", kind, name, section), "")
	}
}

// hosted reports when a resource's provider (its own, else the app's) cannot run it.
func (ps *problems) hosted(path, own, appProvider, what string) {
	provider := appProvider
	if own != "" {
		provider, path = own, path+".provider"
		if !slices.Contains(Providers, own) {
			ps.oneOf(path, "provider", own, Providers)
			return
		}
	}
	can, known := Hosts[provider]
	if known && !slices.Contains(can, what) {
		ps.add(path, fmt.Sprintf("%s cannot host %s", provider, what), provider+" can host: "+strings.Join(can, ", "))
	}
}
