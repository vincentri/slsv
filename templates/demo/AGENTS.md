# AGENTS.md — how this app works (slsv)

This app is described by one file, `slsv.yml`: functions, queues, buckets, databases, caches,
workers, sites, secrets. `slsv dev` runs the whole stack on your machine against Floci (a local
AWS emulator on :4566, no AWS account needed). `slsv deploy --stage <name>` deploys the same app
to real providers. Handler code never changes between the two.

## Commands

- `slsv dev` — deploy to Floci, then hot-reload: code edits push in seconds, `slsv.yml` and
  `.env*` edits redeploy. Streams function logs and runs each site's dev server.
- `slsv lint [--json]` — check `slsv.yml` and handlers. Run it after every change.
- `slsv schema` — JSON Schema of `slsv.yml`. Read it instead of guessing fields.
- `slsv plan --stage <s> [--json]` — preview a cloud deploy.
- `slsv deploy --stage <s> [--json]` — deploy. Deleting or replacing a data store (table,
  bucket, database, cache, queue) is refused unless `--allow-delete`.
- `slsv destroy --stage <s>` — tear a stage down (same `--allow-delete` rule).
- `slsv logs [--stage <s>] [function]` — stream function logs.
- `slsv rollback --stage <s> [--to <build> | --list]` — redeploy an earlier build's function code.

Add `--json` to `lint`, `plan`, `deploy`, `destroy` and `rollback` for machine-readable output
(problems print as `[]` when there are none).

Stage `local` is `slsv dev`. Every other stage is a cloud stage and needs `aws.region` (usually
under `stages.<s>.aws`). Resources are named `<app>-<stage>-<name>`.

## Golden rule: handlers use `@slsv/sdk`, never a provider SDK

Resolve resources by their name in `slsv.yml`. slsv injects where each one lives, so the code
runs unchanged locally and in the cloud:

- `db('links')` — key-value table (`databases: { links: { type: dynamodb, ... } }`)
- `sql('main')` — Postgres/MySQL (`databases: { main: { type: postgres } }`)
- `queue('jobs')` — `queues: { jobs: {} }`
- `storage('media')` — `buckets: { media: {} }`
- `cache('session')` — `caches: { session: { type: valkey } }`
- `worker('clip').run(payload)` — start a container job (`workers: { clip: { image: ./worker } }`)
- `secret('STRIPE_KEY')` — `secrets: [STRIPE_KEY]`
- `emit('order.placed', detail)` — functions with `on: order.placed` receive it

A name in code that isn't declared in `slsv.yml` fails `slsv lint`.

## HTTP: one function, many routes, the SDK router

```ts
import { router, get, json } from "@slsv/sdk";
export const handler = router([
  get("/health", () => json({ ok: true })),
  get("/links/{id}", (req) => json({ id: req.params.id })),
]);
```

Don't add Express or Hono. Split functions by trigger (`http`, `queue`, `schedule`, `on`,
`upload`), not by feature: one warm HTTP function beats many cold ones.

## Secrets and env

- Secret names go in `secrets:`; values come from the environment (CI), then `.env.local`
  (local stage only), `.env.<stage>`, `.env` (first wins). Never commit them.
- Plain config per function: `functions.<fn>.env: { KEY: value }`.

## SQL schema changes

Postgres/MySQL: put migrations in the folder `databases.<n>.migrations` names (e.g.
`drizzle-kit generate` output). Never edit an applied migration; add a new file. `slsv dev`
applies a new file when it's saved.

## CI

`.github/workflows/deploy.yml` deploys `main` to `prod`; `preview.yml` deploys each pull request
to `pr-<number>` and destroys it on close. AWS access is GitHub OIDC (`AWS_ROLE_ARN` repo
variable). New secrets must also be added to the workflows' `env:`.

## Layout

- `backend/` — handlers.
- `frontend/` — a site (`sites:`); its build gets the API URL as `VITE_SLSV_API_URL`.
- `slsv.yml` — the source of truth. Remove a resource there and the next deploy removes it.

Every field, with defaults: `slsv schema`, or slsv's `slsv.example.yml`.
