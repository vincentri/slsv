# slsv

One `slsv.yml` describes your whole app: functions, queues, buckets, databases, caches, workers,
sites and secrets. `slsv dev` runs all of it on your laptop against
[Floci](https://github.com/flociorg/floci), a local AWS emulator. `slsv deploy --stage prod`
ships the same app to AWS. Handler code never changes between the two.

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

## Install

```sh
brew install vincentri/tap/slsv     # macOS / Linux
npm i -g @slsv/cli                  # or any Node package manager
```

Or download a binary from [GitHub releases](https://github.com/vincentri/slsv/releases)
(macOS and Linux, x64 and arm64). slsv downloads its deploy engine on first use; run
`slsv setup` to do that ahead of time (CI images).

You also need **Docker** (Floci and worker images) and **Node** (your handlers and the SDK).

## Start Floci

```sh
docker run -d --name floci -p 4566:4566 -v /var/run/docker.sock:/var/run/docker.sock floci/floci
```

## Create and run an app

```sh
slsv init my-app          # one HTTP function; --demo for the full reference app
cd my-app
slsv dev                  # deploys to Floci, hot-reloads code, streams logs
```

## Deploy

```sh
slsv plan   --stage prod  # preview
slsv deploy --stage prod
slsv logs   --stage prod
slsv rollback --stage prod  # previous build's function code
slsv destroy --stage prod
```

Uses your standard AWS credentials (or `aws.profile`). State lives in your own account, in an
S3 bucket slsv creates. Deleting or replacing a data store is refused unless `--allow-delete`.

## Commands

```
slsv init [--demo] [name]     create an app
slsv dev [--once]             run the app on Floci, reload on edits
slsv lint [--json]            check slsv.yml and handlers
slsv schema                   JSON Schema of slsv.yml
slsv plan|deploy|destroy --stage <s> [--json] [--allow-delete]
slsv rollback --stage <s> [--to <build> | --list]
slsv logs [--stage s] [function]
slsv setup                    pre-download the engine and plugins
slsv version
```

## slsv.yml

Every field, with its default and a one-line note: [`templates/slsv.example.yml`](templates/slsv.example.yml).
The canonical reference app is [`templates/demo`](templates/demo) (`slsv init --demo`).

## Handler code

Handlers use [`@slsv/sdk`](sdks/node), never a cloud SDK, and refer to resources by their name
in `slsv.yml`:

```ts
import { db, queue, storage, cache, secret, worker, emit } from "@slsv/sdk";

await db("orders").put({ id: "1" });
await queue("jobs").send({ userId: "123" });
await storage("uploads").put("file.txt", "hello");
await cache("session").set("k", "v");
const key = await secret("STRIPE_KEY");
await worker("clip").run({ videoId: "v1" });
await emit("order.placed", { id: "1" });
```

## Working on slsv

```
cmd/slsv/        the CLI (Go)
internal/        config, lint, build (esbuild), engine (Pulumi), dev loop, scaffold
sdks/node/       @slsv/sdk
templates/       slsv.example.yml and the demo app
npm/             the @slsv/cli npm wrapper
docs/            docs site, ADRs (docs/adr)
```

```sh
go build ./cmd/slsv && go test ./...           # CLI
go test -tags integration ./internal/...       # against a running Floci
pnpm install && pnpm --filter @slsv/sdk build  # SDK
pnpm build:docs                                # docs site
```

Releases: `gh workflow run release.yml -f version=X.Y.Z` (CLI) and `release-sdk.yml` (SDK).

## License

MIT
