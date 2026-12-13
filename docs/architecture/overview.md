# Architecture overview

## The pipeline

Every command starts the same way:

1. **Parse** `slsv.yml`, with the `stages.<stage>` overlay applied ([Stages](stages.md)).
2. **Lint**: schema validation, handler files and exports, `@slsv/sdk` calls against declared resources, your `tsc --noEmit`, and per-stage rules (a cloud stage needs `aws.region`; AWS-hosted SQL and caches are refused off the local stage).
3. **Build**: each function is bundled by esbuild into one minified CommonJS `handler.js` with every dependency inlined (`@slsv/sdk` and `@aws-sdk/*` included), zipped under `.slsv/build/`. Worker images are built with `docker build`.
4. **Run**: the app compiles into an in-memory Pulumi program, run through the Pulumi Automation API (`up`, `preview` or `destroy`). After a deploy, static sites are built and uploaded.

The local stage and cloud stages run the same program. The only differences are the AWS provider (Floci endpoints vs your account) and a few local-only workarounds.

## Pulumi, invisible

There is no `Pulumi.yaml`, no Pulumi account and no Pulumi command to learn. slsv installs the Pulumi CLI version matching its own SDK under `~/.pulumi/versions/` on first use, plus the provider plugins it needs (`slsv setup` does this ahead of time). State is kept per stage; see [State & safety](state.md).

## Naming

Every resource is named `<app>-<stage>-<name>`: Lambda `my-app-prod-api`, queue `my-app-prod-jobs`, table `my-app-prod-orders`. Stages coexist in one account without colliding. `tags:` from `slsv.yml` are applied to every AWS resource as provider default tags.

## The env contract

Handlers never see an ARN or a URL in code. slsv injects one env var per resource (`DATABASE_<NAME>`, `QUEUE_<NAME>`, `BUCKET_<NAME>`, `REDIS_<NAME>`, `SECRET_<NAME>`, `WORKER_<NAME>`) plus `SLSV_CONTRACT`, `SLSV_APP` and `SLSV_STAGE` into every function and worker. `@slsv/sdk` resolves `db('orders')` from `DATABASE_ORDERS`. The full spec is the [env contract](../reference/env-contract.md).

## The local stage and Floci

The `local` stage (`slsv dev`) always runs on [Floci](https://github.com/flociorg/floci) at `localhost:4566`, whatever a resource's `provider:`. Every resource is created through its native AWS API: Lambda, API Gateway, SQS, EventBridge, DynamoDB, S3, Secrets Manager, IAM, CloudWatch Logs, ECS/ECR for workers, RDS for Postgres/MySQL and ElastiCache for Redis/Valkey. No sidecar containers.

A Lambda runs inside a container where `localhost` is the container itself. So on the local stage functions get `AWS_ENDPOINT_URL=http://host.docker.internal:4566`, and resource URLs Floci returns with `localhost:4566` (an SQS queue URL, for example) are rewritten to `host.docker.internal:4566`. Caches are reached by their container's IP on Docker's bridge network.

## Providers

`provider:` at the top level is required (no default) and picks where resources run. A resource can set its own `provider:`. The schema knows `aws`, `vercel`, `upstash` and `neon`; lint says which provider can host which kind of resource. Today:

| Resource | Cloud stages |
|---|---|
| functions, queues, buckets, DynamoDB, secrets, workers | AWS |
| sites with `provider: aws` | AWS (S3, optionally CloudFront) |
| sites with `provider: vercel` | not deployed yet (skipped with a notice) |
| postgres / mysql / caches | not deployable yet: AWS-hosted ones are refused by lint, Neon/Upstash are not wired yet |

On the local stage all of them run on Floci. See [SQL & caches](../services/caches-databases.md) and [Sites](../services/sites.md).

## Source layout

```
cmd/slsv/          the CLI entry point (commands and flags)
internal/config    slsv.yml schema, validation, stage overlays
internal/lint      handler, SDK-call and typecheck checks
internal/build     esbuild bundling
internal/engine    the Pulumi program, state backends, plan, data-loss gate
internal/dev       the `slsv dev` loop, log tailing, site dev servers
internal/creds     provider tokens (Cloudflare)
sdks/node          @slsv/sdk
templates/         slsv.example.yml and the demo app
```
