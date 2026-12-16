-- +goose Up
-- Events waiting to be published to NATS (the transactional outbox). A sale
-- and its sales.completed event are inserted in the same transaction, so
-- either both exist or neither does. A background publisher sends unpublished
-- rows to JetStream and sets published_at once JetStream acknowledges them.
CREATE TABLE outbox (
    -- The event's eventId, also sent as the Nats-Msg-Id header, so JetStream
    -- drops a resend of the same row.
    id           UUID PRIMARY KEY,
    -- The owning company. No foreign key: tenants live in tenant-service's database.
    tenant_id    UUID NOT NULL,
    -- The NATS subject, such as 'sales.completed'.
    subject      TEXT NOT NULL CHECK (subject <> ''),
    -- The event as JSON, in the form its schema in api/events describes.
    payload      JSONB NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL,
    -- NULL until JetStream has acknowledged the event.
    published_at TIMESTAMPTZ
);

-- The publisher reads the oldest unpublished events of all tenants, so it
-- needs this index, not one on tenant_id. Published rows drop out of the
-- index, so it stays small however long the table grows.
CREATE INDEX outbox_unpublished_idx ON outbox (created_at, id) WHERE published_at IS NULL;

-- +goose Down
DROP TABLE outbox;
