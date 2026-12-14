-- +goose Up
ALTER TABLE openmausbot_model_turns
  ADD COLUMN renewal_generation bigint NOT NULL DEFAULT 0 CHECK (renewal_generation >= 0);

-- The encrypted model result and its charge commit in one transaction.
-- No plaintext prompts, capability values or provider credentials are stored.
ALTER TABLE model_call_ledger
  ADD COLUMN openmausbot_response_ciphertext bytea,
  ADD CONSTRAINT model_call_ledger_openmausbot_response_check CHECK (
    openmausbot_response_ciphertext IS NULL OR
    (source IN ('openmausbot','openmausbot_routine') AND state='settled'
     AND octet_length(openmausbot_response_ciphertext) BETWEEN 1 AND 8388608)
  );

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM openmausbot_model_turns WHERE renewal_generation>0) OR
     EXISTS (SELECT 1 FROM model_call_ledger WHERE openmausbot_response_ciphertext IS NOT NULL) THEN
    RAISE EXCEPTION 'cannot roll back persisted OpenMausBot renewal or model recovery records';
  END IF;
END;
$$;
-- +goose StatementEnd
ALTER TABLE model_call_ledger DROP COLUMN openmausbot_response_ciphertext;
ALTER TABLE openmausbot_model_turns DROP COLUMN renewal_generation;
