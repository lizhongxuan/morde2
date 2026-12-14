package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/audit"
	"morde/server/internal/domain/task"
	"morde/server/internal/store/postgres/sqlcgen"
)

var _ app.OpenMausBotResourceOperationStore = (*Store)(nil)

const resourceOperationColumns = `id::text,COALESCE(runtime_operation_id,''),execution_session_id::text,owner_id,capability_id::text,tool_call_id,runtime_task_id,bot_id,conversation_id,send_id,
host_id,workspace_id,grant_version,action,operation,parameter_digest,parameter_bytes,host_generation,host_instance_id,
control_version,host_ai_allowed,workspace_binding_version,input_revision,workspace_checkpoint_revision,manifest_sha256,workspace_checkpoint_manifest_sha256,lease_version,lease_expires_at,status,result_digest,result_bytes,created_at,updated_at,cancellation_claim_owner,cancellation_attempts`

func (s *Store) BeginOpenMausBotResourceOperation(ctx context.Context, input app.BeginOpenMausBotResourceOperation) (app.OpenMausBotResourceOperationRecord, bool, error) {
	args, digest, err := canonicalResourceOperationParameters(input.Parameters)
	if err != nil || !validResourceOperationInput(input, args) {
		return app.OpenMausBotResourceOperationRecord{}, false, domain.InvalidArgument("operation", "OpenMausBot resource operation is invalid")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotResourceOperationRecord{}, false, fmt.Errorf("begin resource operation transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockOpenMausBotResourceOperationRecordAuthority(ctx, tx, input.Key.OwnerID, input.Key.CapabilityID,
		input.BotID, input.ConversationID, input.SendID, input.HostID, input.WorkspaceID, input.ExpectedGrantVersion, input.Action); err != nil {
		return app.OpenMausBotResourceOperationRecord{}, false, err
	}
	prior, err := scanOpenMausBotResourceOperationRecord(tx.QueryRow(ctx, `SELECT `+resourceOperationColumns+` FROM openmausbot_resource_operations WHERE capability_id=$1::uuid AND tool_call_id=$2 FOR UPDATE`, input.Key.CapabilityID, input.Key.ToolCallID))
	if err == nil {
		if !sameOpenMausBotResourceOperationRetry(prior, input, digest) {
			return app.OpenMausBotResourceOperationRecord{}, false, domain.NewError(domain.CodeConflict, "OpenMausBot tool call id was reused with different operation parameters")
		}
		if err := tx.Commit(ctx); err != nil {
			return app.OpenMausBotResourceOperationRecord{}, false, fmt.Errorf("commit idempotent resource operation: %w", err)
		}
		return prior, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return app.OpenMausBotResourceOperationRecord{}, false, fmt.Errorf("lookup resource operation idempotency key: %w", err)
	}
	sessionID, canonicalTaskID, sessionLease, err := ensureOpenMausBotResourceExecutionSession(ctx, tx, input)
	if err != nil {
		return app.OpenMausBotResourceOperationRecord{}, false, err
	}
	row := tx.QueryRow(ctx, `INSERT INTO openmausbot_resource_operations
(execution_session_id,owner_id,capability_id,tool_call_id,runtime_task_id,bot_id,conversation_id,send_id,host_id,workspace_id,grant_version,action,operation,parameter_digest,parameter_bytes,
host_generation,host_instance_id,control_version,host_ai_allowed,workspace_binding_version,input_revision,workspace_checkpoint_revision,manifest_sha256,workspace_checkpoint_manifest_sha256,lease_version,lease_expires_at,status,runtime_operation_id)
VALUES($1::uuid,$2,$3::uuid,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,clock_timestamp()+$26::interval,'prepared',$27)
ON CONFLICT(capability_id,tool_call_id) DO NOTHING RETURNING `+resourceOperationColumns,
		sessionID, input.Key.OwnerID, input.Key.CapabilityID, input.Key.ToolCallID, canonicalTaskID, input.BotID, input.ConversationID, input.SendID,
		input.HostID, input.WorkspaceID, input.ExpectedGrantVersion, string(input.Action), input.Operation, digest, len(args),
		input.Fence.RuntimeGeneration, input.Fence.RuntimeInstanceID, input.Fence.ControlVersion, input.Fence.AIAllowed, input.WorkspaceBindingVersion, input.InputRevision, input.WorkspaceCheckpointRevision, input.ManifestSHA256, input.WorkspaceCheckpointManifestSHA256, sessionLease, input.LeaseDuration.String(), input.NewOperationID)
	value, scanErr := scanOpenMausBotResourceOperationRecord(row)
	if errors.Is(scanErr, pgx.ErrNoRows) {
		value, scanErr = scanOpenMausBotResourceOperationRecord(tx.QueryRow(ctx, `SELECT `+resourceOperationColumns+` FROM openmausbot_resource_operations WHERE capability_id=$1::uuid AND tool_call_id=$2 FOR UPDATE`, input.Key.CapabilityID, input.Key.ToolCallID))
		if scanErr == nil && (value.Key.OwnerID != input.Key.OwnerID || value.Key.CapabilityID != input.Key.CapabilityID || value.Key.ToolCallID != input.Key.ToolCallID || !bytes.Equal(value.ParameterDigest, digest) || value.Action != input.Action || value.Operation != input.Operation || value.BotID != input.BotID || value.ConversationID != input.ConversationID || value.SendID != input.SendID || value.HostID != input.HostID || value.WorkspaceID != input.WorkspaceID || value.GrantVersion != input.ExpectedGrantVersion || value.RuntimeTaskID != canonicalTaskID || value.Fence != input.Fence || value.WorkspaceBindingVersion != input.WorkspaceBindingVersion || value.InputRevision != input.InputRevision || value.WorkspaceCheckpointRevision != input.WorkspaceCheckpointRevision || !bytes.Equal(value.ManifestSHA256, input.ManifestSHA256) || !bytes.Equal(value.WorkspaceCheckpointManifestSHA256, input.WorkspaceCheckpointManifestSHA256)) {
			return app.OpenMausBotResourceOperationRecord{}, false, domain.NewError(domain.CodeConflict, "OpenMausBot tool call id was reused with different operation parameters")
		}
		if scanErr != nil {
			return app.OpenMausBotResourceOperationRecord{}, false, fmt.Errorf("load existing resource operation: %w", scanErr)
		}
		if err := tx.Commit(ctx); err != nil {
			return app.OpenMausBotResourceOperationRecord{}, false, fmt.Errorf("commit idempotent resource operation: %w", err)
		}
		return value, false, nil
	}
	if scanErr != nil {
		return app.OpenMausBotResourceOperationRecord{}, false, fmt.Errorf("insert resource operation: %w", scanErr)
	}
	if err := writeOpenMausBotResourceOperationAudit(ctx, tx, value, "admitted", "", string(value.Status), nil, nil); err != nil {
		return app.OpenMausBotResourceOperationRecord{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotResourceOperationRecord{}, false, fmt.Errorf("commit resource operation: %w", err)
	}
	return value, true, nil
}

func sameOpenMausBotResourceOperationRetry(value app.OpenMausBotResourceOperationRecord, input app.BeginOpenMausBotResourceOperation, digest []byte) bool {
	return value.Key.OwnerID == input.Key.OwnerID && value.Key.CapabilityID == input.Key.CapabilityID && value.Key.ToolCallID == input.Key.ToolCallID &&
		bytes.Equal(value.ParameterDigest, digest) && value.Action == input.Action && value.Operation == input.Operation && value.BotID == input.BotID &&
		value.ConversationID == input.ConversationID && value.SendID == input.SendID && value.HostID == input.HostID && value.WorkspaceID == input.WorkspaceID &&
		value.GrantVersion == input.ExpectedGrantVersion && value.Fence == input.Fence && value.WorkspaceBindingVersion == input.WorkspaceBindingVersion &&
		value.InputRevision == input.InputRevision && bytes.Equal(value.ManifestSHA256, input.ManifestSHA256)
}

func ensureOpenMausBotResourceExecutionSession(ctx context.Context, tx pgx.Tx, input app.BeginOpenMausBotResourceOperation) (string, string, int64, error) {
	var id, taskID, instance, state string
	var aiAllowed bool
	var grant, generation, control, binding, inputRevision, checkpointRevision, lease int64
	var manifestSHA256, checkpointManifestSHA256 []byte
	var expiry time.Time
	err := tx.QueryRow(ctx, `SELECT id::text,runtime_task_id,grant_version,host_generation,host_instance_id,control_version,host_ai_allowed,workspace_binding_version,input_revision,workspace_checkpoint_revision,manifest_sha256,workspace_checkpoint_manifest_sha256,lease_version,lease_expires_at,state FROM openmausbot_resource_execution_sessions WHERE capability_id=$1::uuid AND owner_id=$2 AND host_id=$3 AND workspace_id=$4 FOR UPDATE`, input.Key.CapabilityID, input.Key.OwnerID, input.HostID, input.WorkspaceID).Scan(&id, &taskID, &grant, &generation, &instance, &control, &aiAllowed, &binding, &inputRevision, &checkpointRevision, &manifestSHA256, &checkpointManifestSHA256, &lease, &expiry, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `INSERT INTO openmausbot_resource_execution_sessions(owner_id,capability_id,bot_id,conversation_id,send_id,host_id,workspace_id,runtime_task_id,grant_version,host_generation,host_instance_id,control_version,host_ai_allowed,workspace_binding_version,input_revision,workspace_checkpoint_revision,manifest_sha256,workspace_checkpoint_manifest_sha256,lease_expires_at) VALUES($1,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,clock_timestamp()+$19::interval) ON CONFLICT(capability_id,host_id,workspace_id) DO NOTHING RETURNING id::text,runtime_task_id,grant_version,host_generation,host_instance_id,control_version,host_ai_allowed,workspace_binding_version,input_revision,workspace_checkpoint_revision,manifest_sha256,workspace_checkpoint_manifest_sha256,lease_version,lease_expires_at,state`, input.Key.OwnerID, input.Key.CapabilityID, input.BotID, input.ConversationID, input.SendID, input.HostID, input.WorkspaceID, input.NewRuntimeTaskID, input.ExpectedGrantVersion, input.Fence.RuntimeGeneration, input.Fence.RuntimeInstanceID, input.Fence.ControlVersion, input.Fence.AIAllowed, input.WorkspaceBindingVersion, input.InputRevision, input.WorkspaceCheckpointRevision, input.ManifestSHA256, input.WorkspaceCheckpointManifestSHA256, input.LeaseDuration.String()).Scan(&id, &taskID, &grant, &generation, &instance, &control, &aiAllowed, &binding, &inputRevision, &checkpointRevision, &manifestSHA256, &checkpointManifestSHA256, &lease, &expiry, &state)
		if errors.Is(err, pgx.ErrNoRows) {
			err = tx.QueryRow(ctx, `SELECT id::text,runtime_task_id,grant_version,host_generation,host_instance_id,control_version,host_ai_allowed,workspace_binding_version,input_revision,workspace_checkpoint_revision,manifest_sha256,workspace_checkpoint_manifest_sha256,lease_version,lease_expires_at,state FROM openmausbot_resource_execution_sessions WHERE capability_id=$1::uuid AND owner_id=$2 AND host_id=$3 AND workspace_id=$4 FOR UPDATE`, input.Key.CapabilityID, input.Key.OwnerID, input.HostID, input.WorkspaceID).Scan(&id, &taskID, &grant, &generation, &instance, &control, &aiAllowed, &binding, &inputRevision, &checkpointRevision, &manifestSHA256, &checkpointManifestSHA256, &lease, &expiry, &state)
		}
	}
	if err != nil {
		return "", "", 0, fmt.Errorf("create or lock resource execution session: %w", err)
	}
	if state != "active" || !expiry.After(time.Now()) || grant != input.ExpectedGrantVersion || generation != input.Fence.RuntimeGeneration || instance != input.Fence.RuntimeInstanceID || control != input.Fence.ControlVersion || aiAllowed != input.Fence.AIAllowed || binding != input.WorkspaceBindingVersion || inputRevision != input.InputRevision || checkpointRevision != input.WorkspaceCheckpointRevision || !bytes.Equal(manifestSHA256, input.ManifestSHA256) || !bytes.Equal(checkpointManifestSHA256, input.WorkspaceCheckpointManifestSHA256) {
		return "", "", 0, domain.NewError(domain.CodeConflict, "resource execution session fence changed or expired")
	}
	return id, taskID, lease, nil
}

func (s *Store) MarkOpenMausBotResourceOperationDispatched(ctx context.Context, key app.OpenMausBotResourceOperationKey, expectedLease int64, fence app.AgentHostFence) (app.OpenMausBotResourceOperationRecord, error) {
	return s.transitionOpenMausBotResourceOperationRecord(ctx, key, expectedLease, fence, func(tx pgx.Tx, v app.OpenMausBotResourceOperationRecord) (app.OpenMausBotResourceOperationRecord, error) {
		if err := lockOpenMausBotResourceOperationRecordAuthority(ctx, tx, v.Key.OwnerID, v.Key.CapabilityID, v.BotID, v.ConversationID, v.SendID, v.HostID, v.WorkspaceID, v.GrantVersion, v.Action); err != nil {
			return v, err
		}
		if err := validateResourceExecutionSession(ctx, tx, v); err != nil {
			return v, err
		}
		if !domain.ValidOperationID(v.RuntimeOperationID) || v.Status != task.OperationPrepared || v.LeaseVersion != expectedLease || v.Fence != fence {
			return v, domain.NewError(domain.CodeConflict, "resource operation lease or Host fence changed")
		}
		return scanOpenMausBotResourceOperationRecord(tx.QueryRow(ctx, `UPDATE openmausbot_resource_operations SET status='dispatched',updated_at=clock_timestamp() WHERE id=$1::uuid AND status='prepared' AND lease_version=$2 RETURNING `+resourceOperationColumns, v.OperationID, expectedLease))
	})
}

func (s *Store) RenewOpenMausBotResourceOperationLease(ctx context.Context, key app.OpenMausBotResourceOperationKey, expectedLease, expectedGrant int64, fence app.AgentHostFence, duration time.Duration) (app.OpenMausBotResourceOperationRecord, error) {
	return s.transitionOpenMausBotResourceOperationRecord(ctx, key, expectedLease, fence, func(tx pgx.Tx, v app.OpenMausBotResourceOperationRecord) (app.OpenMausBotResourceOperationRecord, error) {
		if v.GrantVersion != expectedGrant {
			return v, domain.NewError(domain.CodeConflict, "resource grant version changed")
		}
		if err := lockOpenMausBotResourceOperationRecordAuthority(ctx, tx, v.Key.OwnerID, v.Key.CapabilityID, v.BotID, v.ConversationID, v.SendID, v.HostID, v.WorkspaceID, expectedGrant, v.Action); err != nil {
			return v, err
		}
		if v.Status != task.OperationPrepared && v.Status != task.OperationDispatched {
			return v, domain.NewError(domain.CodeConflict, "resource operation cannot be renewed")
		}
		if duration < 5*time.Second || duration > 5*time.Minute {
			return v, domain.InvalidArgument("duration", "resource operation lease duration is invalid")
		}
		var nextLease int64
		var expires time.Time
		err := tx.QueryRow(ctx, `UPDATE openmausbot_resource_execution_sessions SET lease_version=lease_version+1,lease_expires_at=clock_timestamp()+$2::interval,updated_at=clock_timestamp() WHERE id=$1::uuid AND lease_version=$3 AND state='active' AND lease_expires_at>clock_timestamp() RETURNING lease_version,lease_expires_at`, v.ExecutionSessionID, duration.String(), expectedLease).Scan(&nextLease, &expires)
		if err != nil {
			return v, domain.NewError(domain.CodeConflict, "resource execution session lease changed or expired")
		}
		if _, err := tx.Exec(ctx, `UPDATE openmausbot_resource_operations SET lease_version=$2,lease_expires_at=$3,updated_at=clock_timestamp() WHERE execution_session_id=$1::uuid AND status IN ('prepared','dispatched')`, v.ExecutionSessionID, nextLease, expires); err != nil {
			return v, fmt.Errorf("renew resource execution session operations: %w", err)
		}
		return scanOpenMausBotResourceOperationRecord(tx.QueryRow(ctx, `SELECT `+resourceOperationColumns+` FROM openmausbot_resource_operations WHERE id=$1::uuid`, v.OperationID))
	})
}

func (s *Store) SettleOpenMausBotResourceOperation(ctx context.Context, key app.OpenMausBotResourceOperationKey, expectedLease int64, status task.OperationStatus, result json.RawMessage) (app.OpenMausBotResourceOperationRecord, error) {
	if status != task.OperationSucceeded && status != task.OperationFailed && status != task.OperationCancelled && status != task.OperationUnknown {
		return app.OpenMausBotResourceOperationRecord{}, domain.InvalidArgument("status", "resource operation settlement status is invalid")
	}
	if len(result) > app.OpenMausBotResourceOperationRecordResultMaxBytes {
		return app.OpenMausBotResourceOperationRecord{}, domain.InvalidArgument("result", "resource operation result is too large")
	}
	var resultDigest []byte
	if len(result) > 0 {
		var payload any
		if err := json.Unmarshal(result, &payload); err != nil {
			return app.OpenMausBotResourceOperationRecord{}, domain.InvalidArgument("result", "resource operation result is invalid")
		}
		sum := sha256.Sum256(result)
		resultDigest = sum[:]
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotResourceOperationRecord{}, fmt.Errorf("begin resource operation settlement: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	value, err := scanOpenMausBotResourceOperationRecord(tx.QueryRow(ctx, `SELECT `+resourceOperationColumns+` FROM openmausbot_resource_operations WHERE owner_id=$1 AND capability_id=$2::uuid AND tool_call_id=$3 FOR UPDATE`, key.OwnerID, key.CapabilityID, key.ToolCallID))
	if err != nil {
		return app.OpenMausBotResourceOperationRecord{}, err
	}
	if value.LeaseVersion != expectedLease || !task.CanTransitionOperation(value.Status, status) ||
		(value.Status == task.OperationPrepared && status != task.OperationCancelled) ||
		(value.Status != task.OperationPrepared && value.Status != task.OperationDispatched && value.Status != task.OperationUnknown) {
		return app.OpenMausBotResourceOperationRecord{}, domain.NewError(domain.CodeConflict, "resource operation state changed")
	}
	previousStatus := value.Status
	if status == task.OperationSucceeded {
		// Success is the point at which the result can be returned to the model.
		// Serialize that admission with grant/capability revocation and ensure the
		// workspace execution session still owns the same live lease and fence.
		if err := lockOpenMausBotResourceOperationRecordAuthority(ctx, tx, value.Key.OwnerID, value.Key.CapabilityID,
			value.BotID, value.ConversationID, value.SendID, value.HostID, value.WorkspaceID, value.GrantVersion, value.Action); err != nil {
			return app.OpenMausBotResourceOperationRecord{}, err
		}
		if err := validateResourceExecutionSession(ctx, tx, value); err != nil {
			return app.OpenMausBotResourceOperationRecord{}, err
		}
	}
	value, err = scanOpenMausBotResourceOperationRecord(tx.QueryRow(ctx, `UPDATE openmausbot_resource_operations SET status=$4,result_digest=$5,result_bytes=$6,updated_at=clock_timestamp() WHERE id=$1::uuid AND lease_version=$2 AND owner_id=$3 RETURNING `+resourceOperationColumns, value.OperationID, expectedLease, key.OwnerID, string(status), resultDigest, len(result)))
	if err != nil {
		return app.OpenMausBotResourceOperationRecord{}, fmt.Errorf("settle resource operation: %w", err)
	}
	if err := writeOpenMausBotResourceOperationAudit(ctx, tx, value, "settled", string(previousStatus), string(status), nil, nil); err != nil {
		return app.OpenMausBotResourceOperationRecord{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotResourceOperationRecord{}, err
	}
	value.ResultAvailable = false
	return value, nil
}

func (s *Store) AdvanceOpenMausBotResourceWorkspaceCheckpoint(ctx context.Context, key app.OpenMausBotResourceOperationKey, hostID, workspaceID string, expectedLeaseVersion, expectedGrantVersion int64, fence app.AgentHostFence, expectedCheckpointRevision, nextCheckpointRevision int64, nextManifestSHA256 []byte) (app.OpenMausBotResourceOperationRecord, error) {
	if !domain.ValidHostID(hostID) || !domain.ValidWorkspaceID(workspaceID) || expectedCheckpointRevision < 0 || nextCheckpointRevision != expectedCheckpointRevision+1 || len(nextManifestSHA256) != sha256.Size {
		return app.OpenMausBotResourceOperationRecord{}, domain.InvalidArgument("checkpoint", "resource workspace checkpoint advance is invalid")
	}
	return s.transitionOpenMausBotResourceOperationRecord(ctx, key, expectedLeaseVersion, fence, func(tx pgx.Tx, v app.OpenMausBotResourceOperationRecord) (app.OpenMausBotResourceOperationRecord, error) {
		if v.HostID != hostID || v.WorkspaceID != workspaceID || v.GrantVersion != expectedGrantVersion || v.Action != app.OpenMausBotResourceWrite || v.Operation != "workspace.file.write" || v.Status != task.OperationSucceeded || v.WorkspaceCheckpointRevision != expectedCheckpointRevision || len(v.ManifestSHA256) != sha256.Size || len(v.WorkspaceCheckpointManifestSHA256) != sha256.Size {
			return v, domain.NewError(domain.CodeConflict, "resource operation is not eligible to advance this workspace checkpoint")
		}
		if err := lockOpenMausBotResourceOperationRecordAuthority(ctx, tx, v.Key.OwnerID, v.Key.CapabilityID, v.BotID, v.ConversationID, v.SendID, hostID, workspaceID, expectedGrantVersion, app.OpenMausBotResourceWrite); err != nil {
			return v, err
		}
		if err := validateResourceExecutionSession(ctx, tx, v); err != nil {
			return v, err
		}
		var sessionRevision int64
		err := tx.QueryRow(ctx, `UPDATE openmausbot_resource_execution_sessions SET workspace_checkpoint_revision=$3,workspace_checkpoint_manifest_sha256=$4,updated_at=clock_timestamp() WHERE id=$1::uuid AND lease_version=$2 AND workspace_checkpoint_revision=$5 AND manifest_sha256=$6 AND workspace_checkpoint_manifest_sha256=$7 AND state='active' AND lease_expires_at>clock_timestamp() RETURNING workspace_checkpoint_revision`, v.ExecutionSessionID, expectedLeaseVersion, nextCheckpointRevision, nextManifestSHA256, expectedCheckpointRevision, v.ManifestSHA256, v.WorkspaceCheckpointManifestSHA256).Scan(&sessionRevision)
		if err != nil || sessionRevision != nextCheckpointRevision {
			return v, domain.NewError(domain.CodeConflict, "workspace checkpoint revision or manifest changed")
		}
		updated, err := scanOpenMausBotResourceOperationRecord(tx.QueryRow(ctx, `UPDATE openmausbot_resource_operations SET workspace_checkpoint_revision=$4,workspace_checkpoint_manifest_sha256=$5,updated_at=clock_timestamp() WHERE id=$1::uuid AND owner_id=$2 AND lease_version=$3 AND status='succeeded' AND workspace_checkpoint_revision=$6 AND manifest_sha256=$7 RETURNING `+resourceOperationColumns, v.OperationID, key.OwnerID, expectedLeaseVersion, nextCheckpointRevision, nextManifestSHA256, expectedCheckpointRevision, v.ManifestSHA256))
		if err != nil {
			return v, domain.NewError(domain.CodeConflict, "resource operation checkpoint compare-and-swap failed")
		}
		return updated, nil
	})
}

func (s *Store) transitionOpenMausBotResourceOperationRecord(ctx context.Context, key app.OpenMausBotResourceOperationKey, expectedLease int64, fence app.AgentHostFence, fn func(pgx.Tx, app.OpenMausBotResourceOperationRecord) (app.OpenMausBotResourceOperationRecord, error)) (app.OpenMausBotResourceOperationRecord, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotResourceOperationRecord{}, fmt.Errorf("begin resource operation transition: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	v, err := scanOpenMausBotResourceOperationRecord(tx.QueryRow(ctx, `SELECT `+resourceOperationColumns+` FROM openmausbot_resource_operations WHERE owner_id=$1 AND capability_id=$2::uuid AND tool_call_id=$3 FOR UPDATE`, key.OwnerID, key.CapabilityID, key.ToolCallID))
	if err != nil {
		return app.OpenMausBotResourceOperationRecord{}, err
	}
	if v.LeaseVersion != expectedLease || v.Fence != fence {
		return app.OpenMausBotResourceOperationRecord{}, domain.NewError(domain.CodeConflict, "resource operation lease or fence changed")
	}
	previous := v
	v, err = fn(tx, v)
	if err != nil {
		return app.OpenMausBotResourceOperationRecord{}, err
	}
	if v.Status != previous.Status {
		if err := writeOpenMausBotResourceOperationAudit(ctx, tx, v, "state_transition", string(previous.Status), string(v.Status), nil, nil); err != nil {
			return app.OpenMausBotResourceOperationRecord{}, err
		}
	} else if v.WorkspaceCheckpointRevision != previous.WorkspaceCheckpointRevision {
		if err := writeOpenMausBotResourceOperationAudit(ctx, tx, v, "workspace_checkpoint", string(v.Status), string(v.Status), &previous.WorkspaceCheckpointRevision, &v.WorkspaceCheckpointRevision); err != nil {
			return app.OpenMausBotResourceOperationRecord{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotResourceOperationRecord{}, err
	}
	return v, nil
}

// writeOpenMausBotResourceOperationAudit stores only lifecycle and resource
// authorization metadata. Request parameters, paths, contents, result payloads,
// and digests are deliberately excluded from the audit detail.
func writeOpenMausBotResourceOperationAudit(ctx context.Context, tx pgx.Tx, value app.OpenMausBotResourceOperationRecord, phase, fromStatus, status string, fromCheckpoint, checkpoint *int64) error {
	detail := map[string]any{
		"phase":               phase,
		"resource_permission": string(value.Action),
		"bot_id":              value.BotID,
		"host_id":             value.HostID,
		"workspace_id":        value.WorkspaceID,
		"grant_version":       value.GrantVersion,
		"status":              status,
	}
	if fromStatus != "" {
		detail["from_status"] = fromStatus
	}
	if fromCheckpoint != nil && checkpoint != nil {
		detail["from_checkpoint_revision"] = *fromCheckpoint
		detail["checkpoint_revision"] = *checkpoint
	}
	params, err := auditParams(audit.Entry{
		ActorID: value.Key.OwnerID, ActorKind: audit.ActorClient,
		Action: audit.ActionOpenMausBotResourceOperation, Target: value.OperationID,
		Detail: detail,
	})
	if err != nil {
		return fmt.Errorf("encode OpenMausBot resource operation audit: %w", err)
	}
	if _, err := sqlcgen.New(tx).CreateAuditLog(ctx, params); err != nil {
		return fmt.Errorf("write OpenMausBot resource operation audit: %w", err)
	}
	return nil
}

func (s *Store) GetOpenMausBotResourceOperation(ctx context.Context, key app.OpenMausBotResourceOperationKey) (app.OpenMausBotResourceOperationRecord, error) {
	return scanOpenMausBotResourceOperationRecord(s.pool.QueryRow(ctx, `SELECT `+resourceOperationColumns+` FROM openmausbot_resource_operations WHERE owner_id=$1 AND capability_id=$2::uuid AND tool_call_id=$3`, key.OwnerID, key.CapabilityID, key.ToolCallID))
}

func (s *Store) ListActiveOpenMausBotResourceOperations(ctx context.Context, ownerID, hostID string, fence app.AgentHostFence) ([]app.OpenMausBotResourceOperationRecord, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+resourceOperationColumns+` FROM openmausbot_resource_operations WHERE owner_id=$1 AND host_id=$2 AND host_generation=$3 AND host_instance_id=$4 AND control_version=$5 AND status IN ('prepared','dispatched','unknown') ORDER BY lease_expires_at,id`, ownerID, hostID, fence.RuntimeGeneration, fence.RuntimeInstanceID, fence.ControlVersion)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []app.OpenMausBotResourceOperationRecord{}
	for rows.Next() {
		v, e := scanOpenMausBotResourceOperationRecord(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func cancelOrQueueRevokedOpenMausBotResourceOperations(ctx context.Context, tx pgx.Tx, ownerID, botID, hostID, workspaceID string, grantVersion int64) error {
	rows, err := tx.Query(ctx, `SELECT `+resourceOperationColumns+` FROM openmausbot_resource_operations
WHERE execution_session_id IN (
  SELECT id FROM openmausbot_resource_execution_sessions
  WHERE owner_id=$1 AND bot_id=$2 AND host_id=$3 AND workspace_id=$4 AND state='revoked' AND grant_version=$5
)
AND status IN ('prepared','dispatched','unknown')
ORDER BY updated_at,id FOR UPDATE`, ownerID, botID, hostID, workspaceID, grantVersion)
	if err != nil {
		return fmt.Errorf("select revoked resource operations: %w", err)
	}
	operations := make([]app.OpenMausBotResourceOperationRecord, 0)
	for rows.Next() {
		value, scanErr := scanOpenMausBotResourceOperationRecord(rows)
		if scanErr != nil {
			rows.Close()
			return fmt.Errorf("scan revoked resource operation: %w", scanErr)
		}
		operations = append(operations, value)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("read revoked resource operations: %w", err)
	}
	rows.Close()
	for _, operation := range operations {
		// Prepared operations never crossed the dispatch boundary. The current
		// read broker executes from an immutable local snapshot, so revoking a
		// read operation also safely prevents its final response from settling.
		if operation.Status == task.OperationPrepared || operation.Action == app.OpenMausBotResourceRead {
			previous := operation.Status
			updated, updateErr := scanOpenMausBotResourceOperationRecord(tx.QueryRow(ctx, `UPDATE openmausbot_resource_operations
SET status='cancelled',cancel_requested_at=COALESCE(cancel_requested_at,clock_timestamp()),cancellation_claim_owner=NULL,
cancellation_claim_expires_at=NULL,result_digest=NULL,result_bytes=NULL,updated_at=clock_timestamp()
WHERE id=$1::uuid AND status=$2 RETURNING `+resourceOperationColumns, operation.OperationID, string(previous)))
			if updateErr != nil {
				return fmt.Errorf("cancel revoked resource operation that was not Host-dispatched: %w", updateErr)
			}
			if err := writeOpenMausBotResourceOperationAudit(ctx, tx, updated, "settled", string(previous), string(task.OperationCancelled), nil, nil); err != nil {
				return err
			}
			continue
		}
		updated, updateErr := scanOpenMausBotResourceOperationRecord(tx.QueryRow(ctx, `UPDATE openmausbot_resource_operations
SET cancel_requested_at=COALESCE(cancel_requested_at,clock_timestamp()),cancellation_retry_after=LEAST(cancellation_retry_after,clock_timestamp()),
updated_at=clock_timestamp()
WHERE id=$1::uuid AND status=$2 RETURNING `+resourceOperationColumns, operation.OperationID, string(operation.Status)))
		if updateErr != nil {
			return fmt.Errorf("queue revoked Host resource operation cancellation: %w", updateErr)
		}
		if err := writeOpenMausBotResourceOperationAudit(ctx, tx, updated, "cancellation_requested", string(operation.Status), string(operation.Status), nil, nil); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ClaimOpenMausBotResourceOperationsForCancellation(ctx context.Context, workerID string, lease time.Duration, limit int) ([]app.OpenMausBotResourceOperationRecord, error) {
	if ctx == nil || !validResourceOperationIdentifier(workerID, 1, 128) || lease < 5*time.Second || lease > 5*time.Minute || limit < 1 || limit > 64 {
		return nil, domain.InvalidArgument("cancellation_claim", "OpenMausBot resource cancellation claim is invalid")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin resource cancellation claim: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `WITH candidates AS (
  SELECT o.id FROM openmausbot_resource_operations o
  JOIN openmausbot_resource_execution_sessions s ON s.id=o.execution_session_id
  JOIN openmausbot_resource_turn_capabilities c ON c.id=o.capability_id
  JOIN openmausbot_resource_grants g ON (g.owner_id,g.bot_id,g.host_id,g.workspace_id)=(o.owner_id,o.bot_id,o.host_id,o.workspace_id)
  WHERE o.status IN ('prepared','dispatched','unknown')
    AND (o.cancel_requested_at IS NOT NULL OR s.state<>'active' OR s.lease_expires_at<=clock_timestamp()
      OR s.grant_version<>o.grant_version OR c.revoked_at IS NOT NULL OR c.expires_at<=clock_timestamp()
      OR g.revoked_at IS NOT NULL OR g.version<>o.grant_version)
    AND o.cancellation_retry_after<=clock_timestamp()
    AND (o.cancellation_claim_expires_at IS NULL OR o.cancellation_claim_expires_at<=clock_timestamp())
  ORDER BY o.cancellation_retry_after,o.updated_at,o.id
  FOR UPDATE OF o SKIP LOCKED
  LIMIT $3
), claimed AS (
  UPDATE openmausbot_resource_operations o
  SET cancel_requested_at=COALESCE(o.cancel_requested_at,clock_timestamp()),
      cancellation_claim_owner=$1,
      cancellation_claim_expires_at=clock_timestamp()+$2::interval,
      cancellation_attempts=CASE WHEN o.cancellation_attempts<2147483647 THEN o.cancellation_attempts+1 ELSE o.cancellation_attempts END,
      updated_at=clock_timestamp()
  FROM candidates c WHERE o.id=c.id
  RETURNING o.*
)
-- A sibling read of the base table sees the pre-claim snapshot.
SELECT `+resourceOperationColumns+` FROM claimed ORDER BY cancellation_retry_after,updated_at,id`, workerID, lease.String(), limit)
	if err != nil {
		return nil, fmt.Errorf("claim revoked resource operations: %w", err)
	}
	claimed := make([]app.OpenMausBotResourceOperationRecord, 0, limit)
	for rows.Next() {
		value, scanErr := scanOpenMausBotResourceOperationRecord(rows)
		if scanErr != nil {
			rows.Close()
			return nil, fmt.Errorf("scan claimed resource operation: %w", scanErr)
		}
		claimed = append(claimed, value)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("read claimed resource operations: %w", err)
	}
	rows.Close()
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit resource cancellation claim: %w", err)
	}
	return claimed, nil
}

func (s *Store) ReleaseOpenMausBotResourceCancellationClaim(ctx context.Context, key app.OpenMausBotResourceOperationKey, workerID string, retryAfter time.Duration) error {
	if ctx == nil || !validResourceOperationKey(key) || !validResourceOperationIdentifier(workerID, 1, 128) || retryAfter < 0 || retryAfter > time.Hour {
		return domain.InvalidArgument("cancellation_claim", "OpenMausBot resource cancellation claim is invalid")
	}
	result, err := s.pool.Exec(ctx, `UPDATE openmausbot_resource_operations
SET cancellation_claim_owner=NULL,cancellation_claim_expires_at=NULL,
    cancellation_retry_after=clock_timestamp()+$4::interval,updated_at=clock_timestamp()
WHERE owner_id=$1 AND capability_id=$2::uuid AND tool_call_id=$3
  AND cancellation_claim_owner=$5 AND cancellation_claim_expires_at>clock_timestamp()
  AND status IN ('prepared','dispatched','unknown')`, key.OwnerID, key.CapabilityID, key.ToolCallID, retryAfter.String(), workerID)
	if err != nil {
		return fmt.Errorf("release resource cancellation claim: %w", err)
	}
	if result.RowsAffected() != 1 {
		return domain.NewError(domain.CodeConflict, "OpenMausBot resource cancellation claim changed")
	}
	return nil
}

func (s *Store) SettleRevokedOpenMausBotResourceOperation(ctx context.Context, key app.OpenMausBotResourceOperationKey, workerID string,
	expectedLease int64, status task.OperationStatus, result json.RawMessage) (app.OpenMausBotResourceOperationRecord, error) {
	if ctx == nil || !validResourceOperationKey(key) || !validResourceOperationIdentifier(workerID, 1, 128) || expectedLease < 1 ||
		(status != task.OperationSucceeded && status != task.OperationFailed && status != task.OperationCancelled) || len(result) > app.OpenMausBotResourceOperationRecordResultMaxBytes {
		return app.OpenMausBotResourceOperationRecord{}, domain.InvalidArgument("settlement", "revoked OpenMausBot resource operation settlement is invalid")
	}
	var resultDigest []byte
	if len(result) > 0 {
		var payload any
		if err := json.Unmarshal(result, &payload); err != nil {
			return app.OpenMausBotResourceOperationRecord{}, domain.InvalidArgument("result", "OpenMausBot resource cancellation evidence is invalid")
		}
		digest := sha256.Sum256(result)
		resultDigest = digest[:]
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return app.OpenMausBotResourceOperationRecord{}, fmt.Errorf("begin revoked resource operation settlement: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	value, err := scanOpenMausBotResourceOperationRecord(tx.QueryRow(ctx, `SELECT `+resourceOperationColumns+` FROM openmausbot_resource_operations
WHERE owner_id=$1 AND capability_id=$2::uuid AND tool_call_id=$3 FOR UPDATE`, key.OwnerID, key.CapabilityID, key.ToolCallID))
	if err != nil {
		return app.OpenMausBotResourceOperationRecord{}, err
	}
	if value.LeaseVersion != expectedLease || value.CancellationClaimOwner != workerID ||
		value.Status != task.OperationDispatched && value.Status != task.OperationUnknown && value.Status != task.OperationPrepared ||
		!task.CanTransitionOperation(value.Status, status) {
		return app.OpenMausBotResourceOperationRecord{}, domain.NewError(domain.CodeConflict, "revoked resource operation state or claim changed")
	}
	if value.Status != task.OperationPrepared && value.Action != app.OpenMausBotResourceRead && !domain.ValidOperationID(value.RuntimeOperationID) {
		return app.OpenMausBotResourceOperationRecord{}, domain.NewError(domain.CodeConflict, "revoked resource operation has no verifiable Host identity")
	}
	if value.Status == task.OperationPrepared && status != task.OperationCancelled {
		return app.OpenMausBotResourceOperationRecord{}, domain.NewError(domain.CodeConflict, "a prepared resource operation can only be cancelled")
	}
	var revoked bool
	err = tx.QueryRow(ctx, `SELECT (s.state<>'active' OR s.lease_expires_at<=clock_timestamp() OR s.grant_version<>o.grant_version
  OR c.revoked_at IS NOT NULL OR c.expires_at<=clock_timestamp() OR g.revoked_at IS NOT NULL OR g.version<>o.grant_version)
FROM openmausbot_resource_operations o
JOIN openmausbot_resource_execution_sessions s ON s.id=o.execution_session_id
JOIN openmausbot_resource_turn_capabilities c ON c.id=o.capability_id
JOIN openmausbot_resource_grants g ON (g.owner_id,g.bot_id,g.host_id,g.workspace_id)=(o.owner_id,o.bot_id,o.host_id,o.workspace_id)
WHERE o.id=$1::uuid AND o.cancellation_claim_owner=$2 AND o.cancellation_claim_expires_at>clock_timestamp()
FOR UPDATE OF s,c,g`, value.OperationID, workerID).Scan(&revoked)
	if err != nil || !revoked {
		return app.OpenMausBotResourceOperationRecord{}, domain.NewError(domain.CodeConflict, "resource operation authority is still active or its cancellation claim expired")
	}
	previous := value.Status
	value, err = scanOpenMausBotResourceOperationRecord(tx.QueryRow(ctx, `UPDATE openmausbot_resource_operations
SET status=$4,result_digest=$5,result_bytes=$6,cancellation_claim_owner=NULL,cancellation_claim_expires_at=NULL,
    updated_at=clock_timestamp()
WHERE id=$1::uuid AND owner_id=$2 AND lease_version=$3 AND cancellation_claim_owner=$7
RETURNING `+resourceOperationColumns, value.OperationID, key.OwnerID, expectedLease, string(status), resultDigest, len(result), workerID))
	if err != nil {
		return app.OpenMausBotResourceOperationRecord{}, fmt.Errorf("settle revoked resource operation: %w", err)
	}
	if err := writeOpenMausBotResourceOperationAudit(ctx, tx, value, "reconciled", string(previous), string(status), nil, nil); err != nil {
		return app.OpenMausBotResourceOperationRecord{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return app.OpenMausBotResourceOperationRecord{}, err
	}
	value.ResultAvailable = false
	return value, nil
}

func validateResourceExecutionSession(ctx context.Context, tx pgx.Tx, v app.OpenMausBotResourceOperationRecord) error {
	var valid bool
	err := tx.QueryRow(ctx, `SELECT state='active' AND lease_expires_at>clock_timestamp() AND lease_version=$2 AND runtime_task_id=$3 AND grant_version=$4 AND host_generation=$5 AND host_instance_id=$6 AND control_version=$7 AND host_ai_allowed=$8 AND workspace_binding_version=$9 AND input_revision=$10 AND workspace_checkpoint_revision=$11 AND manifest_sha256 IS NOT DISTINCT FROM $12 AND workspace_checkpoint_manifest_sha256 IS NOT DISTINCT FROM $13 FROM openmausbot_resource_execution_sessions WHERE id=$1::uuid FOR UPDATE`, v.ExecutionSessionID, v.LeaseVersion, v.RuntimeTaskID, v.GrantVersion, v.Fence.RuntimeGeneration, v.Fence.RuntimeInstanceID, v.Fence.ControlVersion, v.Fence.AIAllowed, v.WorkspaceBindingVersion, v.InputRevision, v.WorkspaceCheckpointRevision, v.ManifestSHA256, v.WorkspaceCheckpointManifestSHA256).Scan(&valid)
	if err != nil || !valid {
		return domain.NewError(domain.CodeConflict, "resource execution session fence or lease changed")
	}
	return nil
}

func lockOpenMausBotResourceOperationRecordAuthority(ctx context.Context, tx pgx.Tx, ownerID, capabilityID, botID, conversationID, sendID, hostID, workspaceID string, grantVersion int64, action app.OpenMausBotResourcePermission) error {
	var valid bool
	err := tx.QueryRow(ctx, `SELECT c.revoked_at IS NULL AND c.expires_at>clock_timestamp() AND t.revoked_at IS NULL AND t.expires_at>clock_timestamp() AND d.stop_requested_at IS NULL AND d.state IN ('sending','accepted')
FROM openmausbot_resource_turn_capabilities c JOIN openmausbot_model_turns t ON t.id=c.model_turn_id AND t.owner_id=c.owner_id
`+openMausBotResourcePersonalTurnJoins+`
JOIN openmausbot_message_deliveries d ON d.owner_id=t.owner_id AND d.bot_id=t.bot_id AND d.conversation_id=t.conversation_id AND d.send_id=t.send_id
WHERE c.id=$1::uuid AND c.owner_id=$2 AND t.bot_id=$3 AND t.conversation_id=$4 AND t.send_id=$5
  AND m.upstream_bot_id=c.runtime_bot_id AND cn.upstream_thread_id=c.runtime_thread_id
  AND c.scope='resource.operation' AND t.scope='chat.completions'
  AND t.runtime_message_id IS NOT NULL AND t.runtime_execution_id IS NOT NULL
FOR UPDATE OF c,t,d`, capabilityID, ownerID, botID, conversationID, sendID).Scan(&valid)
	if err != nil || !valid {
		return domain.NewError(domain.CodeUnauthenticated, "OpenMausBot resource capability is unavailable")
	}
	var ok bool
	err = tx.QueryRow(ctx, `SELECT revoked_at IS NULL AND version=$5 AND $6=ANY(permissions) FROM openmausbot_resource_grants WHERE owner_id=$1 AND bot_id=$2 AND host_id=$3 AND workspace_id=$4 FOR UPDATE`, ownerID, botID, hostID, workspaceID, grantVersion, string(action)).Scan(&ok)
	if err != nil || !ok {
		return domain.NewError(domain.CodeForbidden, "OpenMausBot resource grant is unavailable or changed")
	}
	return nil
}

type resourceOperationScanner interface{ Scan(...any) error }

func scanOpenMausBotResourceOperationRecord(row resourceOperationScanner) (app.OpenMausBotResourceOperationRecord, error) {
	var v app.OpenMausBotResourceOperationRecord
	var action, status string
	var cancellationClaimOwner *string
	var cancellationAttempts int32
	var resultDigest []byte
	var resultBytes *int32
	err := row.Scan(&v.OperationID, &v.RuntimeOperationID, &v.ExecutionSessionID, &v.Key.OwnerID, &v.Key.CapabilityID, &v.Key.ToolCallID, &v.RuntimeTaskID, &v.BotID, &v.ConversationID, &v.SendID, &v.HostID, &v.WorkspaceID, &v.GrantVersion, &action, &v.Operation, &v.ParameterDigest, &v.ParameterBytes, &v.Fence.RuntimeGeneration, &v.Fence.RuntimeInstanceID, &v.Fence.ControlVersion, &v.Fence.AIAllowed, &v.WorkspaceBindingVersion, &v.InputRevision, &v.WorkspaceCheckpointRevision, &v.ManifestSHA256, &v.WorkspaceCheckpointManifestSHA256, &v.LeaseVersion, &v.LeaseExpiresAt, &status, &resultDigest, &resultBytes, &v.CreatedAt, &v.UpdatedAt, &cancellationClaimOwner, &cancellationAttempts)
	if err != nil {
		return app.OpenMausBotResourceOperationRecord{}, err
	}
	v.Action = app.OpenMausBotResourcePermission(action)
	v.Status = task.OperationStatus(status)
	v.ResultDigest = resultDigest
	if cancellationClaimOwner != nil {
		v.CancellationClaimOwner = *cancellationClaimOwner
	}
	v.CancellationAttempts = int(cancellationAttempts)
	if resultBytes != nil {
		v.ResultBytes = int64(*resultBytes)
	}
	return v, nil
}

func validResourceOperationInput(v app.BeginOpenMausBotResourceOperation, args json.RawMessage) bool {
	return domain.ValidUserID(v.Key.OwnerID) && domain.ValidServiceInstanceID(v.Key.CapabilityID) && validResourceOperationIdentifier(v.Key.ToolCallID, 8, 128) && domain.ValidOperationID(v.NewOperationID) && domain.ValidTaskID(v.NewRuntimeTaskID) && domain.ValidBotProfileID(v.BotID) && domain.ValidConversationID(v.ConversationID) && validOpenMausBotResourceSendID(v.SendID) && domain.ValidHostID(v.HostID) && domain.ValidWorkspaceID(v.WorkspaceID) && v.ExpectedGrantVersion > 0 && v.Action.Valid() && validResourceOperationIdentifier(v.Operation, 1, 128) && len(args) > 0 && v.WorkspaceBindingVersion > 0 && v.LeaseDuration >= 5*time.Second && v.LeaseDuration <= 5*time.Minute && v.Fence.RuntimeGeneration > 0 && domain.ValidHostRuntimeInstanceID(v.Fence.RuntimeInstanceID) && v.Fence.ControlVersion >= 0 && v.Fence.AIAllowed && validOpenMausBotResourceWorkspaceView(v)
}

func validResourceOperationKey(key app.OpenMausBotResourceOperationKey) bool {
	return domain.ValidUserID(key.OwnerID) && domain.ValidServiceInstanceID(key.CapabilityID) && validResourceOperationIdentifier(key.ToolCallID, 8, 128)
}

func canonicalResourceOperationParameters(raw json.RawMessage) (json.RawMessage, []byte, error) {
	if len(raw) == 0 || len(raw) > app.OpenMausBotResourceOperationRecordParametersMaxBytes {
		return nil, nil, errors.New("resource operation parameters are invalid")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, nil, err
	}
	if dec.Decode(&struct{}{}) != io.EOF {
		return nil, nil, errors.New("trailing resource parameter data")
	}
	encoded, err := json.Marshal(value)
	if err != nil || len(encoded) > app.OpenMausBotResourceOperationRecordParametersMaxBytes {
		return nil, nil, errors.New("resource operation parameters are invalid")
	}
	sum := sha256.Sum256(encoded)
	return encoded, sum[:], nil
}
func validOpenMausBotResourceWorkspaceView(v app.BeginOpenMausBotResourceOperation) bool {
	if len(v.ManifestSHA256) == 0 && len(v.WorkspaceCheckpointManifestSHA256) == 0 {
		return v.Action == app.OpenMausBotResourceUI && v.InputRevision == 0 && v.WorkspaceCheckpointRevision == 0
	}
	return v.InputRevision >= 0 && v.WorkspaceCheckpointRevision >= v.InputRevision && len(v.ManifestSHA256) == sha256.Size && len(v.WorkspaceCheckpointManifestSHA256) == sha256.Size
}

func validResourceOperationIdentifier(value string, min, max int) bool {
	if len(value) < min || len(value) > max || strings.TrimSpace(value) != value {
		return false
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("._:-", r) {
			return false
		}
	}
	return true
}
