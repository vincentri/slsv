# Secrets & credentials

Two different things: **app secrets** your handlers read at runtime, and **provider tokens** slsv itself needs to deploy (Cloudflare for custom domains, Neon and Upstash for hosted databases and caches).

## App secrets

Declare names only in `slsv.yml`:

```yaml
secrets:
  - JWT_SECRET
  - STRIPE_KEY
```

Values come from `.env` files in the app folder, highest precedence first:

| Stage | Files read |
|---|---|
| `local` | `.env.local`, then `.env` |
| a cloud stage, e.g. `prod` | `.env.prod`, then `.env` |

`.env.local` is never read for a cloud stage. Only declared names are read; other keys are ignored. Every declared secret must have a value, or the deploy stops and says which files to set it in. The shell environment is not consulted.

On deploy, each secret becomes a Secrets Manager secret named `<app>-<stage>-<NAME>`. Functions get only its id as `SECRET_<NAME>`, never the value. The SDK fetches and caches the value per container:

```ts
import { secret } from "@slsv/sdk";

const key = await secret("STRIPE_KEY");
```

Locally the same call reaches Floci's Secrets Manager through `AWS_ENDPOINT_URL`. In `slsv dev`, editing a `.env` file triggers a redeploy, so new values take effect.

Values pass through the Pulumi state encrypted with the stage's passphrase (see [State & safety](state.md)).

### Hosted databases

A database slsv doesn't run (Supabase, a self-managed RDS, MySQL on a cloud stage) is a connection string in `secrets:`. Connect with your own driver:

```ts
import { secret } from "@slsv/sdk";
import postgres from "postgres";

const sql = postgres(await secret("DATABASE_URL"));
```

## Provider tokens

A cloud stage needs a token for each non-AWS provider it uses. slsv looks for it in this order:

1. The provider's environment variable (e.g. `CLOUDFLARE_API_TOKEN`).
2. The stage's token: SSM SecureString `/slsv/<app>/<stage>/<provider>-token` in the stage's AWS account.
3. The app-wide token: `/slsv/<app>/<provider>-token`, shared by every stage without its own (e.g. PR previews).

If none is found and you're at a terminal, slsv asks for one, validates it with the provider, and asks whether to save it for this stage or for the whole app. Outside a terminal (CI) it fails and names the variable and SSM keys to set. Who on the team can read a token is decided by IAM on those SSM parameters.

| Provider | Variable | Used for |
|---|---|---|
| Cloudflare | `CLOUDFLARE_API_TOKEN` | DNS records for `api.domain` and site domains. Needs Zone:Read and DNS:Edit on the zone. |
| Neon | `NEON_API_KEY` | `provider: neon` databases. An organization API key. |
| Upstash | `UPSTASH_TOKEN` | `provider: upstash` caches. `<account email>:<api key>`. |

slsv asks only for the tokens slsv.yml needs. Saved tokens of providers you stopped using are still passed along, so destroy can delete what they created.

AWS itself uses your standard AWS credentials, or `aws.profile`.
