-- +goose Up
CREATE TABLE openmausbot_routine_model_turns (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  owner_id text NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  bot_id text NOT NULL,
  scope_key text NOT NULL DEFAULT '' CHECK (scope_key = ''),
  runtime_bot_id text NOT NULL CHECK (length(runtime_bot_id) BETWEEN 1 AND 128),
  routine_id text NOT NULL CHECK (routine_id ~ '^[A-Za-z0-9_-]{1,128}$'),
  routine_run_id text NOT NULL CHECK (routine_run_id ~ '^[A-Za-z0-9_-]{1,128}$'),
  runtime_conversation_id text NOT NULL CHECK (runtime_conversation_id ~ '^[A-Za-z0-9_-]{8,128}$'),
  runtime_execution_id text CHECK (runtime_execution_id IS NULL OR runtime_execution_id ~ '^[A-Za-z0-9_-]{8,128}$'),
  capability_digest bytea NOT NULL UNIQUE CHECK (octet_length(capability_digest) = 32),
  scope text NOT NULL CHECK (scope = 'chat.completions'),
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  expires_at timestamptz NOT NULL,
  revoked_at timestamptz,
  UNIQUE (id, owner_id),
  CHECK (expires_at > created_at AND expires_at <= created_at + interval '30 minutes'),
  FOREIGN KEY (bot_id, owner_id, scope_key)
    REFERENCES openmausbot_bot_mappings(bot_id, owner_id, scope_key) ON DELETE RESTRICT
);

CREATE INDEX openmausbot_routine_model_turns_owner_run
  ON openmausbot_routine_model_turns(owner_id, bot_id, routine_id, routine_run_id, created_at DESC);

ALTER TABLE model_call_ledger DROP CONSTRAINT model_call_ledger_source_check;
ALTER TABLE model_call_ledger ADD CONSTRAINT model_call_ledger_source_check
  CHECK (source IN ('client', 'chat', 'task', 'probe', 'route', 'compaction', 'review', 'terminal_delivery', 'openmausbot', 'openmausbot_routine'));
ALTER TABLE model_call_ledger
  ADD COLUMN openmausbot_routine_turn_id uuid,
  ADD CONSTRAINT model_call_ledger_openmausbot_routine_attribution_check
    CHECK ((source = 'openmausbot_routine') = (openmausbot_routine_turn_id IS NOT NULL)),
  ADD CONSTRAINT model_call_ledger_openmausbot_turns_exclusive_check
    CHECK (openmausbot_turn_id IS NULL OR openmausbot_routine_turn_id IS NULL),
  ADD CONSTRAINT model_call_ledger_openmausbot_routine_turn_fk
    FOREIGN KEY (openmausbot_routine_turn_id, owner_id)
    REFERENCES openmausbot_routine_model_turns(id, owner_id) ON DELETE RESTRICT;

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM openmausbot_routine_model_turns) OR
     EXISTS (SELECT 1 FROM model_call_ledger WHERE source = 'openmausbot_routine') THEN
    RAISE EXCEPTION 'cannot roll back persisted OpenMausBot routine model authorizations';
  END IF;
END;
$$;
-- +goose StatementEnd
ALTER TABLE model_call_ledger
  DROP CONSTRAINT model_call_ledger_openmausbot_routine_turn_fk,
  DROP CONSTRAINT model_call_ledger_openmausbot_turns_exclusive_check,
  DROP CONSTRAINT model_call_ledger_openmausbot_routine_attribution_check,
  DROP COLUMN openmausbot_routine_turn_id;
ALTER TABLE model_call_ledger DROP CONSTRAINT model_call_ledger_source_check;
ALTER TABLE model_call_ledger ADD CONSTRAINT model_call_ledger_source_check
  CHECK (source IN ('client', 'chat', 'task', 'probe', 'route', 'compaction', 'review', 'terminal_delivery', 'openmausbot'));
DROP INDEX openmausbot_routine_model_turns_owner_run;
DROP TABLE openmausbot_routine_model_turns;
