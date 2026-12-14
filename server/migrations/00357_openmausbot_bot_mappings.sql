-- +goose Up
CREATE TABLE openmausbot_bot_mappings (
  bot_id text PRIMARY KEY,
  owner_id text NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  scope_key text NOT NULL DEFAULT '',
  upstream_bot_id text NOT NULL,
  create_request_key text NOT NULL,
  request_hash bytea NOT NULL CHECK (octet_length(request_hash) = 32),
  state text NOT NULL DEFAULT 'creating' CHECK (state IN ('creating','active','deleting','deleted')),
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  UNIQUE (owner_id, upstream_bot_id),
  UNIQUE (owner_id, create_request_key),
  FOREIGN KEY (bot_id, owner_id, scope_key)
    REFERENCES bot_profiles(id, owner_id, scope_key) ON DELETE RESTRICT
);

CREATE INDEX openmausbot_bot_mappings_owner_state_created
  ON openmausbot_bot_mappings(owner_id, state, created_at DESC, bot_id);

-- +goose Down
DROP TABLE openmausbot_bot_mappings;
