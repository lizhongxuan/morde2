-- +goose Up
ALTER TABLE openmausbot_message_deliveries
  ADD COLUMN stop_requested_at timestamptz,
  ADD CONSTRAINT openmausbot_message_deliveries_turn_identity_unique
    UNIQUE (owner_id, bot_id, conversation_id, send_id);

CREATE TABLE openmausbot_model_turns (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  owner_id text NOT NULL,
  bot_id text NOT NULL,
  conversation_id text NOT NULL,
  send_id text NOT NULL,
  capability_digest bytea NOT NULL UNIQUE CHECK (octet_length(capability_digest) = 32),
  scope text NOT NULL CHECK (scope = 'chat.completions'),
  runtime_message_id text,
  runtime_execution_id text,
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  expires_at timestamptz NOT NULL,
  revoked_at timestamptz,
  UNIQUE (owner_id, send_id),
  UNIQUE (id, owner_id),
  CHECK (expires_at > created_at),
  CHECK ((runtime_message_id IS NULL) = (runtime_execution_id IS NULL)),
  CHECK (runtime_message_id IS NULL OR length(runtime_message_id) BETWEEN 8 AND 128),
  CHECK (runtime_execution_id IS NULL OR length(runtime_execution_id) BETWEEN 8 AND 128),
  FOREIGN KEY (owner_id, bot_id, conversation_id, send_id)
    REFERENCES openmausbot_message_deliveries(owner_id, bot_id, conversation_id, send_id) ON DELETE RESTRICT
);

ALTER TABLE model_call_ledger DROP CONSTRAINT model_call_ledger_source_check;
ALTER TABLE model_call_ledger ADD CONSTRAINT model_call_ledger_source_check
  CHECK (source IN ('client', 'chat', 'task', 'probe', 'route', 'compaction', 'review', 'terminal_delivery', 'openmausbot'));
ALTER TABLE model_call_ledger
  ADD COLUMN openmausbot_turn_id uuid,
  ADD CONSTRAINT model_call_ledger_openmausbot_attribution_check
    CHECK ((source = 'openmausbot') = (openmausbot_turn_id IS NOT NULL)),
  ADD CONSTRAINT model_call_ledger_openmausbot_turn_fk
    FOREIGN KEY (openmausbot_turn_id, owner_id)
    REFERENCES openmausbot_model_turns(id, owner_id) ON DELETE RESTRICT;

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM openmausbot_model_turns) OR
     EXISTS (SELECT 1 FROM openmausbot_message_deliveries WHERE stop_requested_at IS NOT NULL) OR
     EXISTS (SELECT 1 FROM model_call_ledger WHERE source = 'openmausbot') THEN
    RAISE EXCEPTION 'cannot roll back persisted OpenMausBot model authorizations';
  END IF;
END;
$$;
-- +goose StatementEnd
ALTER TABLE model_call_ledger
  DROP CONSTRAINT model_call_ledger_openmausbot_turn_fk,
  DROP CONSTRAINT model_call_ledger_openmausbot_attribution_check,
  DROP COLUMN openmausbot_turn_id;
ALTER TABLE model_call_ledger DROP CONSTRAINT model_call_ledger_source_check;
ALTER TABLE model_call_ledger ADD CONSTRAINT model_call_ledger_source_check
  CHECK (source IN ('client', 'chat', 'task', 'probe', 'route', 'compaction', 'review', 'terminal_delivery'));
DROP TABLE openmausbot_model_turns;
ALTER TABLE openmausbot_message_deliveries
  DROP CONSTRAINT openmausbot_message_deliveries_turn_identity_unique,
  DROP COLUMN stop_requested_at;
