-- Events that belong to a change of a user and are not yet confirmed by RabbitMQ (transactional outbox of the
-- messaging building block, messaging.OutboxTable): stored in the transaction of the change, deleted after the
-- broker's confirmation, sent in the order of position.
CREATE TABLE IF NOT EXISTS event_outbox (
    position    bigserial PRIMARY KEY,
    id          uuid NOT NULL UNIQUE,
    name        text NOT NULL,
    occurred_at timestamptz NOT NULL,
    body        jsonb NOT NULL,
    trace       jsonb NOT NULL DEFAULT '{}'
);
