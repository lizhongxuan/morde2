package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

// CheckOpenMausBotReportAuthority is a live preflight, not a permit or a
// transition. The caller must also bind the exact report content and path to
// ParameterDigest and revalidate the Host fence at the point of execution.
func (s *Store) CheckOpenMausBotReportAuthority(ctx context.Context, key app.OpenMausBotResourceOperationKey) (app.OpenMausBotResourceOperationRecord, error) {
	var empty app.OpenMausBotResourceOperationRecord
	if s == nil || ctx == nil || !validResourceOperationKey(key) {
		return empty, openMausBotResourceDelegationDenied()
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return empty, fmt.Errorf("begin report authority check: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	initial, err := readLiveReportOperation(ctx, tx, key)
	if err != nil {
		return empty, err
	}
	digest, err := conversationRouteWorkspaceManifestDigest(ctx, tx, initial.WorkspaceID, initial.InputRevision)
	if err != nil || !bytes.Equal(digest, initial.ManifestSHA256) {
		return empty, openMausBotResourceDelegationDenied()
	}
	if err := requireWorkspaceOwnershipTransferNotFrozen(ctx, tx, initial.WorkspaceID); err != nil {
		return empty, err
	}
	if err := requireNoPendingWorkspaceLegacyImport(ctx, tx, initial.WorkspaceID); err != nil {
		return empty, err
	}
	if err := ensureNoWorkspaceSyncReceive(ctx, tx, initial.WorkspaceID, ""); err != nil {
		return empty, err
	}
	// Manifest reads may span multiple pages. Read committed gives this last
	// query a fresh snapshot, including cancellations or revocations observed
	// while hashing. Never hand back a different lease or target.
	current, err := readLiveReportOperation(ctx, tx, key)
	if err != nil {
		return empty, err
	}
	if current.OperationID != initial.OperationID || current.ExecutionSessionID != initial.ExecutionSessionID ||
		current.RuntimeOperationID != initial.RuntimeOperationID || current.RuntimeTaskID != initial.RuntimeTaskID ||
		current.HostID != initial.HostID || current.WorkspaceID != initial.WorkspaceID || current.Fence != initial.Fence ||
		current.BotID != initial.BotID || current.SendID != initial.SendID || current.ConversationID != initial.ConversationID ||
		current.InputRevision != initial.InputRevision || current.WorkspaceBindingVersion != initial.WorkspaceBindingVersion ||
		current.LeaseVersion != initial.LeaseVersion || current.GrantVersion != initial.GrantVersion ||
		current.ParameterBytes != initial.ParameterBytes || !bytes.Equal(current.ParameterDigest, initial.ParameterDigest) ||
		!bytes.Equal(digest, current.ManifestSHA256) {
		return empty, openMausBotResourceDelegationDenied()
	}
	if err := tx.Commit(ctx); err != nil {
		return empty, fmt.Errorf("finish report authority check: %w", err)
	}
	return current, nil
}

// Shared Host permissions and project roles cannot authorize a personal file
// write. The actor must own both objects and have an explicit current grant.
// A previous write checkpoint may not be reused to authorize another report.
func readLiveReportOperation(ctx context.Context, tx pgx.Tx, key app.OpenMausBotResourceOperationKey) (app.OpenMausBotResourceOperationRecord, error) {
	var empty app.OpenMausBotResourceOperationRecord
	row := tx.QueryRow(ctx, `SELECT `+resourceOperationColumns+` FROM (
    SELECT o.* FROM openmausbot_resource_operations o
    JOIN openmausbot_resource_execution_sessions s ON s.id=o.execution_session_id
        AND (s.owner_id,s.capability_id,s.bot_id,s.conversation_id,s.send_id,s.host_id,s.workspace_id,s.runtime_task_id)
          = (o.owner_id,o.capability_id,o.bot_id,o.conversation_id,o.send_id,o.host_id,o.workspace_id,o.runtime_task_id)
        AND (s.host_generation,s.host_instance_id,s.control_version,s.host_ai_allowed,s.grant_version,s.lease_version)
          = (o.host_generation,o.host_instance_id,o.control_version,o.host_ai_allowed,o.grant_version,o.lease_version)
        AND (s.workspace_binding_version,s.input_revision,s.workspace_checkpoint_revision,s.manifest_sha256,s.workspace_checkpoint_manifest_sha256)
          = (o.workspace_binding_version,o.input_revision,o.workspace_checkpoint_revision,o.manifest_sha256,o.workspace_checkpoint_manifest_sha256)
    JOIN openmausbot_resource_grants g ON (g.owner_id,g.bot_id,g.host_id,g.workspace_id)=(o.owner_id,o.bot_id,o.host_id,o.workspace_id)
        AND g.scope_key='' AND g.revoked_at IS NULL AND g.version=o.grant_version AND o.action=ANY(g.permissions)
    JOIN openmausbot_resource_turn_capabilities c ON c.id=o.capability_id AND c.owner_id=o.owner_id
    JOIN openmausbot_model_turns t ON t.id=c.model_turn_id AND (t.owner_id,t.bot_id,t.conversation_id,t.send_id)=(o.owner_id,o.bot_id,o.conversation_id,o.send_id)
    `+openMausBotResourcePersonalTurnJoins+`
    JOIN openmausbot_message_deliveries d ON (d.owner_id,d.bot_id,d.conversation_id,d.send_id)=(t.owner_id,t.bot_id,t.conversation_id,t.send_id)
    JOIN hosts h ON h.id=o.host_id AND h.owner_id=o.owner_id AND h.state='running' AND h.deleted_at IS NULL
        AND h.control_state='ai' AND h.control_version=o.control_version AND h.runtime_generation=o.host_generation AND h.runtime_instance_id=o.host_instance_id
    JOIN workspace_bindings b ON b.host_id=o.host_id AND b.owner_id=o.owner_id AND b.workspace_id=o.workspace_id
        AND b.state='active' AND b.binding_version=o.workspace_binding_version AND b.sync_state='healthy' AND cardinality(b.sync_conflicts)=0
        AND b.desired_revision=o.input_revision AND b.applied_revision=b.desired_revision
    JOIN workspaces w ON w.id=b.workspace_id AND w.owner_id=b.owner_id AND w.state='ready' AND NOT w.is_read_only
        AND w.deleted_at IS NULL AND w.revision=b.applied_revision
    JOIN user_agent_workspaces a ON a.workspace_id=w.id AND a.owner_id=w.owner_id AND a.directory_initialized_at IS NOT NULL
    WHERE o.owner_id=$1 AND o.capability_id=$2::uuid AND o.tool_call_id=$3
        AND o.action='write' AND o.operation='workspace.file.write' AND o.status='dispatched' AND o.host_ai_allowed
        AND o.cancel_requested_at IS NULL AND o.cancellation_claim_owner IS NULL AND o.cancellation_attempts=0
        AND o.input_revision=o.workspace_checkpoint_revision AND o.manifest_sha256=o.workspace_checkpoint_manifest_sha256
        AND s.state='active' AND s.lease_expires_at>clock_timestamp() AND o.lease_expires_at>clock_timestamp()
        AND c.scope='resource.operation' AND t.scope='chat.completions'
        AND c.revoked_at IS NULL AND c.expires_at>clock_timestamp() AND t.revoked_at IS NULL AND t.expires_at>clock_timestamp()
        AND t.runtime_message_id IS NOT NULL AND t.runtime_execution_id IS NOT NULL
        AND m.upstream_bot_id=c.runtime_bot_id AND cn.upstream_thread_id=c.runtime_thread_id
        AND d.stop_requested_at IS NULL AND d.state IN ('sending','accepted')
        AND NOT EXISTS(SELECT 1 FROM workspace_bindings other WHERE other.host_id=h.id AND other.id<>b.id AND other.state<>'detached')
    ) AS live`, key.OwnerID, key.CapabilityID, key.ToolCallID)
	result, err := scanOpenMausBotResourceOperationRecord(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return empty, openMausBotResourceDelegationDenied()
	}
	if err != nil {
		return empty, fmt.Errorf("check active report operation: %w", err)
	}
	if result.Key != key || !domain.ValidOperationID(result.RuntimeOperationID) || !domain.ValidTaskID(result.RuntimeTaskID) ||
		!domain.ValidHostRuntimeInstanceID(result.Fence.RuntimeInstanceID) || len(result.ManifestSHA256) != sha256.Size ||
		len(result.ParameterDigest) != sha256.Size || result.ResultDigest != nil || result.ResultBytes != 0 {
		return empty, openMausBotResourceDelegationDenied()
	}
	return result, nil
}
