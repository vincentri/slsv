package engine

import (
	"encoding/json"
	"strings"

	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/dynamodb"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/lambda"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/s3"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/sqs"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/vincentri/slsv/internal/config"
)

// dataPolicy grants role (functions' or workers') the data actions they need on exactly this
// stage's resources; startWorkers adds what worker('x').run() needs.
// ponytail: stage-wide, not per-function least privilege; split per function if a security
// review asks for it.
func (d *deployer) dataPolicy(id string, role *iam.Role, startWorkers bool) error {
	statements := pulumi.Array{pulumi.Map{"Effect": pulumi.String("Allow"), "Action": pulumi.String("events:PutEvents"),
		"Resource": pulumi.String("arn:aws:events:*:*:event-bus/default")}}
	for _, g := range []struct {
		actions []string
		arns    pulumi.StringArray
	}{
		{[]string{"sqs:SendMessage", "sqs:ReceiveMessage", "sqs:DeleteMessage", "sqs:GetQueueAttributes", "sqs:GetQueueUrl"}, d.grants.queues},
		{[]string{"dynamodb:GetItem", "dynamodb:PutItem", "dynamodb:UpdateItem", "dynamodb:DeleteItem", "dynamodb:Query", "dynamodb:Scan", "dynamodb:BatchGetItem", "dynamodb:BatchWriteItem"}, d.grants.tables},
		{[]string{"s3:GetObject", "s3:PutObject", "s3:DeleteObject", "s3:ListBucket"}, d.grants.buckets},
		{[]string{"secretsmanager:GetSecretValue"}, d.grants.secrets},
	} {
		if len(g.arns) > 0 {
			statements = append(statements, pulumi.Map{"Effect": pulumi.String("Allow"),
				"Action": pulumi.ToStringArray(g.actions), "Resource": g.arns})
		}
	}
	if startWorkers && len(d.grants.taskDefinitions) > 0 {
		statements = append(statements,
			pulumi.Map{"Effect": pulumi.String("Allow"), "Action": pulumi.String("ecs:RunTask"), "Resource": d.grants.taskDefinitions},
			pulumi.Map{"Effect": pulumi.String("Allow"), "Action": pulumi.String("iam:PassRole"), "Resource": d.grants.workerRoles})
	}
	_, err := iam.NewRolePolicy(d.ctx, id, &iam.RolePolicyArgs{
		Role:   role.Name,
		Policy: pulumi.JSONMarshal(pulumi.Map{"Version": pulumi.String("2012-10-17"), "Statement": statements}),
	}, d.opts...)
	return err
}

// queues creates every queue (and its DLQ) and adds QUEUE_<NAME> to the env contract.
func (d *deployer) queues() error {
	for _, name := range sortedKeys(d.app.Queues) {
		q := d.app.Queues[name]
		suffix := ""
		if q.FIFO {
			suffix = ".fifo"
		}
		args := &sqs.QueueArgs{Name: pulumi.String(d.name(name) + suffix), FifoQueue: pulumi.Bool(q.FIFO)}
		if v := q.AWS.VisibilityTimeout; v != nil {
			args.VisibilityTimeoutSeconds = pulumi.Int(*v)
		}
		queue, err := sqs.NewQueue(d.ctx, name, args, d.dataOpts()...)
		if err != nil {
			return err
		}
		d.queueARNs[name] = queue.Arn
		d.grants.queues = append(d.grants.queues, queue.Arn)
		d.env[config.EnvKey("QUEUE", name)] = d.reachable(queue.Url)
		if !q.DLQ.Enabled {
			continue
		}
		dlqName := q.DLQ.Name
		if dlqName == "" {
			dlqName = name + "-dlq"
		}
		dlq, err := sqs.NewQueue(d.ctx, name+"-dlq", &sqs.QueueArgs{
			Name: pulumi.String(d.name(strings.TrimSuffix(dlqName, ".fifo")) + suffix), FifoQueue: pulumi.Bool(q.FIFO),
		}, d.dataOpts()...)
		if err != nil {
			return err
		}
		policy := dlq.Arn.ApplyT(func(arn string) string {
			b, _ := json.Marshal(map[string]any{"deadLetterTargetArn": arn, "maxReceiveCount": valueOr(q.MaxReceiveCount, 5)})
			return string(b)
		}).(pulumi.StringOutput)
		if _, err := sqs.NewRedrivePolicy(d.ctx, name, &sqs.RedrivePolicyArgs{QueueUrl: queue.Url, RedrivePolicy: policy}, d.opts...); err != nil {
			return err
		}
	}
	return nil
}

