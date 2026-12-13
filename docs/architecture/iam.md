# IAM

slsv creates the roles; you never write a policy.

## Functions role

One role per app and stage, `<app>-<stage>-functions`, assumed by every function of that stage. It gets:

- `AWSLambdaBasicExecutionRole` (CloudWatch Logs).
- An inline policy, `functions-data`, scoped to **exactly this stage's resources** by ARN:

| Resource | Actions |
|---|---|
| queues | `sqs:SendMessage`, `ReceiveMessage`, `DeleteMessage`, `GetQueueAttributes`, `GetQueueUrl` |
| DynamoDB tables | `dynamodb:GetItem`, `PutItem`, `UpdateItem`, `DeleteItem`, `Query`, `Scan`, `BatchGetItem`, `BatchWriteItem` |
| buckets (and their objects) | `s3:GetObject`, `PutObject`, `DeleteObject`, `ListBucket` |
| secrets | `secretsmanager:GetSecretValue` |
| default event bus | `events:PutEvents` (for `emit()`) |
| workers | `ecs:RunTask` on the workers' task definitions, `iam:PassRole` on the workers role |

A statement is only added when the stage has resources of that kind. Every function gets the same grants; there is no per-function resource list.

Postgres/MySQL and caches are reached over the network with the connection URL in `DATABASE_<NAME>` / `REDIS_<NAME>`, not through IAM.

## Workers role

When the app has `workers:`, a second role, `<app>-<stage>-workers`, is assumed by the Fargate tasks. It has `AmazonECSTaskExecutionRolePolicy` (pull the image, write logs) and the same data policy as functions (`workers-data`), minus the right to start other workers.

## Other permissions

Triggers are granted with resource policies on the function, not on the role: API Gateway, EventBridge rules and S3 upload notifications each get a `lambda:InvokeFunction` permission for their own source.

## Locally

Floci accepts the same roles and policies, so the local stage runs the same IAM resources. Whether Floci enforces them is up to Floci; don't rely on local runs to catch a missing grant.
