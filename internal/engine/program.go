// Package engine compiles a parsed slsv.yml into a Pulumi program.
package engine

import (
	"cmp"
	"fmt"
	"sort"
	"strings"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/apigatewayv2"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/cloudwatch"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/lambda"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/vincentri/slsv/internal/config"
)

const (
	// FlociURL is where the local stage reaches Floci from the host.
	FlociURL = "http://localhost:4566"
	// flociFromLambda is Floci as seen from inside a Lambda container.
	flociFromLambda = "http://host.docker.internal:4566"
)

// Inputs are what Program needs besides slsv.yml.
type Inputs struct {
	Artifacts map[string]string // function name -> path of its bundled zip
	Secrets   map[string]string // secret name -> value
	// ContainerIP resolves a Floci sibling container's bridge IP (local stage only).
	ContainerIP func(name string) (string, error)
	Region      string // AWS region of a cloud stage
	// WorkerImages maps each worker to the id of its locally built image; Push uploads one to
	// ECR (nil in tests: nothing is pushed).
	WorkerImages map[string]string
	Push         func(image, ref string, login RegistryLogin) error
	AllowDelete  bool // --allow-delete: data stores may be deleted or replaced
	// Custom domain DNS (cloud stages with api.domain), resolved before Pulumi runs: the
	// Cloudflare token (handed to Pulumi through its environment, never the program) and the
	// zone holding the domain.
	CloudflareToken string
	Zones           map[string]string // custom domain -> its Cloudflare zone id
}

// Program builds every resource of app for stage.
func Program(app config.App, stage string, in Inputs) pulumi.RunFunc {
	return func(ctx *pulumi.Context) error {
		d := &deployer{ctx: ctx, app: app, stage: stage, in: in}
		useProvider := d.useAWS
		if stage == "local" {
			useProvider = d.useFloci
		}
		if err := useProvider(); err != nil {
			return err
		}
		d.env = d.baseEnv()
		d.queueARNs = map[string]pulumi.StringOutput{}
		for _, step := range []func() error{d.queues, d.tables, d.buckets, d.secrets, d.sqlDatabases, d.caches, d.workers} {
			if err := step(); err != nil {
				return err
			}
		}
		if err := d.functions(); err != nil {
			return err
		}
		return d.sites()
	}
}

type deployer struct {
	ctx       *pulumi.Context
	app       config.App
	stage     string
	in        Inputs
	opts      []pulumi.ResourceOption // provider for every AWS resource
	invoke    []pulumi.InvokeOption   // same provider, for data source lookups
	env       pulumi.StringMap        // env contract every function gets
	queueARNs map[string]pulumi.StringOutput

	cf         pulumi.ResourceOption                                                                       // Cloudflare provider, see cloudflare()
	awsArgs    aws.ProviderArgs                                                                            // the cloud stage's AWS provider settings
	east       []pulumi.ResourceOption                                                                     // us-east-1 provider, see usEast1()
	grants     struct{ queues, tables, buckets, secrets, taskDefinitions, workerRoles pulumi.StringArray } // ARNs functions may use
	bucketIDs  map[string]pulumi.IDOutput
	bucketARNs map[string]pulumi.StringOutput
}

// Name is the physical name of a resource: <app>-<stage>-<name>.
func Name(app config.App, stage, n string) string { return app.Name + "-" + stage + "-" + n }

// dataOpts are the options for data stores. On cloud stages Pulumi itself refuses to delete
// or replace them (protect) unless --allow-delete; local data is disposable.
func (d *deployer) dataOpts() []pulumi.ResourceOption {
	return append(d.opts[:len(d.opts):len(d.opts)], pulumi.Protect(d.stage != "local" && !d.in.AllowDelete))
}

func (d *deployer) name(n string) string { return Name(d.app, d.stage, n) }

// useAWS deploys a cloud stage to the account of its `aws.profile` (or the ambient AWS
// credentials when unset).
func (d *deployer) useAWS() error {
	args := &aws.ProviderArgs{
		Region:      pulumi.String(d.in.Region),
		DefaultTags: &aws.ProviderDefaultTagsArgs{Tags: pulumi.ToStringMap(d.app.Tags)},
	}
	if d.app.AWS.Profile != "" {
		args.Profile = pulumi.String(d.app.AWS.Profile)
	}
	p, err := aws.NewProvider(d.ctx, "aws", args)
	if err != nil {
		return err
	}
	d.opts, d.invoke = []pulumi.ResourceOption{pulumi.Provider(p)}, []pulumi.InvokeOption{pulumi.Provider(p)}
	d.awsArgs = *args
	return nil
}

