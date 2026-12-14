-- +goose Up
CREATE TABLE openmausbot_resource_grants (
  owner_id text NOT NULL CHECK (owner_id ~ '^u[a-z0-9]{7}$'),
  bot_id text NOT NULL CHECK (bot_id ~ '^bot_[a-f0-9]{32}$'),
  scope_key text NOT NULL DEFAULT '' CHECK (scope_key = ''),
  host_id text NOT NULL CHECK (host_id ~ '^h[a-z0-9]{7}$'),
  workspace_id text NOT NULL CHECK (workspace_id ~ '^w[a-z0-9]{7}$'),
  permissions text[] NOT NULL,
  version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
  created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
  updated_at timestamptz NOT NULL DEFAULT statement_timestamp(),
  revoked_at timestamptz,
  PRIMARY KEY (owner_id, bot_id, host_id, workspace_id),
  CONSTRAINT openmausbot_resource_grants_permissions_check CHECK (
    cardinality(permissions) BETWEEN 1 AND 4
    AND cardinality(array_positions(permissions, 'read')) <= 1
    AND cardinality(array_positions(permissions, 'write')) <= 1
    AND cardinality(array_positions(permissions, 'terminal')) <= 1
    AND cardinality(array_positions(permissions, 'ui')) <= 1
    AND cardinality(array_positions(permissions, 'read'))
      + cardinality(array_positions(permissions, 'write'))
      + cardinality(array_positions(permissions, 'terminal'))
      + cardinality(array_positions(permissions, 'ui')) = cardinality(permissions)
  ),
  CONSTRAINT openmausbot_resource_grants_timestamps_check CHECK (
    updated_at >= created_at
    AND (revoked_at IS NULL OR (revoked_at >= created_at AND revoked_at <= updated_at))
  ),
  CONSTRAINT openmausbot_resource_grants_personal_bot_fk
    FOREIGN KEY (bot_id, owner_id, scope_key)
    REFERENCES openmausbot_bot_mappings(bot_id, owner_id, scope_key) ON DELETE RESTRICT
);

-- +goose Down
DROP TABLE openmausbot_resource_grants;
