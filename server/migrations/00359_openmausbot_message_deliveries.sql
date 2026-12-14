-- +goose Up
ALTER TABLE openmausbot_conversation_mappings
  ADD CONSTRAINT openmausbot_conversation_mappings_id_owner_bot_unique
  UNIQUE (conversation_id, owner_id, bot_id);

CREATE TABLE openmausbot_message_deliveries (
  owner_id text NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  bot_id text NOT NULL,
  conversation_id text NOT NULL,
  client_message_id text NOT NULL
    CHECK (char_length(client_message_id) BETWEEN 8 AND 128 AND client_message_id ~ '^[A-Za-z0-9_-]+$'),
  idempotency_key text NOT NULL
    CHECK (char_length(idempotency_key) BETWEEN 8 AND 128 AND idempotency_key ~ '^[A-Za-z0-9._~-]+$'),
  send_id text NOT NULL CHECK (send_id ~ '^morde_[0-9a-f]{64}$'),
  content text NOT NULL CHECK (char_length(content) BETWEEN 1 AND 100000),
  request_hash bytea NOT NULL CHECK (octet_length(request_hash) = 32),
  state text NOT NULL DEFAULT 'sending'
    CHECK (state IN ('sending','accepted','queued','unknown','rejected')),
  queued boolean NOT NULL DEFAULT false,
  runtime_message_id text,
  queue_id text,
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  PRIMARY KEY (owner_id, conversation_id, client_message_id),
  UNIQUE (owner_id, conversation_id, idempotency_key),
  UNIQUE (owner_id, send_id),
  CHECK ((state = 'queued') = queued),
  FOREIGN KEY (conversation_id, owner_id, bot_id)
    REFERENCES openmausbot_conversation_mappings(conversation_id, owner_id, bot_id) ON DELETE RESTRICT
);

CREATE INDEX openmausbot_message_deliveries_owner_bot_conversation_created
  ON openmausbot_message_deliveries(owner_id, bot_id, conversation_id, created_at, client_message_id);

-- +goose Down
DROP TABLE openmausbot_message_deliveries;
ALTER TABLE openmausbot_conversation_mappings
  DROP CONSTRAINT openmausbot_conversation_mappings_id_owner_bot_unique;
