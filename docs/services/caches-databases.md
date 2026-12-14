# SQL databases & caches

Postgres, MySQL and Redis/Valkey. On the `local` stage they run on Floci; on cloud stages Postgres runs on Neon and caches on Upstash, or you bring a connection string.

## Local stage

```yaml
databases:
  primary:
    type: postgres                   # postgres | mysql
    name: primary                    # SQL database name (default: the resource name)
    seed: ./schema.sql               # run once, after migrations
    migrations: ./drizzle            # applied in name order, each once

caches:
  session:
    type: valkey                     # valkey | redis
```

On `slsv dev`, whatever the resource's `provider:`, slsv creates each database as an RDS instance and each cache as an ElastiCache replication group through Floci's AWS APIs. Floci runs them as Docker containers. Functions get:

| Resource | Variable | Value |
|---|---|---|
| postgres / mysql | `DATABASE_<NAME>` | `postgres://slsv:slsv-local@<host>:<port>/<db>` (or `mysql://…`) |
| cache | `REDIS_<NAME>` | `redis://<container-ip>:6379` |

```ts
import { sql, sqlExpr, cache } from "@slsv/sdk";

const db = sql("primary");                  // Drizzle client; dialect from the URL scheme
await db.execute(sqlExpr`select 1`);

await cache("session").set("k", "v");
```

`sql(name, { schema })` returns a typed [Drizzle](https://orm.drizzle.team) client. `cache(name)` speaks the Redis protocol. See the [SDK reference](../reference/sdk/index.md).

`migrations` applies every `.sql` file in that folder, in name order, on each `slsv dev`/deploy; applied files are recorded in a `slsv_migrations` table and never run again. That's the folder `drizzle-kit generate` writes, so a Drizzle schema works as is (its `--> statement-breakpoint` markers are handled). Postgres migrations run in a transaction; MySQL can't roll back DDL, so a MySQL migration that fails halfway must be fixed by hand. Saving a new migration during `slsv dev` applies it.

`seed` runs once, after migrations, and is recorded in `slsv_migrations` like them: a recreated database is seeded again. Locally both run through `docker exec` into the database container; on Neon, over the connection string. Local data is disposable: deleting or recreating a database or cache needs no flag.

Floci reports `localhost` for cache endpoints, which a Lambda container can't reach, so slsv looks up the Valkey container's bridge IP instead.

## Cloud stages

Functions run outside a VPC and couldn't reach an RDS instance or ElastiCache cluster on real AWS without a NAT gateway (ADR 0004). So `slsv lint --stage prod` rejects `postgres`, `mysql`, `redis` and `valkey` resources whose provider is `aws`:

```
error   databases.primary.provider: functions can't reach an AWS-hosted postgres on stage "prod" (no VPC)
        hint: use `provider: neon`, or put a connection string in `secrets:`
```

The schema already accepts the hosted providers:

```yaml
databases:
  primary:
    type: postgres
    provider: neon                   # local stage: Postgres on Floci

caches:
  session:
    type: valkey
    provider: upstash                # local stage: Valkey on Floci
```

On a cloud stage:

- **Neon.** One Neon project per app, `slsv-<app>`, created in the app's AWS region on first deploy. Each stage gets its own branch per database, `<stage>-<name>`, so stages never share data. `DATABASE_<NAME>` is the branch's pooled connection string. `migrations` and `seed` run against it after each deploy. Destroying the stage deletes its branches (with `--allow-delete`); the project stays.
- **Upstash.** A Redis database named `<app>-<stage>-<name>` with the app's region as primary region. `REDIS_<NAME>` is its `rediss://` URL (TLS).

Both are data stores: deleting or replacing one needs `--allow-delete`, like a DynamoDB table. Switching a database's or cache's provider never moves data: the deploy reports the old store and stops. With `--allow-delete` the old store is deleted and a new, empty one is created; copy the data yourself first. Changing the AWS region replaces both too.

Each stage and database is its own Neon branch with its own compute, so Neon's branch and compute limits apply to stages × databases.

Credentials are asked for once and saved in SSM, like the Cloudflare token (see [Secrets](../architecture/secrets.md)), or read from the environment:

| Provider | Variable | Value |
|---|---|---|
| Neon | `NEON_API_KEY` | an organization API key (Neon console → Organization settings → API keys) |
| Upstash | `UPSTASH_TOKEN` | `<account email>:<api key>` (Upstash console → Account → Management API) |

They reach slsv's engine through its environment only, never its state. Neon offers the regions `us-east-1`, `us-east-2`, `us-west-2`, `eu-central-1`, `eu-west-2`, `sa-east-1`, `ap-southeast-1` and `ap-southeast-2`; deploying an app in another region with a Neon database fails with that list.

Anything else hosted: a connection string in `secrets:` and your own driver. See [Secrets → Hosted databases](../architecture/secrets.md#hosted-databases).

MySQL has no hosted provider planned; on cloud stages it is bring-your-own URL only.

## RDS and ElastiCache settings

`databases.<n>.aws.instanceClass` (default `db.t3.micro`), `aws.storage` (GB, default 20), `caches.<n>.aws.nodeType` (default `cache.t3.micro`) and `aws.nodes` (1-5) are passed to Floci.
