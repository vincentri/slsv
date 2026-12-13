# The local stage always runs on Floci; providers apply only to other stages

A resource's provider (Upstash, Neon, Vercel, …) only applies to non-local stages. The `local` stage runs every resource on Floci through the native AWS APIs, whatever its provider: an Upstash cache runs as Valkey, a Neon database as RDS Postgres, both reached through the same env contract. This keeps `slsv dev` offline and account-free, which is the main thing that sets slsv apart from SST (whose dev mode needs a deployed AWS stage). It amends the old hard rule that every resource runs in Floci: that rule now holds for the `local` stage only.

## Consequences

- The `--target` flag is gone. `slsv dev` (and `slsv dev --once`, which deploys without watching) is always Floci; `slsv deploy --stage <name>` always uses real providers. Stage name `local` is reserved and rejected by `deploy`.
- Local behaviour can differ slightly from production for providers emulated by a different engine (e.g. Upstash rate limits). That is accepted.
