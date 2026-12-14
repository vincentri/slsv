// Package config parses and validates slsv.yml.
package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// App is a parsed slsv.yml.
type App struct {
	Name             string              `yaml:"app"`
	Provider         string              `yaml:"provider"`
	Functions        map[string]Function `yaml:"functions"`
	Queues           map[string]Queue    `yaml:"queues"`
	Buckets          map[string]Bucket   `yaml:"buckets"`
	Databases        map[string]Database `yaml:"databases"`
	Caches           map[string]Cache    `yaml:"caches"`
	Workers          map[string]Worker   `yaml:"workers"`
	Sites            map[string]Site     `yaml:"sites"`
	API              *API                `yaml:"api"`
	AWS              AppAWS              `yaml:"aws"`
	Secrets          []string            `yaml:"secrets"` // names read from .env.local (local), .env.<stage>, .env; exposed to handlers
	Tags             map[string]string   `yaml:"tags"`
	LogRetentionDays *int                `yaml:"logRetentionDays"` // 0 = keep forever
}

// AppAWS holds app-wide AWS settings, usually set per stage.
type AppAWS struct {
	Profile string `yaml:"profile"` // AWS profile (and so account) this stage deploys to
	Region  string `yaml:"region"`  // AWS region; required on cloud stages so state and resources never drift
}

// Function is one handler deployed as a serverless function.
type Function struct {
	Handler  string            `yaml:"handler"`
	Runtime  string            `yaml:"runtime"`
	Timeout  *int              `yaml:"timeout"` // seconds
	Memory   *int              `yaml:"memory"`  // MB
	Env      map[string]string `yaml:"env"`
	HTTP     []Route           `yaml:"http"`
	Queue    *QueueTrigger     `yaml:"queue"`
	Upload   *UploadTrigger    `yaml:"upload"`
	Schedule string            `yaml:"schedule"` // rate(...) or cron(...)
	On       string            `yaml:"on"`       // event name emitted with the SDK's emit()
	AWS      FunctionAWS       `yaml:"aws"`
}

// FunctionAWS holds settings only AWS Lambda understands.
type FunctionAWS struct {
	Architecture           string         `yaml:"architecture"`     // default arm64
	EphemeralStorage       *int           `yaml:"ephemeralStorage"` // /tmp size in MB
	Tracing                bool           `yaml:"tracing"`          // X-Ray
	ReservedConcurrency    *int           `yaml:"reservedConcurrency"`
	ProvisionedConcurrency *int           `yaml:"provisionedConcurrency"`
	EventPattern           map[string]any `yaml:"eventPattern"` // raw EventBridge pattern, instead of `on:`
}

// Route is an HTTP route that invokes a function.
type Route struct {
	Method string `yaml:"method"`
	Path   string `yaml:"path"`
	Auth   *bool  `yaml:"auth"` // false opts this route out of api.auth
}

// QueueTrigger runs a function for messages on a declared queue.
type QueueTrigger struct {
	Name        string `yaml:"name"`
	Concurrency *int   `yaml:"concurrency"` // max parallel invocations
}

// UploadTrigger runs a function when objects in a declared bucket change.
type UploadTrigger struct {
	Bucket string   `yaml:"bucket"`
	Prefix string   `yaml:"prefix"`
	Suffix string   `yaml:"suffix"`
	Events []string `yaml:"events"` // default [created]
}

// Queue is a message queue.
type Queue struct {
	FIFO            bool     `yaml:"fifo"`
	DLQ             DLQ      `yaml:"dlq"`
	MaxReceiveCount *int     `yaml:"maxReceiveCount"` // deliveries before a message goes to the DLQ
	AWS             QueueAWS `yaml:"aws"`
}

// DLQ is a queue's dead-letter queue, created by slsv: `true` (named <queue>-dlq) or a custom name.
type DLQ struct {
	Enabled bool
	Name    string
}

// UnmarshalYAML accepts a bool or a name.
func (d *DLQ) UnmarshalYAML(n *yaml.Node) error {
	if n.Tag == "!!bool" {
		return n.Decode(&d.Enabled)
	}
	d.Enabled = true
	return n.Decode(&d.Name)
}

// QueueAWS holds settings only SQS understands.
type QueueAWS struct {
	VisibilityTimeout *int `yaml:"visibilityTimeout"` // seconds
}

// Bucket is object storage.
type Bucket struct {
	Public bool     `yaml:"public"` // anyone can read objects
	CORS   []string `yaml:"cors"`   // allowed browser origins
}

// API is the HTTP entry point shared by every function's `http` routes.
type API struct {
	Domain   string   `yaml:"domain"`
	BasePath string   `yaml:"basePath"`
	CORS     *CORS    `yaml:"cors"`
	Auth     *APIAuth `yaml:"auth"`
	AWS      APIAWS   `yaml:"aws"`
}

// CORS controls which browser origins may call the API.
type CORS struct {
	Origins       []string `yaml:"origins"`
	Methods       []string `yaml:"methods"`
	Headers       []string `yaml:"headers"`
	ExposeHeaders []string `yaml:"exposeHeaders"`
	Credentials   bool     `yaml:"credentials"`
}

// APIAuth names the function that authorizes every route except those with `auth: false`.
type APIAuth struct {
	Function string `yaml:"function"`
	TTL      *int   `yaml:"ttl"` // seconds a decision is cached
}

// APIAWS holds settings only API Gateway understands.
type APIAWS struct {
	CertARN        string   `yaml:"certArn"`
	IdentitySource []string `yaml:"identitySource"`
}