// reachable rewrites a Floci URL so a Lambda container can reach it; other stages pass through.
func (d *deployer) reachable(url pulumi.StringOutput) pulumi.StringOutput {
	if d.stage != "local" {
		return url
	}
	return url.ApplyT(func(u string) string { return strings.Replace(u, "localhost:4566", "host.docker.internal:4566", 1) }).(pulumi.StringOutput)
}

// tables creates DynamoDB tables and adds DATABASE_<NAME> (the table name) to the env contract.
func (d *deployer) tables() error {
	for _, name := range sortedKeys(d.app.Databases) {
		db := d.app.Databases[name]
		if db.Type != "dynamodb" {
			continue
		}
		var attrs dynamodb.TableAttributeArray
		seen := map[string]bool{}
		attr := func(k *config.Key) {
			if k != nil && !seen[k.Name] {
				seen[k.Name] = true
				attrs = append(attrs, dynamodb.TableAttributeArgs{Name: pulumi.String(k.Name), Type: pulumi.String(k.Type)})
			}
		}
		attr(db.PartitionKey)
		attr(db.SortKey)
		var gsis dynamodb.TableGlobalSecondaryIndexArray
		for _, ix := range db.Indexes {
			attr(ix.PartitionKey)
			attr(ix.SortKey)
			keys := dynamodb.TableGlobalSecondaryIndexKeySchemaArray{
				dynamodb.TableGlobalSecondaryIndexKeySchemaArgs{AttributeName: pulumi.String(ix.PartitionKey.Name), KeyType: pulumi.String("HASH")},
			}
			if ix.SortKey != nil {
				keys = append(keys, dynamodb.TableGlobalSecondaryIndexKeySchemaArgs{AttributeName: pulumi.String(ix.SortKey.Name), KeyType: pulumi.String("RANGE")})
			}
			gsis = append(gsis, dynamodb.TableGlobalSecondaryIndexArgs{Name: pulumi.String(ix.Name), KeySchemas: keys, ProjectionType: pulumi.String("ALL")})
		}
		args := &dynamodb.TableArgs{
			Name:                   pulumi.String(d.name(name)),
			BillingMode:            pulumi.String("PAY_PER_REQUEST"),
			HashKey:                pulumi.String(db.PartitionKey.Name),
			Attributes:             attrs,
			GlobalSecondaryIndexes: gsis,
		}
		if db.SortKey != nil {
			args.RangeKey = pulumi.String(db.SortKey.Name)
		}
		t, err := dynamodb.NewTable(d.ctx, name, args, d.dataOpts()...)
		if err != nil {
			return err
		}
		d.env[config.EnvKey("DATABASE", name)] = t.Name
		d.grants.tables = append(d.grants.tables, t.Arn, pulumi.Sprintf("%s/index/*", t.Arn))
	}
	return nil
}

