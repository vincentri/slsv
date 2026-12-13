# Sites on AWS are static only; server rendering goes to Vercel

A site with `provider: aws` is built with its own build command and its output directory is served from S3 (optionally behind CloudFront). There is no server rendering on AWS: a Next.js app there must use `output: 'export'`. Apps that need SSR, server actions or ISR use `provider: vercel`, which detects the framework itself. We deliberately did not adopt OpenNext. It would have meant mapping its Lambda + S3 + CloudFront + revalidation-queue output and tracking Next.js internals across versions, for a need Vercel already meets. Sites have no `framework` field for the same reason.

## Consequences

- Server code on Vercel can still use the SDK: slsv creates an AWS role trusted by Vercel's OIDC issuer and injects the env contract into the Vercel project per stage.
- slsv owns Vercel deploys (Vercel's own git auto-deploy is turned off), so a site's stage always matches its backend stage.
