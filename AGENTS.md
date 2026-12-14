<!-- headroom:rtk-instructions -->

# RTK (Rust Token Killer) - Token-Optimized Commands

When running shell commands, **always prefix with `rtk`**. This reduces context
usage by 60-90% with zero behavior change. If rtk has no filter for a command,
it passes through unchanged — so it is always safe to use.

## Key Commands

```bash
# Git (59-80% savings)
rtk git status          rtk git diff            rtk git log

# Files & Search (60-75% savings)
rtk ls <path>           rtk read <file>         rtk grep <pattern>
rtk find <pattern>      rtk diff <file>

# Test (90-99% savings) — shows failures only
rtk pytest tests/       rtk cargo test          rtk test <cmd>

# Build & Lint (80-90% savings) — shows errors only
rtk tsc                 rtk lint                rtk cargo build
rtk prettier --check    rtk mypy                rtk ruff check

# Analysis (70-90% savings)
rtk err <cmd>           rtk log <file>          rtk json <file>
rtk summary <cmd>       rtk deps                rtk env

# GitHub (26-87% savings)
rtk gh pr view <n>      rtk gh run list         rtk gh issue list

# Infrastructure (85% savings)
rtk docker ps           rtk kubectl get         rtk docker logs <c>

# Package managers (70-90% savings)
rtk pip list            rtk pnpm install        rtk npm run <script>
```

## Rules

- In command chains, prefix each segment: `rtk git add . && rtk git commit -m "msg"`
- For debugging, use raw command without rtk prefix
- `rtk proxy <cmd>` runs command without filtering but tracks usage
- **Never delete examples** (demo templates, `slsv.example.yml`, scaffold templates, reference apps). They are documentation, not dead code. Add a `ponytail:` deprecation comment instead of deletion.
- **Every schema change syncs to `slsv.example.yml`.** Adding, renaming, removing, or changing a field in `internal/config` MUST update `templates/slsv.example.yml` in the same change — show the new knob, its default, and a one-line note.

## graphify

This project has a knowledge graph at graphify-out/ with god nodes, community structure, and cross-file relationships.

When the user types `/graphify`, use the installed graphify skill or instructions before doing anything else.

Rules:
- For codebase questions, first run `graphify query "<question>"` when graphify-out/graph.json exists. Use `graphify path "<A>" "<B>"` for relationships and `graphify explain "<concept>"` for focused concepts.
- Dirty graphify-out/ files are expected after hooks or incremental updates; dirty graph files are not a reason to skip graphify.
- If graphify-out/wiki/index.md exists, use it for broad navigation instead of raw source browsing.
- Read graphify-out/GRAPH_REPORT.md only for broad architecture review or when query/path/explain do not surface enough context.
- After modifying code, run `graphify update .` to keep the graph current (AST-only, no API cost).

---

# slsv — simple local-AWS serverless framework

One `slsv.yml` describes the whole app. `slsv dev` brings the entire stack up on Floci. Later, `slsv deploy --stage <name>` hits real AWS — no handler rewrites.

## Direction (read first)

slsv is a Go CLI (`cmd/slsv`, `internal/`) on a hidden Pulumi engine (Automation API). Decisions live in `docs/adr/` (0001–0007), vocabulary in `GLOSSARY.md`. The ADRs win over anything older.

## Publishing (release)

The CLI and `@slsv/sdk` release independently (ADR 0006); the env contract is the compatibility boundary.

