# State & safety

`slsv.yml` is the source of truth. slsv compiles it into a Pulumi program, and Pulumi compares it with the **state** recorded by the previous run to work out what to create, update, replace or delete. You never touch the state directly.

## Where state lives

| Stage | Backend | Encryption passphrase |
|---|---|---|
| `local` | `.slsv/state/` in the app folder | fixed (`slsv-local`) |
| any cloud stage | S3 bucket `slsv-<app>-<account>-<region>` in the stage's AWS account | SSM SecureString `/slsv/<app>/state-passphrase` |

On the first cloud deploy, slsv creates the state bucket (private, versioned, public access blocked) and a random passphrase. The passphrase encrypts secret values inside the state; losing it makes the state unreadable. Everyone with access to the account (and those two resources) shares the same state, so a teammate or CI can deploy the same stage. Each stage is its own Pulumi stack in that bucket.

`.slsv/` is in the scaffolded `.gitignore`. Deleting `.slsv/state` makes slsv forget the local stage; restarting Floci makes Floci forget it. Either way the next `slsv dev` recreates what's missing.

## Plan

```sh
slsv plan --stage prod          # Pulumi preview, nothing changes
slsv plan --stage prod --json   # {"changes": [{"op", "type", "name"}, ...], "problems": [...], "ok": true}
```

`op` is Pulumi's operation: `create`, `update`, `delete`, `replace` (and its variants), etc. A resource removed from `slsv.yml` shows up as `delete`.

## Deploy

`slsv deploy --stage prod` lints, bundles, builds worker images, previews, then runs the update. Removing a resource from `slsv.yml` deletes it on the next deploy; there is no separate prune step.

## Data stores are protected

On cloud stages these resources are **data stores**: DynamoDB tables, S3 buckets, SQS queues, RDS instances and ElastiCache replication groups. They are created with Pulumi's `protect` flag, and the deploy previews first. If the preview would delete or replace one, the deploy stops before touching anything:

```
this would destroy data:
  delete orders (aws:dynamodb/table:Table)
re-run with --allow-delete if that's intended
```

A replace counts as a delete: changing a table's key or a queue's `fifo` would recreate it empty.

`--allow-delete` lifts protection for that run, and lets S3 buckets be emptied so they can be deleted. Use it when the loss is intended:

```sh
slsv deploy  --stage prod --allow-delete
slsv destroy --stage prod --allow-delete
```

`slsv destroy` follows the same rule: without `--allow-delete` it refuses to remove a stage that holds data stores and lists them. With it, every resource goes and the stack's state is removed.

Site buckets are not data stores: their content is rebuilt on every deploy, so removing a site never needs `--allow-delete`. (Bucket names starting with `site-` are reserved for them.)

On the `local` stage, `slsv dev` replaces and deletes data stores freely, and buckets are emptied on delete. `slsv destroy --stage local` removes everything without asking: local data is disposable.

## Rollback

Every cloud deploy keeps its function code (the bundled zips) in the state bucket, under
`builds/<stage>/<build>/`. The newest 10 builds per stage are kept.

```sh
slsv rollback --stage prod --list        # kept builds, newest first
slsv rollback --stage prod               # redeploy the build before the latest
slsv rollback --stage prod --to 20261213-174156.190
```

A rollback redeploys **function code only**, with your current `slsv.yml`, and never rebuilds,
so it works even when the source has moved on. Data, infrastructure config, workers and sites
stay as they are. A function added after that build can't be rolled back: deploy instead.
`slsv destroy` deletes the stage's builds along with everything else.

## Concurrent runs

Pulumi locks the stack while an update runs, so two deploys of the same stage can't interleave. Different stages never share a lock.
