# Events

The events sales-service publishes on NATS JetStream. Each one has a JSON Schema in this folder.

| Subject           | When                     | Schema                                                           | Consumers            |
| ----------------- | ------------------------ | ---------------------------------------------------------------- | -------------------- |
| `sales.completed` | A sale has been recorded | [sales.completed.v1.schema.json](sales.completed.v1.schema.json) | inventory, reporting |

## sales.completed

```json
{
  "eventId": "0193f3c2-7777-7000-8000-000000000001",
  "eventType": "sales.completed",
  "schemaVersion": 1,
  "occurredAt": "2026-12-15T10:30:00Z",
  "tenantId": "0193f3c2-1111-7000-8000-00000000000a",
  "locationId": "0193f3c2-5555-7000-8000-000000000001",
  "saleId": "0193f3c2-6666-7000-8000-000000000001",
  "lines": [
    {
      "productId": "0193f3c2-3333-7000-8000-000000000001",
      "quantity": 2,
      "recipeVersion": 1,
      "unitPriceCents": 350
    }
  ]
}
```

Selling two cappuccinos with recipe version 1 (18 g coffee, 150 ml milk) means inventory deducts
36 g coffee and 300 ml milk at that location.

## Delivery

- **Stream:** `SALES`, subjects `sales.>`. sales-service creates it on startup if it doesn't exist.
- **Payload:** the JSON above, UTF-8, `Content-Type: application/json` header.
- **At least once.** sales-service saves each event in its outbox in the same transaction as the
  sale and publishes it until JetStream acknowledges it. The `Nats-Msg-Id` header is the `eventId`,
  so JetStream drops a resend within its duplicate window, but a consumer can still see an event
  twice.
- **Consumers deduplicate by `eventId`.** Save the processed `eventId` in the same transaction as
  the changes the event causes, then acknowledge the message.
- **Order isn't guaranteed** between different sales. Don't rely on it.

## Changing an event

- Adding an optional field is compatible: keep `schemaVersion` 1. Consumers ignore fields they
  don't know.
- Removing, renaming or changing the meaning of a field is a breaking change: add a
  `sales.completed.v2.schema.json` with `schemaVersion` 2, and publish both versions until every
  consumer reads v2.
