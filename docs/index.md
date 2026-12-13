# slsv

**One `slsv.yml` describes the whole app.** `slsv dev` runs it on your laptop against [Floci](https://github.com/flociorg/floci), a local AWS emulator on `:4566`. `slsv deploy --stage prod` ships the same app to AWS. Handler code never changes between the two.

```yaml
# slsv.yml
app: my-app
provider: aws
functions:
  api:
    handler: src/api.handler
    runtime: node24
    http:
      - method: GET
        path: /health
stages:
  prod:
    aws: { region: us-east-1 }
```

```ts
// src/api.ts
import { router, get, json } from "@slsv/sdk";
export const handler = router([get("/health", () => json({ ok: true }))]);
```

## What it is

- **One file, many services.** Functions, HTTP API, queues, events and schedules, DynamoDB, S3, secrets, Fargate workers, static sites, plus Postgres/MySQL and Redis/Valkey for local development.
- **Offline local stage.** The `local` stage always runs every resource on Floci, whatever its provider: no cloud account needed for `slsv dev`.
- **Portable handlers.** Code resolves resources by name (`db('orders')`, `queue('jobs')`) through injected env vars (the [env contract](reference/env-contract.md)). Never an ARN, never a cloud SDK.
- **Pulumi under the hood, invisible.** `slsv.yml` compiles into an in-memory Pulumi program. slsv installs its own pinned Pulumi CLI and keeps the state in your AWS account. No `Pulumi.yaml`, no Pulumi account.
- **Safe by default.** `slsv plan` previews every change. Deleting or replacing a data store is refused unless you pass `--allow-delete`.

## Where to next

<div class="grid cards" markdown>

-   :material-rocket-launch: **[Getting started](getting-started.md)**

    Install, start Floci, run an app locally, deploy a stage.

-   :material-sitemap: **[Architecture](architecture/overview.md)**

    How `slsv.yml` becomes resources, stages, state and safety, secrets, IAM.

-   :material-cog: **[Services](services/lambda.md)**

    Functions, HTTP API, queues and events, stores, SQL and caches, workers, sites.

-   :material-book-open-variant: **[Reference](reference/slsv-yml.md)**

    Generated [`slsv.yml` schema](reference/slsv-yml.md), [env contract](reference/env-contract.md), [`@slsv/sdk` API](reference/sdk/index.md), [CLI](reference/cli/index.md).

</div>
