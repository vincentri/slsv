package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/vincentri/slsv/internal/config"
	"github.com/vincentri/slsv/internal/creds"
)

// cloud is where a cloud stage's state lives.
type cloud struct {
	region string
	bucket string            // the state bucket; also holds past builds (builds.go)
	env    map[string]string // Pulumi workspace env: backend URL, passphrase, profile
}

// cloudState prepares a cloud stage's state in its AWS account, creating it on first use: an
// S3 bucket per app (versioned, private) and an SSM SecureString passphrase that encrypts
// secret values inside that state (ADR 0002).
func cloudState(ctx context.Context, app config.App) (cloud, error) {
	cfg, err := AWSConfig(ctx, app)
	if err != nil {
		return cloud{}, err
	}
	id, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return cloud{}, fmt.Errorf("AWS credentials: %w", err)
	}
	bucket := fmt.Sprintf("slsv-%s-%s-%s", app.Name, aws.ToString(id.Account), cfg.Region)
	if len(bucket) > 63 {
		return cloud{}, fmt.Errorf("app name %q is too long for its state bucket %s (max 63 chars)", app.Name, bucket)
	}
	if err := ensureStateBucket(ctx, s3.NewFromConfig(cfg), bucket, cfg.Region); err != nil {
		return cloud{}, fmt.Errorf("state bucket %s: %w", bucket, err)
	}
	pass, err := statePassphrase(ctx, ssm.NewFromConfig(cfg), "/slsv/"+app.Name+"/state-passphrase")
	if err != nil {
		return cloud{}, fmt.Errorf("state passphrase: %w", err)
	}

	q := url.Values{"region": {cfg.Region}}
	if app.AWS.Profile != "" {
		q.Set("profile", app.AWS.Profile)
	}
	if ep := os.Getenv("AWS_ENDPOINT_URL"); ep != "" { // an emulator (Floci in tests)
		q.Set("endpoint", ep)
		q.Set("use_path_style", "true")
	}
	env := map[string]string{"PULUMI_BACKEND_URL": "s3://" + bucket + "?" + q.Encode(), "PULUMI_CONFIG_PASSPHRASE": pass}
	if app.AWS.Profile != "" {
		env["AWS_PROFILE"] = app.AWS.Profile
	}
	return cloud{region: cfg.Region, bucket: bucket, env: env}, nil
}

// AWSConfig is the AWS SDK config of a cloud stage: its profile, and always the region from
// slsv.yml, never the shell's (it names the state bucket).
func AWSConfig(ctx context.Context, app config.App) (aws.Config, error) {
	if app.AWS.Region == "" { // lint requires it on cloud stages
		return aws.Config{}, errors.New("aws.region is required on cloud stages")
	}
	opts := []func(*awsconfig.LoadOptions) error{awsconfig.WithRegion(app.AWS.Region)}
	if app.AWS.Profile != "" {
		opts = append(opts, awsconfig.WithSharedConfigProfile(app.AWS.Profile))
	}
	return awsconfig.LoadDefaultConfig(ctx, opts...)
}

// Ask prompts for missing provider tokens. Nil (the default) means no one can answer, as in
// CI: a missing token fails with what to set. The CLI sets it when stdin is a terminal.
var Ask creds.Asker

// domainInputs resolves what custom domains (api.domain, aws sites' domain) need before
// the program runs: the Cloudflare token (ADR 0007) and the zone holding each domain.
func domainInputs(ctx context.Context, app config.App, stage string, in *Inputs) error {
	var domains []string
	if app.API != nil && app.API.Domain != "" {
		domains = append(domains, app.API.Domain)
	}
	for _, name := range AWSSites(app, stage) {
		if d := app.Sites[name].Domain; d != "" {
			domains = append(domains, d)
		}
	}
	cfg, err := AWSConfig(ctx, app)
	if err != nil {
		return err
	}
	r := creds.Resolver{Store: creds.SSM{Client: ssm.NewFromConfig(cfg)}, App: app.Name, Stage: stage, Ask: Ask}
	if len(domains) == 0 {
		// A domain removed from slsv.yml still has DNS records in state to delete: pass the
		// token along when one is around, without asking for it.
		r.Ask = nil
		in.CloudflareToken, _ = r.Get(ctx, creds.Cloudflare)
		return nil
	}
	if in.CloudflareToken, err = r.Get(ctx, creds.Cloudflare); err != nil {
		return err
	}
	in.Zones = map[string]string{}
	for _, d := range domains {
		if in.Zones[d], err = cloudflareZone(ctx, in.CloudflareToken, d); err != nil {
			return err
		}
	}
	return nil
}

func ensureStateBucket(ctx context.Context, c *s3.Client, bucket, region string) error {
	if _, err := c.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &bucket}); err == nil {
		return nil
	} else if _, missing := errors.AsType[*s3types.NotFound](err); !missing {
		return err
	}
	in := &s3.CreateBucketInput{Bucket: &bucket}
	if region != "us-east-1" {
		in.CreateBucketConfiguration = &s3types.CreateBucketConfiguration{LocationConstraint: s3types.BucketLocationConstraint(region)}
	}
	if _, err := c.CreateBucket(ctx, in); err != nil {
		return err
	}
	if _, err := c.PutPublicAccessBlock(ctx, &s3.PutPublicAccessBlockInput{Bucket: &bucket, PublicAccessBlockConfiguration: &s3types.PublicAccessBlockConfiguration{
		BlockPublicAcls: aws.Bool(true), BlockPublicPolicy: aws.Bool(true), IgnorePublicAcls: aws.Bool(true), RestrictPublicBuckets: aws.Bool(true),
	}}); err != nil {
		return err
	}
	// Versioning keeps every past state: a bad deploy's state can be restored.
	_, err := c.PutBucketVersioning(ctx, &s3.PutBucketVersioningInput{Bucket: &bucket,
		VersioningConfiguration: &s3types.VersioningConfiguration{Status: s3types.BucketVersioningStatusEnabled}})
	return err
}

func statePassphrase(ctx context.Context, c *ssm.Client, name string) (string, error) {
	got, err := c.GetParameter(ctx, &ssm.GetParameterInput{Name: &name, WithDecryption: aws.Bool(true)})
	if err == nil {
		return aws.ToString(got.Parameter.Value), nil
	}
	if _, missing := errors.AsType[*ssmtypes.ParameterNotFound](err); !missing {
		return "", err
	}
	b := make([]byte, 32)
	rand.Read(b)
	pass := hex.EncodeToString(b)
	if _, err := c.PutParameter(ctx, &ssm.PutParameterInput{Name: &name, Value: &pass, Type: ssmtypes.ParameterTypeSecureString,
		Description: aws.String("slsv: encrypts secret values in this app's Pulumi state. Losing it makes the state unreadable.")}); err != nil {
		if _, raced := errors.AsType[*ssmtypes.ParameterAlreadyExists](err); raced {
			return statePassphrase(ctx, c, name)
		}
		return "", err
	}
	return pass, nil
}
