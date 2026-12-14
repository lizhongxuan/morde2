package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"morde-runtime/contract"
	"morde-runtime/runtimecore"

	"morde/server/internal/domain"
	"morde/server/internal/domain/task"
)

// OpenMausBotReportStore re-reads the live operation, grant, actor, target,
// session and input revision together. Stale snapshots cannot grant access.
type OpenMausBotReportStore interface {
	CheckOpenMausBotReportAuthority(context.Context, OpenMausBotResourceOperationKey) (OpenMausBotResourceOperationRecord, error)
}

// OpenMausBotReportApproval comes from the supervisor's one-time decision,
// never from a tool argument. The personal scope does not accept project IDs.
type OpenMausBotReportApproval struct {
	Key            OpenMausBotResourceOperationKey
	Permit         runtimecore.BotPermit
	ConversationID string
}

// NewOpenMausBotReportAuthority binds a single approved operation to a
// dedicated Host manager. The closure keeps digests and identifiers only.
func NewOpenMausBotReportAuthority(store OpenMausBotReportStore, approval OpenMausBotReportApproval, request contract.ExecuteRequest) (runtimecore.BotAuthority, error) {
	p := approval.Permit
	digest, err := runtimecore.BotRequestDigest(request)
	if store == nil || err != nil || digest != p.RequestSHA256 || request.Capability != "file.create" || request.Action != "create" ||
		request.OperationID != p.OperationID || request.ProtocolVersion != contract.ProtocolVersion || request.WorkspaceCheckpointRevision != p.InputRevision ||
		!domain.ValidHostRuntimeInstanceID(request.RuntimeInstanceID) || p.ActorID != approval.Key.OwnerID || p.SpaceID != "personal:"+p.ActorID ||
		!domain.ValidConversationID(approval.ConversationID) || p.InputRevision < 0 || len(p.ManifestSHA256) != 64 {
		return nil, runtimecore.ErrFenceRejected
	}
	var args map[string]string
	if json.Unmarshal(request.Arguments, &args) != nil || len(args) != 2 || args["content"] == "" || args["path"] == "" {
		return nil, runtimecore.ErrInvalidRequest
	}
	raw, err := json.Marshal(args)
	if err != nil || len(raw) > OpenMausBotResourceOperationRecordParametersMaxBytes {
		return nil, runtimecore.ErrInvalidRequest
	}
	size, params := int64(len(raw)), sha256.Sum256(raw)
	request.Arguments = nil
	return func(ctx context.Context, actual runtimecore.BotPermit) error {
		if actual != p {
			return runtimecore.ErrFenceRejected
		}
		op, err := store.CheckOpenMausBotReportAuthority(ctx, approval.Key)
		if err != nil || op.Key != approval.Key || op.Status != task.OperationDispatched || op.Operation != "workspace.file.write" || op.Action != OpenMausBotResourceWrite ||
			op.BotID != p.BotID || op.SendID != p.TurnID || op.ConversationID != approval.ConversationID || op.GrantVersion != p.GrantVersion ||
			op.RuntimeOperationID != p.OperationID || op.RuntimeTaskID != request.TaskID ||
			op.HostID != request.HostID || op.WorkspaceID != request.WorkspaceID || op.WorkspaceBindingVersion != request.BindingVersion ||
			!op.Fence.AIAllowed || op.Fence.RuntimeInstanceID != request.RuntimeInstanceID || op.Fence.RuntimeGeneration != request.RuntimeGeneration ||
			op.Fence.ControlVersion != request.ControlVersion || op.LeaseVersion != request.LeaseVersion || op.LeaseExpiresAt.Before(p.ExpiresAt) ||
			op.InputRevision != p.InputRevision || hex.EncodeToString(op.ManifestSHA256) != p.ManifestSHA256 ||
			op.WorkspaceCheckpointRevision != request.WorkspaceCheckpointRevision || !bytes.Equal(op.WorkspaceCheckpointManifestSHA256, op.ManifestSHA256) ||
			op.ParameterBytes != size || !bytes.Equal(op.ParameterDigest, params[:]) {
			return runtimecore.ErrFenceRejected
		}
		return nil
	}, nil
}
