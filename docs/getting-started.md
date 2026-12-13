# Getting started

## Install

```sh
brew install vincentri/tap/slsv     # macOS / Linux
npm i -g @slsv/cli                  # or any Node package manager
```

Or download a binary from [GitHub releases](https://github.com/vincentri/slsv/releases). slsv downloads its pinned deploy engine (Pulumi and its plugins) on first use; `slsv setup` does that ahead of time, for CI images and offline machines.

You also need **Docker** (Floci and worker images) and **Node** (handlers and the SDK).

## Start Floci

```sh
docker run -d --name floci -p 4566:4566 -v /var/run/docker.sock:/var/run/docker.sock floci/floci
```

Floci runs Lambda, RDS and ElastiCache as sibling containers, hence the Docker socket.

## Create an app

```sh
slsv init my-app          # one HTTP function
slsv init --demo my-app   # the full reference app: API, queue, jobs, database, cache, site
cd my-app
```

`init` writes `slsv.yml`, a handler, `package.json` with `@slsv/sdk`, and an `AGENTS.md`, then runs your package manager's install. Without a name it scaffolds into the current folder.

## Run it locally

```sh
slsv dev
```

`slsv dev` lints the app, deploys the `local` stage to Floci, prints the API URL, then:

- **Code edits** are rebundled and pushed straight to the changed functions (no full deploy).
- **`slsv.yml` or `.env*` edits**, and edits inside a worker's image folder, trigger a full redeploy.
- **Function logs** stream to your terminal.
- **Sites** run their own dev servers alongside, with the local API URL in their env.

If an edit fails lint, nothing deploys and the previous version keeps running. `slsv dev --once` deploys once and exits, without watching. Stream logs separately with `slsv logs [function]`.

## Lint

```sh
slsv lint          # or --json for machine-readable problems
```

Lint runs before every `dev` and `deploy`. It checks `slsv.yml` against the schema, that every handler file exists and exports its handler, that every `@slsv/sdk` call (`db('x')`, `queue('x')`, …) names a declared resource, and runs your `tsc --noEmit` when the app has a `tsconfig.json`.

## Deploy to AWS

Give the stage a region, then deploy:

```yaml
stages:
  prod:
    aws: { region: us-east-1 }
```

```sh
slsv plan    --stage prod   # preview every change
slsv deploy  --stage prod   # prints the API URL and site URLs
slsv logs    --stage prod   # stream the stage's function logs
slsv destroy --stage prod
```

slsv uses your standard AWS credentials, or the profile in `aws.profile`. Its state lives in your own account (see [State & safety](architecture/state.md)). Every resource is named `<app>-<stage>-<name>`, so several stages share one account. `local` is reserved for `slsv dev`: `plan` and `deploy` reject it (`slsv destroy --stage local` tears the local stage down).

`plan`, `deploy` and `destroy` accept `--json`: progress goes to stderr and stdout carries one JSON result, for CI and agents.

## Next

- [Architecture](architecture/overview.md) for how `slsv.yml` becomes resources.
- [`templates/slsv.example.yml`](https://github.com/vincentri/slsv/blob/main/templates/slsv.example.yml) shows every field with its default.
