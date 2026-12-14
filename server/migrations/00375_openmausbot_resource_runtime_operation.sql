-- +goose Up
-- The ledger UUID is never a Host operation ID. Historical rows have no
-- verifiable Host ID; do not guess one or assert the Host has stopped.
ALTER TABLE openmausbot_resource_operations
  ADD COLUMN runtime_operation_id text
  CHECK (runtime_operation_id IS NULL OR runtime_operation_id ~ '^o[a-z0-9]{7}$');

CREATE UNIQUE INDEX openmausbot_resource_host_operation_id
  ON openmausbot_resource_operations (host_id, runtime_operation_id)
  WHERE runtime_operation_id IS NOT NULL;

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM openmausbot_resource_operations WHERE runtime_operation_id IS NOT NULL) THEN
    RAISE EXCEPTION 'cannot drop persisted Host operation identities';
  END IF;
END;
$$;
-- +goose StatementEnd
ALTER TABLE openmausbot_resource_operations DROP COLUMN runtime_operation_id;