// usEast1 is the AWS provider for us-east-1, where CloudFront needs its certificates.
// It's created on first use and shared by every site.
func (d *deployer) usEast1() ([]pulumi.ResourceOption, error) {
	if d.in.Region == "us-east-1" {
		return d.opts, nil
	}
	if d.east == nil {
		args := d.awsArgs
		args.Region = pulumi.String("us-east-1")
		p, err := aws.NewProvider(d.ctx, "us-east-1", &args)
		if err != nil {
			return nil, err
		}
		d.east = []pulumi.ResourceOption{pulumi.Provider(p)}
	}
	return d.east, nil
}

func (d *deployer) useFloci() error {
	ep := pulumi.String(FlociURL)
	p, err := aws.NewProvider(d.ctx, "floci", &aws.ProviderArgs{
		Region:                    pulumi.String("us-east-1"),
		AccessKey:                 pulumi.String("test"),
		SecretKey:                 pulumi.String("test"),
		SkipCredentialsValidation: pulumi.Bool(true),
		SkipRequestingAccountId:   pulumi.Bool(true),
		SkipMetadataApiCheck:      pulumi.Bool(true),
		S3UsePathStyle:            pulumi.Bool(true),
		DefaultTags:               &aws.ProviderDefaultTagsArgs{Tags: pulumi.ToStringMap(d.app.Tags)},
		Endpoints: aws.ProviderEndpointArray{aws.ProviderEndpointArgs{
			Apigatewayv2: ep, Cloudwatchevents: ep, Cloudwatchlogs: ep, Dynamodb: ep, Elasticache: ep,
			Ec2: ep, Ecr: ep, Ecs: ep, Iam: ep, Lambda: ep, Rds: ep, S3: ep, Secretsmanager: ep, Sqs: ep, Sts: ep,
		}},
	})
	if err != nil {
		return err
	}
	d.opts, d.invoke = []pulumi.ResourceOption{pulumi.Provider(p)}, []pulumi.InvokeOption{pulumi.Provider(p)}
	return nil
}

// baseEnv is the part of the env contract that doesn't depend on resources
// (docs/reference/env-contract.md).
func (d *deployer) baseEnv() pulumi.StringMap {
	env := pulumi.StringMap{
		"SLSV_CONTRACT": pulumi.String(fmt.Sprint(config.ContractVersion)),
		"SLSV_APP":      pulumi.String(d.app.Name),
		"SLSV_STAGE":    pulumi.String(d.stage),
	}
	if d.stage == "local" {
		env["AWS_ENDPOINT_URL"] = pulumi.String(flociFromLambda)
	}
	return env
}

