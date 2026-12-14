-- +goose Up
-- Consent applies to a single durable send. Existing sends grant nothing.
ALTER TABLE openmausbot_message_deliveries
    ADD COLUMN delegated_bot_ids text[] NOT NULL DEFAULT '{}'
    CHECK (cardinality(delegated_bot_ids) <= 4 AND NOT bot_id = ANY(delegated_bot_ids)),
    ADD COLUMN delegated_revoked_at timestamptz;

-- +goose Down
ALTER TABLE openmausbot_message_deliveries DROP COLUMN delegated_revoked_at, DROP COLUMN delegated_bot_ids;
