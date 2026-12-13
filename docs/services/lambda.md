# Functions (Lambda)

Each entry under `functions:` becomes one AWS Lambda named `<app>-<stage>-<name>`. Functions always run on AWS (Floci on the `local` stage).

```yaml
functions:
  api:
    runtime: node24                  # required: node22 | node24
    handler: ./src/api.handler       # <file without extension>.<export>
    timeout: 30                      # seconds, 1-900 (default 30)
    memory: 256                      # MB, 128-10240 (default 256)
    env:
      LOG_LEVEL: debug
    http:
      - { method: GET, path: /orders }
    aws:
      architecture: arm64            # arm64 (default) | x86_64
      ephemeralStorage: 512          # /tmp in MB, 512-10240
      reservedConcurrency: 10
```

Every field and its default: [`templates/slsv.example.yml`](https://github.com/vincentri/slsv/blob/main/templates/slsv.example.yml).

## Triggers

A function can have any combination of:

| Field | Invoked by | Page |
|---|---|---|
| `http:` | routes on the shared HTTP API | [HTTP API](api-gateway.md) |
| `queue: { name }` | messages on a declared queue | [Queues & events](queues-events.md) |
| `schedule:` | `rate(...)` or `cron(...)` | [Queues & events](queues-events.md) |
| `on:` / `aws.eventPattern` | events published with `emit()` | [Queues & events](queues-events.md) |
| `upload:` | objects created/removed in a declared bucket | [Storage](stores.md) |

A function with no trigger can still be called by other code through the AWS API; slsv doesn't add one.

## Bundling

slsv bundles each handler with esbuild (built into the Go binary, no Node toolchain needed for the bundle itself): `<file>.ts` and everything it imports, `@slsv/sdk` and the AWS SDK included, into one minified CommonJS `handler.js` (Node, ES2023, names kept for stack traces). Nothing is marked external, so there is no `node_modules` in the zip and no layer. Zips are written to `.slsv/build/`.

Handlers are TypeScript files; the handler path names the file without its `.ts` extension.

For functions with `http:` routes, slsv wraps the export: an uncaught error, or a module that fails to load, returns a JSON `500` (with the error message) instead of an API Gateway error. Other triggers still throw, so Lambda retries and dead-letters the event.

## Environment

Every function gets the [env contract](../reference/env-contract.md): `SLSV_CONTRACT`, `SLSV_APP`, `SLSV_STAGE`, one variable per resource (`DATABASE_*`, `QUEUE_*`, `BUCKET_*`, `REDIS_*`, `SECRET_*`, `WORKER_*`), and on the `local` stage `AWS_ENDPOINT_URL` pointing at Floci. Your own `env:` is added on top. Secret values are never in the env: see [Secrets](../architecture/secrets.md).

## Logs

Each function has a CloudWatch log group `/aws/lambda/<app>-<stage>-<name>`, kept for `logRetentionDays` (default 14; `0` keeps them forever). `slsv dev` streams them; `slsv logs [--stage s] [function]` streams them on demand.

## Permissions

All functions of a stage share one role. See [IAM](../architecture/iam.md).

## Lint

Before every `dev`, `plan` and `deploy`, slsv checks that each handler file exists and exports its handler, that every `@slsv/sdk` call names a declared resource, and runs `tsc --noEmit` when the app has a `tsconfig.json` and TypeScript installed. `slsv lint [--stage s] [--json]` runs the same checks alone.

## Not supported yet

- `aws.provisionedConcurrency` is accepted by the schema but the deploy fails with "isn't supported yet".
- Runtimes other than Node.
