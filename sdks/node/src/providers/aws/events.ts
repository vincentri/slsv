import { EventBridgeClient, PutEventsCommand } from "@aws-sdk/client-eventbridge";

const events = new EventBridgeClient({});

/**
 * Publish a domain event onto the default EventBridge bus. Functions in this app subscribe with
 * `on: <detailType>`; consumers in a DIFFERENT slsv app (same account/bus) use
 * `aws: { eventPattern: { source: [...], "detail-type": [...] } }`.
 * `source` defaults to `<app>.<stage>` (SLSV_APP, SLSV_STAGE, injected at deploy), which keeps
 * stages of one app in the same account from receiving each other's events.
 */
export async function emit(
  detailType: string,
  detail: unknown = {},
  opts: { source?: string } = {},
): Promise<void> {
  const r = await events.send(
    new PutEventsCommand({
      Entries: [
        {
          Source: opts.source ?? `${process.env.SLSV_APP ?? "app"}.${process.env.SLSV_STAGE ?? "local"}`,
          DetailType: detailType,
          Detail: JSON.stringify(detail),
        },
      ],
    }),
  );
  // PutEvents reports per-entry failure WITHOUT throwing — surface it or events vanish silently.
  if (r.FailedEntryCount) {
    const e = r.Entries?.[0];
    throw new Error(`emit('${detailType}') failed: ${e?.ErrorCode} ${e?.ErrorMessage}`);
  }
}
