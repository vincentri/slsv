# slsv

One `slsv.yml` describes a whole serverless app; slsv runs it on a laptop and deploys the same app to staging and production.

## Language

### The app

**App**:
Everything one `slsv.yml` describes, identified by its `app:` name.
_Avoid_: project, service, stack

**Resource**:
One named thing declared in `slsv.yml` (a function, queue, bucket, database, cache, site, secret).
_Avoid_: component, construct, service

**Kind**:
The category a resource belongs to, given by the `slsv.yml` section it is declared under (`functions`, `queues`, `databases`, `caches`, `buckets`, `sites`).
_Avoid_: type (reserved for a database's engine), resource type

**Site**:
A web frontend resource; either static files or, on a provider that supports it, a server-rendered app.
_Avoid_: frontend, web app, static site

**Handler**:
User code that a function runs, written against the SDK.
_Avoid_: lambda, function code

### Where it runs

**Stage**:
A named, isolated copy of the app with its own resources, such as `local`, `staging`, `prod` or `pr-42`. The `local` stage always runs on Floci; every other stage runs on real providers.
_Avoid_: environment, env, deployment, target

**Provider**:
The vendor that hosts a resource in a non-local stage (AWS, Vercel, Upstash, Neon).
_Avoid_: cloud, platform, vendor, backend

**Floci**:
The local AWS emulator that hosts every resource when running on a laptop, whatever its provider.
_Avoid_: LocalStack, emulator, sandbox

### Access

**Credential**:
What slsv itself uses to act on a provider's account, either an API token or an OAuth login.
_Avoid_: creds, key, secret

**Secret**:
A runtime value the app's handlers read, such as a payment API key.
_Avoid_: credential, env var, config

**Env contract**:
The versioned set of environment variables slsv injects so handlers can find their resources.
_Avoid_: bindings, links, resource env
