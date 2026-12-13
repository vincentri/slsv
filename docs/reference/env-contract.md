# Env contract

The env contract is the set of environment variables slsv injects into every handler and
worker. It is the only way an SDK finds the app's resources, so any language's SDK can be
written from this page alone. See ADR 0006.

**Contract version: 1.** slsv injects it as `SLSV_CONTRACT=1`. An SDK must refuse to start,
with a clear error, when `SLSV_CONTRACT` is higher than the highest version it supports. New
optional variables don't bump the version; renaming, removing, or changing the meaning or
format of a variable does.

## Naming

A resource's variable is `<PREFIX>_<NAME>`: the resource name from `slsv.yml`, uppercased,
with `-` replaced by `_`. `databases.order-items` becomes `DATABASE_ORDER_ITEMS`. Two resource
names that map to the same variable (`a-b` and `a_b`) are a config error.

## Always set

| Variable | Value |
|---|---|
| `SLSV_CONTRACT` | Contract version, e.g. `1` |
| `SLSV_APP` | The `app:` name. `emit()` uses `<SLSV_APP>.<SLSV_STAGE>` as the event source. |
| `SLSV_STAGE` | The stage name, e.g. `local`, `prod`, `pr-42` |
| `AWS_ENDPOINT_URL` | Set on the `local` stage only, pointing at Floci (e.g. `http://host.docker.internal:4566`). AWS SDKs read it natively. Unset elsewhere. |

## Per resource

| Kind | Variable | Value |
|---|---|---|
| dynamodb database | `DATABASE_<NAME>` | Table name |
| postgres / mysql database | `DATABASE_<NAME>` | Connection URL, `postgres://user:pass@host:port/db` or `mysql://…` |
| cache | `REDIS_<NAME>` | Connection URL, `redis://host:port` or `rediss://…` (TLS, e.g. Upstash) |
| queue | `QUEUE_<NAME>` | Queue URL |
| bucket | `BUCKET_<NAME>` | Bucket name |
| secret | `SECRET_<NAME>` | Where the value is stored (a Secrets Manager id), never the value. The SDK fetches the value. |
| worker | `WORKER_<NAME>` | JSON with what's needed to start a run (cluster, task definition, network). Opaque to app code; only the SDK reads it. |

## Workers only

| Variable | Value |
|---|---|
| `SLSV_PAYLOAD` | JSON payload passed to `worker(name).run(payload)` |
| `SLSV_MAX_RUNTIME` | Seconds the worker may run before it must stop itself |

## Sites

A site's dev server (`local` stage) and its build (cloud stages) get the stage's API base URL
as `SLSV_API_URL`, `VITE_SLSV_API_URL` and `NEXT_PUBLIC_SLSV_API_URL`, so Vite and Next.js
expose it to browser code. Vercel sites
get the full contract above for their server code.
