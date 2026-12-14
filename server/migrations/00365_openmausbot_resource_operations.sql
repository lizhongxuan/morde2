-- +goose Up
CREATE TABLE openmausbot_resource_execution_sessions (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  owner_id text NOT NULL,
  capability_id uuid NOT NULL,
  bot_id text NOT NULL,
  conversation_id text NOT NULL,
  send_id text NOT NULL,
  host_id text NOT NULL,
  workspace_id text NOT NULL,
  runtime_task_id text NOT NULL CHECK (length(runtime_task_id) BETWEEN 8 AND 128),
  grant_version bigint NOT NULL CHECK (grant_version > 0),
  host_generation bigint NOT NULL CHECK (host_generation > 0),
  host_instance_id text NOT NULL CHECK (length(host_instance_id) BETWEEN 8 AND 128),
  control_version bigint NOT NULL CHECK (control_version >= 0),
  host_ai_allowed boolean NOT NULL DEFAULT true CHECK (host_ai_allowed),
  workspace_binding_version bigint NOT NULL CHECK (workspace_binding_version > 0),
  input_revision bigint NOT NULL DEFAULT 0 CHECK (input_revision >= 0),
  workspace_checkpoint_revision bigint NOT NULL DEFAULT 0 CHECK (workspace_checkpoint_revision >= 0),
  manifest_sha256 bytea CHECK (manifest_sha256 IS NULL OR octet_length(manifest_sha256)=32),
  workspace_checkpoint_manifest_sha256 bytea CHECK (workspace_checkpoint_manifest_sha256 IS NULL OR octet_length(workspace_checkpoint_manifest_sha256)=32),
  CHECK ((manifest_sha256 IS NULL AND workspace_checkpoint_manifest_sha256 IS NULL AND input_revision=0 AND workspace_checkpoint_revision=0) OR (manifest_sha256 IS NOT NULL AND workspace_checkpoint_manifest_sha256 IS NOT NULL AND workspace_checkpoint_revision >= input_revision)),
  lease_version bigint NOT NULL DEFAULT 1 CHECK (lease_version > 0),
  lease_expires_at timestamptz NOT NULL,
  state text NOT NULL DEFAULT 'active' CHECK (state IN ('active','expired','revoked')),
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  UNIQUE (capability_id,host_id,workspace_id),
  UNIQUE (id,owner_id),
  FOREIGN KEY (capability_id) REFERENCES openmausbot_resource_turn_capabilities(id) ON DELETE RESTRICT
);

CREATE TABLE openmausbot_resource_operations (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  execution_session_id uuid NOT NULL,
  owner_id text NOT NULL,
  capability_id uuid NOT NULL,
  tool_call_id text NOT NULL CHECK (length(tool_call_id) BETWEEN 8 AND 128),
  runtime_task_id text NOT NULL CHECK (length(runtime_task_id) BETWEEN 8 AND 128),
  bot_id text NOT NULL,
  conversation_id text NOT NULL,
  send_id text NOT NULL,
  host_id text NOT NULL,
  workspace_id text NOT NULL,
  grant_version bigint NOT NULL CHECK (grant_version > 0),
  action text NOT NULL CHECK (action IN ('read','write','terminal','ui')),
  operation text NOT NULL CHECK (length(operation) BETWEEN 1 AND 128),
  parameter_digest bytea NOT NULL CHECK (octet_length(parameter_digest)=32),
  parameter_bytes integer NOT NULL CHECK (parameter_bytes BETWEEN 1 AND 16384),
  host_generation bigint NOT NULL CHECK (host_generation > 0),
  host_instance_id text NOT NULL CHECK (length(host_instance_id) BETWEEN 8 AND 128),
  control_version bigint NOT NULL CHECK (control_version >= 0),
  host_ai_allowed boolean NOT NULL DEFAULT true CHECK (host_ai_allowed),
  workspace_binding_version bigint NOT NULL CHECK (workspace_binding_version > 0),
  input_revision bigint NOT NULL DEFAULT 0 CHECK (input_revision >= 0),
  workspace_checkpoint_revision bigint NOT NULL DEFAULT 0 CHECK (workspace_checkpoint_revision >= 0),
  manifest_sha256 bytea CHECK (manifest_sha256 IS NULL OR octet_length(manifest_sha256)=32),
  workspace_checkpoint_manifest_sha256 bytea CHECK (workspace_checkpoint_manifest_sha256 IS NULL OR octet_length(workspace_checkpoint_manifest_sha256)=32),
  CHECK ((manifest_sha256 IS NULL AND workspace_checkpoint_manifest_sha256 IS NULL AND input_revision=0 AND workspace_checkpoint_revision=0) OR (manifest_sha256 IS NOT NULL AND workspace_checkpoint_manifest_sha256 IS NOT NULL AND workspace_checkpoint_revision >= input_revision)),
  lease_version bigint NOT NULL DEFAULT 1 CHECK (lease_version > 0),
  lease_expires_at timestamptz NOT NULL,
  status text NOT NULL CHECK (status IN ('prepared','dispatched','succeeded','failed','cancelled','unknown')),
  result_digest bytea CHECK (result_digest IS NULL OR octet_length(result_digest)=32),
  result_bytes integer CHECK (result_bytes IS NULL OR result_bytes BETWEEN 0 AND 4096),
  created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
  UNIQUE (capability_id,tool_call_id),
  FOREIGN KEY (execution_session_id,owner_id) REFERENCES openmausbot_resource_execution_sessions(id,owner_id) ON DELETE RESTRICT,
  FOREIGN KEY (capability_id) REFERENCES openmausbot_resource_turn_capabilities(id) ON DELETE RESTRICT,
  FOREIGN KEY (owner_id,bot_id,host_id,workspace_id)
    REFERENCES openmausbot_resource_grants(owner_id,bot_id,host_id,workspace_id) ON DELETE RESTRICT
);

CREATE INDEX openmausbot_resource_operations_active_idx
  ON openmausbot_resource_operations(owner_id,host_id,lease_expires_at,id)
  WHERE status IN ('prepared','dispatched','unknown');

-- +goose Down
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM openmausbot_resource_operations) THEN
    RAISE EXCEPTION 'cannot roll back persisted OpenMausBot resource operations';
  END IF;
END;
$$;
-- +goose StatementEnd
DROP TABLE openmausbot_resource_operations;
DROP TABLE openmausbot_resource_execution_sessions;