func (d *deployer) functions() error {
	role, err := iam.NewRole(d.ctx, "functions", &iam.RoleArgs{
		Name:             pulumi.String(d.name("functions")),
		AssumeRolePolicy: pulumi.String(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]}`),
	}, d.opts...)
	if err != nil {
		return err
	}
	if _, err := iam.NewRolePolicyAttachment(d.ctx, "functions-logs", &iam.RolePolicyAttachmentArgs{
		Role:      role.Name,
		PolicyArn: pulumi.String("arn:aws:iam::aws:policy/service-role/AWSLambdaBasicExecutionRole"),
	}, d.opts...); err != nil {
		return err
	}
	if err := d.dataPolicy("functions-data", role, true); err != nil {
		return err
	}
	for _, fn := range d.app.Functions {
		if fn.AWS.Tracing { // Active tracing needs X-Ray write access, or Lambda rejects the function
			if _, err := iam.NewRolePolicyAttachment(d.ctx, "functions-xray", &iam.RolePolicyAttachmentArgs{
				Role: role.Name, PolicyArn: pulumi.String("arn:aws:iam::aws:policy/AWSXRayDaemonWriteAccess"),
			}, d.opts...); err != nil {
				return err
			}
			break
		}
	}

	fns := map[string]*lambda.Function{}
	var api *apigatewayv2.Api
	for _, name := range sortedKeys(d.app.Functions) {
		fn := d.app.Functions[name]
		retention := 14
		if d.app.LogRetentionDays != nil {
			retention = *d.app.LogRetentionDays
		}
		logs, err := cloudwatch.NewLogGroup(d.ctx, name, &cloudwatch.LogGroupArgs{
			Name:            pulumi.String("/aws/lambda/" + d.name(name)),
			RetentionInDays: pulumi.Int(retention),
		}, d.opts...)
		if err != nil {
			return err
		}
		args := &lambda.FunctionArgs{
			Name:          pulumi.String(d.name(name)),
			Runtime:       pulumi.String(strings.Replace(fn.Runtime, "node", "nodejs", 1) + ".x"),
			Handler:       pulumi.String("handler." + fn.Handler[strings.LastIndex(fn.Handler, ".")+1:]),
			Role:          role.Arn,
			Code:          pulumi.NewFileArchive(d.in.Artifacts[name]),
			Timeout:       pulumi.Int(valueOr(fn.Timeout, 30)),
			MemorySize:    pulumi.Int(valueOr(fn.Memory, 256)),
			Environment:   &lambda.FunctionEnvironmentArgs{Variables: d.functionEnv(fn)},
			Architectures: pulumi.StringArray{pulumi.String(cmp.Or(fn.AWS.Architecture, "arm64"))},
		}
		if fn.AWS.EphemeralStorage != nil {
			args.EphemeralStorage = &lambda.FunctionEphemeralStorageArgs{Size: pulumi.Int(*fn.AWS.EphemeralStorage)}
		}
		if fn.AWS.Tracing {
			args.TracingConfig = &lambda.FunctionTracingConfigArgs{Mode: pulumi.String("Active")}
		}
		if fn.AWS.ReservedConcurrency != nil {
			args.ReservedConcurrentExecutions = pulumi.Int(*fn.AWS.ReservedConcurrency)
		}
		if fn.AWS.ProvisionedConcurrency != nil {
			return fmt.Errorf("functions.%s.aws.provisionedConcurrency isn't supported yet (SLSV-15)", name)
		}
		f, err := lambda.NewFunction(d.ctx, name, args, append(d.opts, pulumi.DependsOn([]pulumi.Resource{logs}))...)
		if err != nil {
			return err
		}
		fns[name] = f
		if t := fn.Queue; t != nil {
			esm := &lambda.EventSourceMappingArgs{EventSourceArn: d.queueARNs[t.Name], FunctionName: f.Arn}
			if t.Concurrency != nil {
				esm.ScalingConfig = &lambda.EventSourceMappingScalingConfigArgs{MaximumConcurrency: pulumi.Int(*t.Concurrency)}
			}
			if _, err := lambda.NewEventSourceMapping(d.ctx, name+"-queue", esm, d.opts...); err != nil {
				return err
			}
		}
	}
	// Routes come after every function exists: the authorizer is one of them.
	var authorizer pulumi.IDOutput
	for _, name := range sortedKeys(d.app.Functions) {
		fn := d.app.Functions[name]
		if len(fn.HTTP) == 0 {
			continue
		}
		if api == nil {
			if api, authorizer, err = d.httpAPI(fns); err != nil {
				return err
			}
		}
		if err := d.routes(api, authorizer, name, fn, fns[name]); err != nil {
			return err
		}
	}
	if err := d.uploadTriggers(fns); err != nil {
		return err
	}
	return d.eventTriggers(fns)
}

// functionEnv is the shared env contract plus the function's own `env:`.
func (d *deployer) functionEnv(fn config.Function) pulumi.StringMap {
	env := pulumi.StringMap{}
	for k, v := range d.env {
		env[k] = v
	}
	for k, v := range fn.Env {
		env[k] = pulumi.String(v)
	}
	return env
}

// httpAPI creates the HTTP API shared by every route, with its CORS and, when api.auth is
// set, its Lambda authorizer (whose id it returns).
func (d *deployer) httpAPI(fns map[string]*lambda.Function) (*apigatewayv2.Api, pulumi.IDOutput, error) {
	settings := config.API{}
	if d.app.API != nil {
		settings = *d.app.API
	}
	// No cors block means open; each list left out of a block stays open too.
	cors := config.CORS{}
	if settings.CORS != nil {
		cors = *settings.CORS
	}
	for _, l := range []*[]string{&cors.Origins, &cors.Methods, &cors.Headers} {
		if len(*l) == 0 {
			*l = []string{"*"}
		}
	}
	api, err := apigatewayv2.NewApi(d.ctx, "http", &apigatewayv2.ApiArgs{
		Name:         pulumi.String(d.name("http")),
		ProtocolType: pulumi.String("HTTP"),
		CorsConfiguration: &apigatewayv2.ApiCorsConfigurationArgs{
			AllowOrigins:     pulumi.ToStringArray(cors.Origins),
			AllowMethods:     pulumi.ToStringArray(cors.Methods),
			AllowHeaders:     pulumi.ToStringArray(cors.Headers),
			ExposeHeaders:    pulumi.ToStringArray(cors.ExposeHeaders),
			AllowCredentials: pulumi.Bool(cors.Credentials),
		},
	}, d.opts...)
	if err != nil {
		return nil, pulumi.IDOutput{}, err
	}
	if _, err := apigatewayv2.NewStage(d.ctx, "http", &apigatewayv2.StageArgs{
		ApiId: api.ID(), Name: pulumi.String("$default"), AutoDeploy: pulumi.Bool(true),
	}, d.opts...); err != nil {
		return nil, pulumi.IDOutput{}, err
	}
	var authorizer pulumi.IDOutput
	if a := settings.Auth; a != nil {
		fn := fns[a.Function]
		sources := settings.AWS.IdentitySource
		if len(sources) == 0 {
			sources = []string{"$request.header.Authorization"}
		}
		au, err := apigatewayv2.NewAuthorizer(d.ctx, "http", &apigatewayv2.AuthorizerArgs{
			ApiId:                          api.ID(),
			Name:                           pulumi.String(a.Function),
			AuthorizerType:                 pulumi.String("REQUEST"),
			AuthorizerUri:                  fn.InvokeArn,
			AuthorizerPayloadFormatVersion: pulumi.String("2.0"),
			EnableSimpleResponses:          pulumi.Bool(true),
			AuthorizerResultTtlInSeconds:   pulumi.Int(valueOr(a.TTL, 300)),
			IdentitySources:                pulumi.ToStringArray(sources),
		}, d.opts...)
		if err != nil {
			return nil, pulumi.IDOutput{}, err
		}
		if _, err := lambda.NewPermission(d.ctx, a.Function+"-authorize", &lambda.PermissionArgs{
			Action: pulumi.String("lambda:InvokeFunction"), Function: fn.Name,
			Principal: pulumi.String("apigateway.amazonaws.com"), SourceArn: pulumi.Sprintf("%s/authorizers/*", api.ExecutionArn),
		}, d.opts...); err != nil {
			return nil, pulumi.IDOutput{}, err
		}
		authorizer = au.ID()
	}
	url := api.ApiEndpoint
	if d.stage == "local" {
		// Floci returns a real-AWS-shaped endpoint; the reachable one is under /execute-api.
		url = api.ID().ApplyT(func(id pulumi.ID) string {
			return fmt.Sprintf("%s/execute-api/%s/$default", FlociURL, id)
		}).(pulumi.StringOutput)
	}
	if d.stage != "local" && settings.Domain != "" {
		if err := d.domain(api, settings); err != nil {
			return nil, pulumi.IDOutput{}, err
		}
		url = pulumi.Sprintf("https://%s%s", settings.Domain, settings.BasePath).ToStringOutput()
	}
	d.ctx.Export("apiUrl", url)
	return api, authorizer, nil
}

func (d *deployer) routes(api *apigatewayv2.Api, authorizer pulumi.IDOutput, name string, fn config.Function, f *lambda.Function) error {
	integ, err := apigatewayv2.NewIntegration(d.ctx, name, &apigatewayv2.IntegrationArgs{
		ApiId:                api.ID(),
		IntegrationType:      pulumi.String("AWS_PROXY"),
		IntegrationUri:       f.Arn,
		PayloadFormatVersion: pulumi.String("2.0"),
	}, d.opts...)
	if err != nil {
		return err
	}
	for _, r := range fn.HTTP {
		key := r.Method + " " + r.Path
		args := &apigatewayv2.RouteArgs{
			ApiId:    api.ID(),
			RouteKey: pulumi.String(key),
			Target:   pulumi.Sprintf("integrations/%s", integ.ID()),
		}
		if d.app.API != nil && d.app.API.Auth != nil && (r.Auth == nil || *r.Auth) {
			args.AuthorizationType = pulumi.String("CUSTOM")
			args.AuthorizerId = authorizer
		}
		if _, err := apigatewayv2.NewRoute(d.ctx, fmt.Sprintf("%s-%s-%s", name, r.Method, r.Path), args, d.opts...); err != nil {
			return err
		}
	}
	_, err = lambda.NewPermission(d.ctx, name+"-http", &lambda.PermissionArgs{
		Action:    pulumi.String("lambda:InvokeFunction"),
		Function:  f.Name,
		Principal: pulumi.String("apigateway.amazonaws.com"),
		SourceArn: pulumi.Sprintf("%s/*/*", api.ExecutionArn),
	}, d.opts...)
	return err
}

func valueOr(p *int, def int) int {
	if p == nil {
		return def
	}
	return *p
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
