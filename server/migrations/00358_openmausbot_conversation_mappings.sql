-- +goose Up
ALTER TABLE openmausbot_bot_mappings
  ADD CONSTRAINT openmausbot_bot_mappings_id_owner_scope_unique UNIQUE (bot_id, owner_id, scope_key);

CREATE TABLE openmausbot_conversation_mappings (
  conversation_id text PRIMARY KEY CHECK (conversation_id ~ '^c[a-z0-9]{7}$'),
  owner_id text NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  bot_id text NOT NULL,
  scope_key text NOT NULL DEFAULT '',
  upstream_thread_id text,
  create_request_key text NOT NULL,
  request_hash bytea NOT NULL CHECK (octet_length(request_hash) = 32),
  title text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 80),
  state text NOT NULL DEFAULT 'creating' CHECK (state IN ('creating','active','deleting','deleted')),
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  UNIQUE (owner_id, bot_id, create_request_key),
  FOREIGN KEY (bot_id, owner_id, scope_key)
    REFERENCES openmausbot_bot_mappings(bot_id, owner_id, scope_key) ON DELETE RESTRICT
);

CREATE UNIQUE INDEX openmausbot_conversation_mappings_owner_thread_unique
  ON openmausbot_conversation_mappings(owner_id, upstream_thread_id)
  WHERE upstream_thread_id IS NOT NULL;
CREATE INDEX openmausbot_conversation_mappings_owner_bot_state_created
  ON openmausbot_conversation_mappings(owner_id, bot_id, state, created_at DESC, conversation_id);

-- +goose Down
DROP TABLE openmausbot_conversation_mappings;
ALTER TABLE openmausbot_bot_mappings
  DROP CONSTRAINT openmausbot_bot_mappings_id_owner_scope_unique;
