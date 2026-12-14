-- +goose Up
CREATE TABLE openmausbot_resource_turn_capabilities (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  model_turn_id uuid NOT NULL UNIQUE,
  owner_id text NOT NULL,
  runtime_bot_id text NOT NULL,
  runtime_thread_id text NOT NULL,
  capability_digest bytea NOT NULL UNIQUE CHECK (octet_length(capability_digest) = 32),
  scope text NOT NULL CHECK (scope = 'resource.operation'),
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  expires_at timestamptz NOT NULL,
  revoked_at timestamptz,
  FOREIGN KEY (model_turn_id, owner_id) REFERENCES openmausbot_model_turns(id, owner_id) ON DELETE RESTRICT,
  CHECK (length(runtime_bot_id) BETWEEN 8 AND 128),
  CHECK (length(runtime_thread_id) BETWEEN 8 AND 128),
  CHECK (expires_at > created_at)
);

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM openmausbot_resource_turn_capabilities) THEN
    RAISE EXCEPTION 'cannot roll back persisted OpenMausBot resource capabilities';
  END IF;
END;
$$;
-- +goose StatementEnd
DROP TABLE openmausbot_resource_turn_capabilities;
