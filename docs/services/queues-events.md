# Queues & events

Three async triggers: **queues** (SQS), **schedules** and **events** (both EventBridge).

## Queues

```yaml
queues:
  jobs:
    fifo: false                     # FIFO ordering + dedup; the SQS name gets .fifo
    dlq: true                       # dead-letter queue <name>-dlq, or a name: `dlq: jobs-dead`
    maxReceiveCount: 5              # deliveries before a message moves to the DLQ (default 5, 1-1000)
    aws:
      visibilityTimeout: 60         # seconds (SQS default 30, max 43200)

functions:
  worker:
    runtime: node24
    handler: ./src/worker.handler
    queue: { name: jobs, concurrency: 5 }   # concurrency: max parallel invocations, 2-1000
```

Each queue is an SQS queue named `<app>-<stage>-<name>`. With `dlq`, slsv creates the dead-letter queue itself (no separate `queues:` entry) and sets the redrive policy. Functions get the queue URL as `QUEUE_<NAME>`:

```ts
import { queue } from "@slsv/sdk";
await queue("jobs").send({ orderId });
```

`queue: { name }` on a function adds an SQS event-source mapping. A handler that throws leaves the batch on the queue, so it's retried and, with a DLQ, eventually dead-lettered.

Queues are data stores: on cloud stages, deleting one or changing `fifo` (which replaces it) needs `--allow-delete`. See [State & safety](../architecture/state.md).

## Schedules

```yaml
functions:
  nightly:
    runtime: node24
    handler: ./src/nightly.handler
    schedule: "cron(0 3 * * ? *)"   # or rate(5 minutes)
```

`schedule` must be an AWS `rate(...)` or `cron(...)` expression. slsv creates an EventBridge rule `<app>-<stage>-<fn>-schedule` targeting the function. To keep a schedule off your laptop, drop it on the `local` stage:

```yaml
stages:
  local:
    functions:
      nightly:
        schedule: null
```

## Events

Publish with `emit()`; subscribe with `on:`.

```ts
import { emit } from "@slsv/sdk";
await emit("order.placed", { orderId });   // source defaults to <app>.<stage>
```

```yaml
functions:
  onOrder:
    runtime: node24
    handler: ./src/on-order.handler
    on: order.placed
```

`emit()` puts the event on the account's **default** EventBridge bus with `detail-type` = the name and `source` = `<app>.<stage>`. `on: order.placed` matches that `detail-type` from **any app on the same stage**, so another slsv app in the same account and region can subscribe to it, while staging and prod never see each other's events. (Apps on `@slsv/sdk` older than 0.2.8 send `source` = `<app>`; those events still reach their own app's `on:` functions, but on every stage.)

For anything more specific, use a raw EventBridge pattern instead of `on:` (the two can't be combined):

```yaml
functions:
  onOrder:
    runtime: node24
    handler: ./src/on-order.handler
    aws:
      eventPattern:
        source: ["shop.prod"]       # <app>.<stage> of the publisher
        detail-type: ["order.placed"]
```

The rule is named `<app>-<stage>-<fn>-on`. Every function may call `events:PutEvents` on the default bus (see [IAM](../architecture/iam.md)).

On the `local` stage, all of this runs on Floci's SQS and EventBridge.
