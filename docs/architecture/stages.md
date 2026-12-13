# Stages

A stage is one deployed copy of the app. Its name goes into every resource name (`<app>-<stage>-<name>`) and into functions as `SLSV_STAGE`, so any number of stages (`staging`, `prod`, `pr-42`) share one AWS account. Stage names use lowercase letters, digits and dashes, starting with a letter.

## `local` and cloud stages

| | `local` | any other name |
|---|---|---|
| Commands | `slsv dev`, `slsv dev --once` | `slsv plan / deploy / destroy --stage <name>` |
| Runs on | Floci (`localhost:4566`), whatever each resource's `provider:` | real providers (AWS today) |
| Needs | Docker + Floci, no cloud account | `aws.region`, AWS credentials |
| State | `.slsv/state` in the app folder | an S3 bucket in the stage's AWS account |
| Data stores | freely replaced and deleted | protected, see [State & safety](state.md) |
| Sites | each site's dev server runs locally | built and uploaded to S3 |

`local` is reserved for `slsv dev`: `plan` and `deploy` reject it. `slsv destroy --stage local` tears the local stage down. There is no `--target` flag; the command decides where the app runs.

## Cloud stage settings

Every cloud stage needs `aws.region`; lint fails without it. slsv never falls back to the shell's region, so every deploy of a stage hits the same region and the same state. `aws.profile` picks the AWS profile, and so the account:

```yaml
aws:
  region: eu-west-1
stages:
  prod:
    aws:
      profile: my-company-prod   # prod in its own account
```

Without `aws.profile`, slsv uses the standard AWS credential chain (env vars, default profile, SSO, instance role).

## Per-stage overrides

`stages.<name>` is merged over the rest of `slsv.yml` when that stage runs:

- mappings merge key by key,
- scalars and lists replace,
- `key: null` removes the base key.

```yaml
functions:
  worker:
    runtime: node24
    handler: src/worker.handler
    queue: { name: jobs }
  cron:
    runtime: node24
    handler: src/cron.handler
    schedule: rate(5 minutes)

stages:
  prod:
    aws: { region: us-east-1 }
    functions:
      worker:
        timeout: 300           # only prod gets the longer timeout
  local:
    functions:
      cron:
        schedule: null         # don't run the cron on the laptop
```

Unknown fields are reported for every stage's overlay on every run, not only when that stage deploys, so a typo in `stages.prod` shows up during `slsv dev`.

## `.env` files

`.env` files hold the values of the names listed under `secrets:`, and nothing else: slsv doesn't load them into its own environment or into function env. For each secret the first file that defines it wins:

| Stage | Files read, highest precedence first |
|---|---|
| `local` | `.env.local`, `.env` |
| `<stage>` | `.env.<stage>`, `.env` |

`.env.local` is never read for a cloud stage. A declared secret with no value in any of those files fails the deploy. In `slsv dev`, editing any `.env*` file redeploys. See [Secrets](secrets.md).

Plain configuration goes in a function's `env:` instead, overridden per stage like any other field.
