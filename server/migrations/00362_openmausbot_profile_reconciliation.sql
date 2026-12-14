-- +goose Up
CREATE UNIQUE INDEX openmausbot_bot_mappings_owner_bot_unique
  ON openmausbot_bot_mappings(owner_id,bot_id);

CREATE TABLE openmausbot_profile_sync_operations (
  bot_id text PRIMARY KEY,
  owner_id text NOT NULL,
  base_version bigint NOT NULL CHECK (base_version > 0),
  target_version bigint NOT NULL CHECK (target_version = base_version + 1),
  previous_name text NOT NULL,
  previous_description text NOT NULL,
  target_name text NOT NULL,
  target_description text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  FOREIGN KEY (owner_id,bot_id)
    REFERENCES openmausbot_bot_mappings(owner_id,bot_id) ON DELETE RESTRICT
);

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM openmausbot_profile_sync_operations) THEN
    RAISE EXCEPTION 'cannot roll back pending OpenMausBot profile reconciliations';
  END IF;
END;
$$;
-- +goose StatementEnd
DROP TABLE openmausbot_profile_sync_operations;
DROP INDEX openmausbot_bot_mappings_owner_bot_unique;