// Site is a web app served to browsers.
type Site struct {
	Provider string            `yaml:"provider"` // overrides the app-level provider
	Path     string            `yaml:"path"`     // folder of the site's project
	Build    string            `yaml:"build"`    // aws only: build command
	Output   string            `yaml:"output"`   // aws only: folder the build writes static files to
	Dev      string            `yaml:"dev"`      // dev server command; default `<package manager> run dev`
	Domain   string            `yaml:"domain"`
	Env      map[string]string `yaml:"env"`
	AWS      *SiteAWS          `yaml:"aws"`
}

// SiteAWS holds settings only S3 + CloudFront hosting understands.
type SiteAWS struct {
	CloudFront bool   `yaml:"cloudfront"`
	CacheTTL   *int   `yaml:"cacheTtl"` // seconds
	Invalidate *bool  `yaml:"invalidate"`
	CertARN    string `yaml:"certArn"`
}

// Worker is a long-running container job.
type Worker struct {
	Image      string            `yaml:"image"`      // folder containing a Dockerfile
	CPU        *int              `yaml:"cpu"`        // units, 1024 = 1 vCPU
	Memory     *int              `yaml:"memory"`     // MB
	MaxRuntime *int              `yaml:"maxRuntime"` // seconds
	Env        map[string]string `yaml:"env"`
	AWS        WorkerAWS         `yaml:"aws"`
}

// WorkerAWS holds settings only Fargate understands.
type WorkerAWS struct {
	Architecture     string     `yaml:"architecture"`
	EphemeralStorage *int       `yaml:"ephemeralStorage"` // GB, above the default 20
	VPC              *WorkerVPC `yaml:"vpc"`
}

// WorkerVPC places a worker in existing subnets.
type WorkerVPC struct {
	Subnets        []string `yaml:"subnets"`
	SecurityGroups []string `yaml:"securityGroups"`
	AssignPublicIP *bool    `yaml:"assignPublicIp"`
}

// Database is a data store; its type is the engine the app programs against.
type Database struct {
	Provider     string      `yaml:"provider"`   // overrides the app-level provider
	Type         string      `yaml:"type"`       // postgres | mysql | dynamodb
	Name         string      `yaml:"name"`       // SQL database name; defaults to the resource name
	Seed         string      `yaml:"seed"`       // SQL file run once when the database is first created
	Migrations   string      `yaml:"migrations"` // folder of .sql files applied in name order, each once (drizzle-kit generate output works)
	PartitionKey *Key        `yaml:"partitionKey"`
	SortKey      *Key        `yaml:"sortKey"`
	Indexes      []Index     `yaml:"indexes"`
	AWS          DatabaseAWS `yaml:"aws"`
}

// Key is a DynamoDB key attribute.
type Key struct {
	Name string `yaml:"name"`
	Type string `yaml:"type"` // S | N | B
}

// Index is a DynamoDB global secondary index.
type Index struct {
	Name         string `yaml:"name"`
	PartitionKey *Key   `yaml:"partitionKey"`
	SortKey      *Key   `yaml:"sortKey"`
}

// DatabaseAWS holds settings only RDS understands.
type DatabaseAWS struct {
	InstanceClass string `yaml:"instanceClass"`
	Storage       *int   `yaml:"storage"` // GB
}

// Cache is a Redis-protocol key-value cache.
type Cache struct {
	Provider string   `yaml:"provider"` // overrides the app-level provider
	Type     string   `yaml:"type"`     // redis | valkey
	AWS      CacheAWS `yaml:"aws"`
}

// CacheAWS holds settings only ElastiCache understands.
type CacheAWS struct {
	NodeType string `yaml:"nodeType"`
	Nodes    *int   `yaml:"nodes"`
}

// Problem is one validation finding, addressed by its path in slsv.yml (or file:line in code).
type Problem struct {
	Path     string   `json:"path"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
	Hint     string   `json:"hint,omitempty"`
}

// Severity says whether a problem blocks a deploy.
type Severity string

const (
	Error   Severity = "error"   // blocks dev and deploy
	Warning Severity = "warning" // printed, never blocks
)

// Finish gives problems without a severity Error and sorts them by path, so output is stable.
func Finish(problems []Problem) []Problem {
	for i := range problems {
		if problems[i].Severity == "" {
			problems[i].Severity = Error
		}
	}
	slices.SortStableFunc(problems, func(a, b Problem) int { return strings.Compare(a.Path, b.Path) })
	return problems
}

// Parse reads slsv.yml content, without any stage overlay, and reports every problem found.
func Parse(data []byte) (App, []Problem) { return ParseStage(data, "") }

// ParseStage reads slsv.yml content with the `stages.<stage>` overlay applied.
func ParseStage(data []byte, stage string) (App, []Problem) {
	var app App
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return app, []Problem{{Path: "", Message: err.Error()}}
	}
	problems := applyStage(&root, stage)
	if err := root.Decode(&app); err != nil {
		var typeErr *yaml.TypeError
		if !errors.As(err, &typeErr) {
			return app, []Problem{{Path: "", Message: err.Error()}}
		}
		// yaml.v3 decodes what it can and reports the rest by line; map lines back to paths.
		// ponytail: line-only mapping; two keys on one flow-style line ({a: 1, b: x}) blame the last
		// key. Upgrade: decode each scalar against its field type in the unknownFields walk.
		lines := keyLines(&root, "")
		for _, msg := range typeErr.Errors {
			path, rest := "", msg
			var line int
			if _, err := fmt.Sscanf(msg, "line %d:", &line); err == nil {
				path = lines[line]
				rest = strings.TrimSpace(msg[strings.Index(msg, ":")+1:])
			}
			problems = append(problems, Problem{Path: path, Message: rest})
		}
	}
	problems = append(problems, app.validate()...)
	return app, Finish(problems)
}