- **CLI:** `gh workflow run release.yml -f version=X.Y.Z` tags `vX.Y.Z`, builds darwin/linux × amd64/arm64 in four parallel jobs, then creates the GitHub release, writes the `vincentri/homebrew-tap` cask (`HOMEBREW_TAP_TOKEN`) and runs `npm/publish.mjs` for `@slsv/cli` (wrapper) plus `@slsv/cli-<os>-<cpu>` binary packages. Re-runnable with the same version.
- **SDK:** changesets (`pnpm changeset`, then `release-sdk.yml`). `pnpm -r publish`, NOT `changeset publish` (changesets 2.31.0's publisher masks real publish errors as a cryptic TypeError).

## Hard rule: the local stage runs every resource in Floci

On the `local` stage, slsv provisions ALL resources through their native AWS API against Floci
(localhost:4566) — no sibling containers, no sidecars, no bypass, whatever the resource's
provider. Lambda, Dynamo, SQS, S3, EventBridge, Secrets, IAM, Logs via their APIs; Valkey via the
ElastiCache API; Postgres + MySQL via the RDS API. If a new resource type can't be
driven through Floci's API, that's a blocker — do NOT wire it as a sidecar.
Non-local stages may use other providers (Vercel, Upstash, Neon) per resource — see ADR 0003.

## What this is NOT

- Not a Lambda-only tool (full multi-service support: HTTP, SQS, EventBridge, DynamoDB, S3, Secrets, CloudWatch, Valkey, Postgres, MySQL)
- Not a CloudFormation/SAM/SST wrapper — Pulumi runs hidden underneath; users never see it
- Not an AWS emulator — **Floci** (`flociorg/floci`) owns that; slsv is the orchestration + DX layer. Same port 4566 as LocalStack.

## Layout

```
cmd/slsv/      # CLI entry (Go)
internal/      # config, lint, build (esbuild Go API), engine (Pulumi program + state), dev loop, creds, scaffold
sdks/node/     # @slsv/sdk — handler-facing SDK (pnpm workspace)
templates/     # slsv.example.yml + demo app (canonical reference, embedded by `slsv init --demo`)
npm/           # @slsv/cli npm wrapper + publish script
```

**Build/test:** `go build ./cmd/slsv`, `go test ./...`, `go test -tags integration ./internal/...` (needs Floci on :4566).
**SDK:** `pnpm --filter @slsv/sdk build|test`.

## Phase 1 services (locked)

Lambda · API Gateway · SQS · EventBridge · DynamoDB · S3 · Secrets Manager · IAM exec role · CloudWatch Logs · Valkey (ElastiCache API, `type: redis|valkey`) · Postgres + MySQL (RDS API)

## Architecture — pointers

Full spec: `docs/architecture/overview.md` + `docs/services/*` + `docs/architecture/*.md`.

Deep specs (workers, CloudFront, custom domains, IAM, caches, databases, reconcile/plan, env/stages) live in docs — do not duplicate them here. Key invariants only:

- Env-var portability boundary: handlers resolve `DATABASE_*` / `QUEUE_*` / `BUCKET_*` / `REDIS_*` / `SECRET_*` injected at deploy; never hardcode ARNs/URLs.
- State: Pulumi state in the user's own account (S3 bucket per app); local stage under `.slsv/state`. `slsv plan` previews; deleting/replacing a data store needs `--allow-delete`.
- One `<app>-<stage>` namespace for every resource; `SLSV_STAGE` injected into functions.

See `docs/architecture/overview.md`, `docs/architecture/iam.md`, `docs/architecture/reconcile.md`, `docs/architecture/stages.md`, `docs/architecture/secrets.md` and `docs/services/*.md` for full details.

## Conventions

- Users never see Pulumi: no Pulumi.yaml, account or commands
- No raw `@aws-sdk` in handler code — always via `@slsv/sdk`
- SQL: postgres/mysql provisioned via the RDS API (init_sql runs once on first creation); hosted/BYO DB → connection string in `secrets:`, connect with your own driver/ORM
- Mark deliberate shortcuts with `// ponytail:` comment + ceiling + upgrade path
- esbuild bundles handlers to CJS with `bundle: true`, `minify: true` (+ `keepNames`) and NO externals — `@slsv/sdk` and `@aws-sdk/*` are inlined into one `handler.js`.

## Cleanup rule (before commit)

No dead code lands in this repo. Before any commit/PR, scan:

- **Dead imports/fields** — grep every imported symbol + every private field; if nothing reads it, delete it.
- **Dead config flags** — if a field is accepted by the schema (`internal/config`) but no code reads it, delete it (or honor it — never silently ignore).
- **YAGNI abstractions** — interfaces with one impl, options bags nothing passes, factory wrappers around one function. Delete until a second caller exists.
- **Single-call-site helpers** — if the function body fits in the call site, inline it.
- **Misleading config** — a knob users will set expecting behavior is worse than no knob. If you can't honor it, drop the field.

Reference docs (e.g. `templates/slsv.example.yml`) are exempt — they're docs, not code.
