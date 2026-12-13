# Credentials: shared API tokens in the stage's AWS account, personal OAuth in the OS keychain

slsv needs a credential for every provider a non-local stage uses. Passing `.env` files between developers and CI does not scale, so slsv stores credentials itself, and the user chooses per provider when one is first needed. **API tokens** are validated, then stored as SSM Parameter Store SecureStrings in the stage's AWS account. They are per stage, with an app-wide fallback so new stages (such as PR previews) need no setup, and access is controlled by IAM. **OAuth logins**, where the provider offers them (AWS via `aws login`, Vercel, Cloudflare), are stored only in the developer's OS keychain.

## Considered Options

- **Store OAuth refresh tokens in SSM for the team.** Rejected: OAuth tokens belong to a person, and providers such as Vercel rotate single-use refresh tokens, so two developers sharing one would invalidate each other.
- **Secrets Manager instead of SSM.** Rejected for credentials: $0.40 per secret per month across providers × stages, while SSM's standard tier is free.

## Consequences

- Lookup order: environment variable, then personal OAuth login, then stage token, then app-wide token. Non-interactive runs (CI) fail and list the missing credentials instead of prompting.
- Neon and Upstash offer OAuth only to partners, so they are API-token only until slsv is accepted.
- App secrets are unchanged: they still come from `.env.<stage>`.
