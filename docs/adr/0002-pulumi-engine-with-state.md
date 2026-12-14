---
status: accepted
---

# Pulumi is the provisioning engine, and slsv keeps state

slsv used to provision with hand-written, idempotent AWS SDK calls and no state file. Adding providers beyond AWS (Vercel, Upstash, Neon) would have meant hand-writing get-or-create, diff, prune and locking for each one. We now compile `slsv.yml` into an in-memory Pulumi program and run it through the Automation API. Pulumi's preview, up, refresh and destroy replace our own plan, reconcile, prune and deploy lock. This reverses the old "no state file" invariant: state is slsv-managed and invisible to the user, kept in `.slsv/state` for the `local` stage and in an S3 bucket per app for other stages.

## Considered Options

- **Stay stateless with direct API calls.** Rejected: every provider would need its own diff/prune/lock code, and the curated provider list would grow slowly.
- **Pulumi Cloud for state.** Rejected: users would need a Pulumi account. The backend is a URL, so a hosted slsv backend can be added later.

## Consequences

- Users never see Pulumi: no `Pulumi.yaml`, no Pulumi account, no Pulumi commands. slsv installs a pinned Pulumi CLI and plugins itself (`slsv setup` pre-warms them for offline agents and CI).
- Editing handler code in `slsv dev` bypasses Pulumi and pushes code directly (`updateFunctionCode`), because a Pulumi update takes seconds.
- Neon and Upstash are custom resources served by the `slsv` binary itself, because their registry packages are deprecated (`pulumi-neon`) or stale (`@upstash/pulumi`).
- Pulumi and `pulumi-aws` are Apache 2.0, which permits a commercial hosted service later. Each new third-party provider gets a license check.
- License check, Neon and Upstash (SLSV-10): slsv talks to both through their public HTTP APIs with the user's own API keys, so only their terms of service apply to the user's account, and no provider code ships in slsv. The Pulumi providers for them are not used (`pulumi-neon` is deprecated, `@upstash/pulumi` unmaintained); slsv serves its own resources through `pulumi-go-provider` (Apache 2.0). Migrations reach Neon through `pgx` (MIT).
