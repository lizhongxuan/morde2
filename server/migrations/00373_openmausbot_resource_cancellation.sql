-- +goose Up
ALTER TABLE openmausbot_resource_operations
  ADD COLUMN cancel_requested_at timestamptz,
  ADD COLUMN cancellation_claim_owner text,
  ADD COLUMN cancellation_claim_expires_at timestamptz,
  ADD COLUMN cancellation_retry_after timestamptz NOT NULL DEFAULT clock_timestamp(),
  ADD COLUMN cancellation_attempts integer NOT NULL DEFAULT 0 CHECK (cancellation_attempts >= 0);

ALTER TABLE openmausbot_resource_operations
  ADD CONSTRAINT openmausbot_resource_operations_cancellation_claim_check
  CHECK ((cancellation_claim_owner IS NULL) = (cancellation_claim_expires_at IS NULL));

CREATE INDEX openmausbot_resource_operations_cancellation_idx
  ON openmausbot_resource_operations(cancellation_retry_after,updated_at,id)
  WHERE cancel_requested_at IS NOT NULL AND status IN ('prepared','dispatched','unknown');

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM openmausbot_resource_operations WHERE cancel_requested_at IS NOT NULL) THEN
    RAISE EXCEPTION 'cannot roll back persisted OpenMausBot resource cancellation requests';
  END IF;
END;
$$;
-- +goose StatementEnd
DROP INDEX openmausbot_resource_operations_cancellation_idx;
ALTER TABLE openmausbot_resource_operations
  DROP CONSTRAINT openmausbot_resource_operations_cancellation_claim_check,
  DROP COLUMN cancel_requested_at,
  DROP COLUMN cancellation_claim_owner,
  DROP COLUMN cancellation_claim_expires_at,
  DROP COLUMN cancellation_retry_after,
  DROP COLUMN cancellation_attempts;
