# Sites

Web apps served to browsers. There is no `framework` field: the provider decides how a site is served (ADR 0005).

```yaml
sites:
  web:
    path: ./web                  # the site's project folder
    build: npm run build         # aws: build command, run inside path
    output: dist                 # aws: folder the build writes (Next.js: `out`, with output: 'export')
    dev: pnpm dev                # dev server for `slsv dev` (default: <package manager> run dev)
    env: { VITE_PLAN: pro }      # extra env for the build and the dev server
    domain: app.example.com      # optional
    aws:
      cloudfront: true           # HTTPS CDN in front (implied by domain)
      cacheTtl: 3600             # seconds edges cache files (default 86400)
      invalidate: true           # invalidate the CDN after each deploy (default true)
      certArn: arn:aws:acm:us-east-1:...   # reuse an existing us-east-1 certificate
```

## The API URL

A site's build and its dev server get the stage's API URL under three names, one for each bundler's convention: `SLSV_API_URL`, `VITE_SLSV_API_URL` and `NEXT_PUBLIC_SLSV_API_URL`.

```ts
const res = await fetch(`${import.meta.env.VITE_SLSV_API_URL}/orders`);
```

## Local stage

`slsv dev` starts every site's dev server next to the backend, whatever its provider, in the site's folder with the local API URL in its env. The default command is `<package manager> run dev`, the package manager picked from the nearest lockfile (site folder, then app folder). Output is prefixed with `[<site>]`. Nothing is built or uploaded locally. `slsv dev --once` doesn't start dev servers.

## AWS (static)

With `provider: aws` (the app default), a site is static files: no server rendering. `build` and `output` are required; lint rejects an aws site without them.

On `slsv deploy`, slsv creates a bucket `<app>-<stage>-site-<name>`, deploys the backend, then runs `build` with the deployed API URL in its env and syncs `output` to the bucket. Unchanged files (by MD5) are skipped and files no longer in the build are deleted.

How the bucket is served:

| Settings | Served by | URL |
|---|---|---|
| neither `domain` nor `aws.cloudfront` | S3 website hosting, public bucket | the S3 website endpoint, HTTP only |
| `aws.cloudfront: true` | CloudFront in front of a private bucket | `https://<id>.cloudfront.net` |
| `domain` | CloudFront plus an ACM certificate in us-east-1 and a Cloudflare CNAME | `https://<domain>` |

Missing paths return `index.html`, so client-side routing works. CloudFront is invalidated after each upload unless `aws.invalidate: false`. Creating or deleting a distribution takes about 15-20 minutes.

`domain` follows the same rules as `api.domain`: the zone must be in Cloudflare, and slsv asks for a Cloudflare API token the first time (see [Provider tokens](../architecture/secrets.md#provider-tokens)).

`slsv deploy` prints each site's URL. Site buckets hold only build output, so they are not protected like data stores: removing a site needs no `--allow-delete` (see [State & safety](../architecture/state.md)).

## Vercel

`provider: vercel` is for apps that need server rendering, server actions or ISR; Vercel detects the framework and builds it, so `build` and `output` are not allowed. **Deploying Vercel sites isn't implemented yet:** `slsv deploy` warns `sites.<name> on vercel isn't deployed yet` and skips them. They do run locally under `slsv dev`.