// buckets creates S3 buckets and adds BUCKET_<NAME> (the bucket name) to the env contract.
func (d *deployer) buckets() error {
	d.bucketIDs = map[string]pulumi.IDOutput{}
	d.bucketARNs = map[string]pulumi.StringOutput{}
	for _, name := range sortedKeys(d.app.Buckets) {
		b := d.app.Buckets[name]
		// Emptying a bucket on delete is only ever allowed when deletes are (see allowDataLoss).
		bucket, err := s3.NewBucket(d.ctx, name, &s3.BucketArgs{Bucket: pulumi.String(d.name(name)),
			ForceDestroy: pulumi.Bool(d.stage == "local" || d.in.AllowDelete)}, d.dataOpts()...)
		if err != nil {
			return err
		}
		d.bucketIDs[name], d.bucketARNs[name] = bucket.ID(), bucket.Arn
		d.grants.buckets = append(d.grants.buckets, bucket.Arn, pulumi.Sprintf("%s/*", bucket.Arn))
		d.env[config.EnvKey("BUCKET", name)] = bucket.Bucket
		if b.Public {
			block, err := s3.NewBucketPublicAccessBlock(d.ctx, name, &s3.BucketPublicAccessBlockArgs{
				Bucket: bucket.ID(), BlockPublicAcls: pulumi.Bool(false), BlockPublicPolicy: pulumi.Bool(false),
				IgnorePublicAcls: pulumi.Bool(false), RestrictPublicBuckets: pulumi.Bool(false),
			}, d.opts...)
			if err != nil {
				return err
			}
			policy := bucket.Arn.ApplyT(func(arn string) string {
				b, _ := json.Marshal(map[string]any{"Version": "2012-10-17", "Statement": []map[string]any{
					{"Effect": "Allow", "Principal": "*", "Action": "s3:GetObject", "Resource": arn + "/*"}}})
				return string(b)
			}).(pulumi.StringOutput)
			if _, err := s3.NewBucketPolicy(d.ctx, name, &s3.BucketPolicyArgs{Bucket: bucket.ID(), Policy: policy},
				append(d.opts, pulumi.DependsOn([]pulumi.Resource{block}))...); err != nil {
				return err
			}
		}
		if len(b.CORS) > 0 {
			if _, err := s3.NewBucketCorsConfiguration(d.ctx, name, &s3.BucketCorsConfigurationArgs{
				Bucket: bucket.ID(),
				CorsRules: s3.BucketCorsConfigurationCorsRuleArray{s3.BucketCorsConfigurationCorsRuleArgs{
					AllowedOrigins: pulumi.ToStringArray(b.CORS),
					AllowedMethods: pulumi.ToStringArray([]string{"GET", "PUT", "POST", "HEAD"}),
					AllowedHeaders: pulumi.ToStringArray([]string{"*"}),
					ExposeHeaders:  pulumi.ToStringArray([]string{"ETag"}),
				}},
			}, d.opts...); err != nil {
				return err
			}
		}
	}
	return nil
}

var s3Events = map[string]string{"created": "s3:ObjectCreated:*", "removed": "s3:ObjectRemoved:*"}

// uploadTriggers wires each function's `upload:` trigger. S3 allows one notification
// resource per bucket, so triggers are grouped by bucket.
func (d *deployer) uploadTriggers(fns map[string]*lambda.Function) error {
	byBucket := map[string]s3.BucketNotificationLambdaFunctionArray{}
	deps := map[string][]pulumi.Resource{}
	for _, name := range sortedKeys(d.app.Functions) {
		t := d.app.Functions[name].Upload
		if t == nil {
			continue
		}
		perm, err := lambda.NewPermission(d.ctx, name+"-upload", &lambda.PermissionArgs{
			Action: pulumi.String("lambda:InvokeFunction"), Function: fns[name].Name,
			Principal: pulumi.String("s3.amazonaws.com"), SourceArn: d.bucketARNs[t.Bucket],
		}, d.opts...)
		if err != nil {
			return err
		}
		events := t.Events
		if len(events) == 0 {
			events = []string{"created"}
		}
		var awsEvents []string
		for _, e := range events {
			awsEvents = append(awsEvents, s3Events[e])
		}
		lf := s3.BucketNotificationLambdaFunctionArgs{LambdaFunctionArn: fns[name].Arn, Events: pulumi.ToStringArray(awsEvents)}
		if t.Prefix != "" {
			lf.FilterPrefix = pulumi.String(t.Prefix)
		}
		if t.Suffix != "" {
			lf.FilterSuffix = pulumi.String(t.Suffix)
		}
		byBucket[t.Bucket] = append(byBucket[t.Bucket], lf)
		deps[t.Bucket] = append(deps[t.Bucket], perm)
	}
	for _, bucket := range sortedKeys(byBucket) {
		if _, err := s3.NewBucketNotification(d.ctx, bucket, &s3.BucketNotificationArgs{
			Bucket: d.bucketIDs[bucket], LambdaFunctions: byBucket[bucket],
		}, append(d.opts, pulumi.DependsOn(deps[bucket]))...); err != nil {
			return err
		}
	}
	return nil
}
