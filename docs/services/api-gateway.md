# HTTP API (API Gateway)

Every function with `http:` routes shares **one HTTP API per stage** (API Gateway v2, named `<app>-<stage>-http`), on the `$default` stage with auto-deploy. slsv only creates it when at least one function has a route.

```yaml
functions:
  api:
    runtime: node24
    handler: ./src/api.handler
    http:
      - { method: GET, path: /orders }
      - { method: POST, path: /orders }
      - { method: ANY, path: "/admin/{proxy+}" }
      - { method: GET, path: /health, auth: false }
```

`method` is one of `GET POST PUT PATCH DELETE HEAD OPTIONS ANY`; `path` must start with `/` and uses API Gateway syntax (`{id}`, `{proxy+}`). Each function gets one Lambda proxy integration (payload format 2.0) and one route per entry.

In the handler, `router` from `@slsv/sdk` matches requests to handlers:

```ts
import { router, get, post, json } from "@slsv/sdk";

export const handler = router([
  get("/orders", () => json([])),
  post("/orders", async (req) => json(req.body, 201)),
]);
```

See the [SDK reference](../reference/sdk/index.md) for `router`, `request`, `json` and `redirect`.

## URL

| Stage | API URL |
|---|---|
| `local` | `http://localhost:4566/execute-api/<api-id>/$default` |
| cloud, no domain | `https://<api-id>.execute-api.<region>.amazonaws.com` |
| cloud, `api.domain` | `https://<domain><basePath>` |

`slsv dev` and `slsv deploy` print it. Sites get it in their env (see [Sites](sites.md)).

## CORS

```yaml
api:
  cors:
    origins: ["https://myapp.com"]
    methods: ["GET", "POST"]
    headers: ["content-type", "authorization"]
    exposeHeaders: ["content-disposition"]
    credentials: true
```

No `cors` block means fully open (`*` origins, methods and headers). Inside a block, `origins`, `methods` and `headers` each default to `*` when left out. With `credentials: true`, browsers reject `*`, so list them explicitly.

## Authorizer

```yaml
functions:
  authorizer:
    runtime: node24
    handler: ./src/auth.handler     # returns { isAuthorized: boolean, context? }

api:
  auth:
    function: authorizer
    ttl: 300                         # seconds a decision is cached (default 300, 0 = never)
  aws:
    identitySource: ["$request.header.Authorization"]   # the default
```

With `api.auth` set, **every** route is guarded by a Lambda REQUEST authorizer (simple responses, payload 2.0) except routes with `auth: false`. A denial returns `403`. The authorizer is a normal function with no trigger.

## Custom domain

```yaml
api:
  domain: api.myapp.com
  basePath: /orders                  # optional: several apps share one domain
  aws:
    certArn: arn:aws:acm:...         # optional: reuse a certificate
```

On cloud stages only (the `local` stage ignores it), slsv creates:

- an ACM certificate in the stage's region, validated with a DNS record in Cloudflare (skipped with `aws.certArn`);
- a regional API Gateway domain name, mapped to the API under `basePath` when set;
- a Cloudflare CNAME from the domain to API Gateway.

The domain must be in a Cloudflare zone your token can edit. The Cloudflare token is resolved as described in [Secrets → Provider tokens](../architecture/secrets.md#provider-tokens). `basePath` needs `domain` and must start with `/`; routes themselves stay unprefixed.

Removing `api.domain` deletes the domain, certificate and DNS records on the next deploy. A `certArn` you bring is never deleted.
