-- +goose Up
ALTER TABLE openmausbot_message_deliveries
  ADD COLUMN dispatch_state text NOT NULL DEFAULT 'done'
    CHECK (dispatch_state IN ('direct','pending','claimed','sending','unknown','reconciling','done')),
  ADD COLUMN dispatch_attempts integer NOT NULL DEFAULT 0 CHECK (dispatch_attempts >= 0),
  ADD COLUMN dispatch_lease_token text,
  ADD COLUMN dispatch_lease_expires_at timestamptz,
  ADD COLUMN next_dispatch_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  ADD COLUMN dispatch_busy_confirmed_at timestamptz,
  ADD COLUMN dispatch_capability_issued boolean NOT NULL DEFAULT false,
  ADD CONSTRAINT openmausbot_message_dispatch_lease_pair
    CHECK ((dispatch_lease_token IS NULL) = (dispatch_lease_expires_at IS NULL)),
  ADD CONSTRAINT openmausbot_message_dispatch_lease_token_format
    CHECK (dispatch_lease_token IS NULL OR dispatch_lease_token ~ '^[a-f0-9]{64}$'),
  ADD CONSTRAINT openmausbot_message_dispatch_pending_state
    CHECK (dispatch_state <> 'pending' OR (state = 'queued' AND queued AND queue_id IS NULL)),
  ADD CONSTRAINT openmausbot_message_dispatch_claimed_state
    CHECK (dispatch_state <> 'claimed' OR (state = 'queued' AND queued AND dispatch_lease_token IS NOT NULL)),
  ADD CONSTRAINT openmausbot_message_dispatch_direct_state
    CHECK (dispatch_state <> 'direct' OR (state = 'sending' AND NOT queued AND dispatch_lease_token IS NULL)),
  ADD CONSTRAINT openmausbot_message_dispatch_sending_state
    CHECK (dispatch_state <> 'sending' OR (state = 'sending' AND NOT queued AND dispatch_lease_token IS NOT NULL)),
  ADD CONSTRAINT openmausbot_message_dispatch_unknown_state
    CHECK (dispatch_state NOT IN ('unknown','reconciling') OR state = 'unknown'),
  ADD CONSTRAINT openmausbot_message_dispatch_reconciling_lease
    CHECK (dispatch_state <> 'reconciling' OR dispatch_lease_token IS NOT NULL),
  ADD CONSTRAINT openmausbot_message_busy_confirmation_state
    CHECK (dispatch_busy_confirmed_at IS NULL OR dispatch_state IN ('pending','claimed')),
  ADD CONSTRAINT openmausbot_message_dispatch_capability_lease_state
    CHECK (NOT dispatch_capability_issued OR (state='queued' AND dispatch_state='claimed' AND dispatch_lease_token IS NOT NULL));

-- Existing indeterminate rows are reconciled against the runtime transcript;
-- they are never blindly redelivered. Legacy runtime queue receipts remain owned
-- by OpenMausBot and are not picked up by the Morde dispatcher.
UPDATE openmausbot_message_deliveries
SET state='unknown', queued=false, dispatch_state='unknown', next_dispatch_at=clock_timestamp()
WHERE state='queued' AND COALESCE(queue_id,'')='';

UPDATE openmausbot_message_deliveries
SET dispatch_state='unknown', next_dispatch_at=clock_timestamp()
WHERE state='unknown';

UPDATE openmausbot_message_deliveries
SET dispatch_state='direct'
WHERE state='sending';

CREATE INDEX openmausbot_message_deliveries_dispatch_due
  ON openmausbot_message_deliveries(next_dispatch_at,owner_id,bot_id,conversation_id,created_at,client_message_id)
  WHERE dispatch_state IN ('pending','unknown','claimed','sending','reconciling');

-- +goose Down
DROP INDEX openmausbot_message_deliveries_dispatch_due;
ALTER TABLE openmausbot_message_deliveries
  DROP CONSTRAINT openmausbot_message_dispatch_reconciling_lease,
  DROP CONSTRAINT openmausbot_message_dispatch_unknown_state,
  DROP CONSTRAINT openmausbot_message_dispatch_sending_state,
  DROP CONSTRAINT openmausbot_message_dispatch_direct_state,
  DROP CONSTRAINT openmausbot_message_dispatch_claimed_state,
  DROP CONSTRAINT openmausbot_message_dispatch_pending_state,
  DROP CONSTRAINT openmausbot_message_busy_confirmation_state,
  DROP CONSTRAINT openmausbot_message_dispatch_capability_lease_state,
  DROP CONSTRAINT openmausbot_message_dispatch_lease_token_format,
  DROP CONSTRAINT openmausbot_message_dispatch_lease_pair,
  DROP COLUMN next_dispatch_at,
  DROP COLUMN dispatch_lease_expires_at,
  DROP COLUMN dispatch_lease_token,
  DROP COLUMN dispatch_attempts,
  DROP COLUMN dispatch_capability_issued,
  DROP COLUMN dispatch_busy_confirmed_at,
  DROP COLUMN dispatch_state;
