-- +goose Up
CREATE TABLE openmausbot_coordination_turns (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  owner_id text NOT NULL,
  root_turn_id uuid NOT NULL,
  bot_id text NOT NULL,
  scope_key text NOT NULL DEFAULT '' CHECK (scope_key = ''),
  runtime_bot_id text NOT NULL CHECK (length(runtime_bot_id) BETWEEN 1 AND 128),
  runtime_thread_id text NOT NULL CHECK (length(runtime_thread_id) BETWEEN 8 AND 128),
  node_id text NOT NULL CHECK (length(node_id) BETWEEN 8 AND 128),
  execution_id text NOT NULL CHECK (execution_id ~ '^[A-Za-z0-9_-]{8,128}$'),
  kind text NOT NULL CHECK (kind IN ('child','wake')),
  capability_digest bytea NOT NULL UNIQUE CHECK (octet_length(capability_digest) = 32),
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  expires_at timestamptz NOT NULL,
  revoked_at timestamptz,
  CHECK (expires_at > created_at AND expires_at <= created_at + interval '30 minutes'),
  UNIQUE (id, owner_id, root_turn_id),
  UNIQUE (root_turn_id, execution_id),
  FOREIGN KEY (root_turn_id, owner_id)
    REFERENCES openmausbot_model_turns(id, owner_id) ON DELETE RESTRICT,
  FOREIGN KEY (bot_id, owner_id, scope_key)
    REFERENCES openmausbot_bot_mappings(bot_id, owner_id, scope_key) ON DELETE RESTRICT
);

CREATE UNIQUE INDEX openmausbot_coordination_one_child
  ON openmausbot_coordination_turns(root_turn_id, bot_id) WHERE kind='child';

ALTER TABLE model_call_ledger
  ADD COLUMN openmausbot_coordination_turn_id uuid,
  ADD CONSTRAINT model_call_ledger_coordination_source_check
    CHECK (openmausbot_coordination_turn_id IS NULL OR source = 'openmausbot'),
  ADD CONSTRAINT model_call_ledger_coordination_turn_fk
    FOREIGN KEY (openmausbot_coordination_turn_id, owner_id, openmausbot_turn_id)
    REFERENCES openmausbot_coordination_turns(id, owner_id, root_turn_id) ON DELETE RESTRICT;

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM openmausbot_coordination_turns) THEN
    RAISE EXCEPTION 'cannot roll back persisted OpenMausBot coordination authorizations';
  END IF;
END;
$$;
-- +goose StatementEnd
ALTER TABLE model_call_ledger
  DROP CONSTRAINT model_call_ledger_coordination_turn_fk,
  DROP CONSTRAINT model_call_ledger_coordination_source_check,
  DROP COLUMN openmausbot_coordination_turn_id;
DROP TABLE openmausbot_coordination_turns;
