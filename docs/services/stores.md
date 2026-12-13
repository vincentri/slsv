# DynamoDB & S3

The two data stores that run on AWS on every stage. Both are [protected](../architecture/state.md) on cloud stages.

## DynamoDB tables

```yaml
databases:
  orders:
    type: dynamodb
    partitionKey: { name: id, type: S }          # S | N | B
    sortKey: { name: createdAt, type: S }        # optional
    indexes:                                     # optional global secondary indexes
      - name: byUser
        partitionKey: { name: userId, type: S }
        sortKey: { name: createdAt, type: S }
```

Each becomes a table `<app>-<stage>-<name>`, on-demand billing, every index projecting all attributes. Functions get the table name as `DATABASE_<NAME>`:

```ts
import { db } from "@slsv/sdk";

await db("orders").put({ id: "o1", createdAt: new Date().toISOString(), total: 42 });
const rows = await db("orders").query({ id: "o1" });
```

The client also has `get`, `delete`, `scan`, `batchGet`, `batchPut` and `transactWrite`; see the [SDK reference](../reference/sdk/index.md).

Changing a table's keys replaces it, which drops its data, so the deploy refuses it without `--allow-delete`.

## S3 buckets

```yaml
buckets:
  uploads: {}
  avatars:
    public: true                                 # anyone can GET objects by URL
    cors: ["https://app.example.com"]            # origins allowed to PUT via presigned URLs
```

Each becomes a bucket `<app>-<stage>-<name>`. Bucket names are global across AWS, so pick an app name unlikely to collide. Functions get the bucket name as `BUCKET_<NAME>`:

```ts
import { storage } from "@slsv/sdk";

await storage("uploads").put("a.txt", "hello", "text/plain");
const url = await storage("uploads").putSignedUrl("b.jpg");   // browser uploads directly
```

- `public: true` turns off the public-access block and adds a policy allowing `s3:GetObject` to everyone.
- `cors` allows `GET PUT POST HEAD` from the listed origins, any header, exposing `ETag`.

### Upload triggers

```yaml
functions:
  thumbnail:
    runtime: node24
    handler: ./src/thumb.handler
    upload:
      bucket: uploads
      events: [created]              # created | removed (default [created])
      prefix: raw/                   # optional key filters
      suffix: .jpg
```

The function is invoked with the S3 event. A function that writes into the bucket it listens on should use a `prefix` or `suffix` that its own writes don't match, or it triggers itself in a loop.

On the `local` stage, tables and buckets live in Floci and are emptied and deleted freely.
