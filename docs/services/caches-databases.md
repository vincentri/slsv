# SQL databases & caches

Postgres, MySQL and Redis/Valkey. Today they run on the **`local` stage only**; cloud stages need a hosted provider or a connection string you bring.

## Local stage

```yaml
databases:
  primary:
    type: postgres                   # postgres | mysql
    name: primary                    # SQL database name (default: the resource name)
    seed: ./schema.sql               # run once, when the database is first created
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

`seed` runs after migrations, only when the instance is created, not on later deploys. Both run through `docker exec` into the database container. Local data is disposable: deleting or recreating a database or cache needs no flag.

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

These pass lint, and work on the `local` stage. **Deploying them to a cloud stage isn't implemented yet:** the deploy stops with `provider "neon" on non-local stages isn't supported yet`. Until it is, use a hosted database or cache through a connection string in `secrets:` and your own driver. See [Secrets → Hosted databases](../architecture/secrets.md#hosted-databases).

MySQL has no hosted provider planned; on cloud stages it is bring-your-own URL only.

## RDS and ElastiCache settings

`databases.<n>.aws.instanceClass` (default `db.t3.micro`), `aws.storage` (GB, default 20), `caches.<n>.aws.nodeType` (default `cache.t3.micro`) and `aws.nodes` (1-5) are passed to Floci.
