package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"morde/server/internal/domain"
	"morde/server/internal/domain/task"
	"morde/server/internal/runtimeclient"
)

const (
	openMausBotResourceCancellationLease = 30 * time.Second
	openMausBotResourceCancellationBatch = 8
)

type OpenMausBotResourceCancellationSession interface {
	GetOperation(context.Context, string, string, int64) (runtimeclient.Operation, error)
	CancelOperation(context.Context, string) (runtimeclient.Operation, error)
	Close()
}

type OpenMausBotResourceCancellationRuntime interface {
	ConnectResourceCancellation(context.Context, string, AgentHostFence) (OpenMausBotResourceCancellationSession, error)
}

type OpenMausBotResourceCancellationReconciler struct {
	store    OpenMausBotResourceCancellationStore
	runtime  OpenMausBotResourceCancellationRuntime
	workerID string
}

func NewOpenMausBotResourceCancellationReconciler(store OpenMausBotResourceCancellationStore,
	runtime OpenMausBotResourceCancellationRuntime, workerID string) (*OpenMausBotResourceCancellationReconciler, error) {
	if store == nil || runtime == nil || !validOpenMausBotCancellationWorkerID(workerID) {
		return nil, domain.NewError(domain.CodeInvalidArgument, "OpenMausBot resource cancellation dependencies are invalid")
	}
	return &OpenMausBotResourceCancellationReconciler{store: store, runtime: runtime, workerID: workerID}, nil
}

// Reconcile claims a bounded batch of revoked resource operations. Cancellation
// is at-least-once by operation ID; nonterminal or unverifiable Host responses
// release the claim with backoff and remain durable for a later worker pass.
func (r *OpenMausBotResourceCancellationReconciler) Reconcile(ctx context.Context) error {
	if r == nil || r.store == nil || r.runtime == nil || ctx == nil {
		return domain.NewError(domain.CodeInvalidArgument, "OpenMausBot resource cancellation context is invalid")
	}
	operations, err := r.store.ClaimOpenMausBotResourceOperationsForCancellation(ctx, r.workerID, openMausBotResourceCancellationLease, openMausBotResourceCancellationBatch)
	if err != nil {
		return err
	}
	var failures []error
	for index, operation := range operations {
		if err := ctx.Err(); err != nil {
			for _, pending := range operations[index:] {
				if releaseErr := r.releaseClaim(ctx, pending, time.Second); releaseErr != nil {
					failures = append(failures, releaseErr)
				}
			}
			return errors.Join(append(failures, err)...)
		}
		settled, reconcileErr := r.reconcileOne(ctx, operation)
		if reconcileErr == nil && settled {
			continue
		}
		retryAfter := resourceCancellationRetryDelay(operation.CancellationAttempts)
		if reconcileErr == nil {
			retryAfter = time.Second
		}
		releaseErr := r.releaseClaim(ctx, operation, retryAfter)
		if reconcileErr != nil {
			failures = append(failures, fmt.Errorf("reconcile revoked resource operation: %w", reconcileErr))
		}
		if releaseErr != nil {
			failures = append(failures, releaseErr)
		}
	}
	return errors.Join(failures...)
}

func (r *OpenMausBotResourceCancellationReconciler) releaseClaim(ctx context.Context, operation OpenMausBotResourceOperationRecord, retryAfter time.Duration) error {
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := r.store.ReleaseOpenMausBotResourceCancellationClaim(releaseCtx, operation.Key, r.workerID, retryAfter); err != nil && domain.CodeOf(err) != domain.CodeConflict {
		return fmt.Errorf("release resource cancellation claim: %w", err)
	}
	return nil
}

func (r *OpenMausBotResourceCancellationReconciler) reconcileOne(ctx context.Context, value OpenMausBotResourceOperationRecord) (bool, error) {
	if !validOpenMausBotCancellationOperation(value, r.workerID) {
		return false, domain.NewError(domain.CodeConflict, "stored OpenMausBot resource cancellation claim is invalid")
	}
	if value.Status == task.OperationPrepared || value.Action == OpenMausBotResourceRead {
		metadata, err := json.Marshal(struct {
			RuntimeStatus string `json:"runtime_status"`
			OperationID   string `json:"operation_id"`
		}{RuntimeStatus: "not_host_dispatched", OperationID: value.OperationID})
		if err != nil {
			return false, domain.NewError(domain.CodeInternal, "resource cancellation evidence could not be encoded")
		}
		_, err = r.store.SettleRevokedOpenMausBotResourceOperation(ctx, value.Key, r.workerID, value.LeaseVersion, task.OperationCancelled, metadata)
		return err == nil, err
	}
	// A historical dispatch without its Host ID cannot be reconciled by
	// passing the ledger UUID or by inventing a new ID.
	if !domain.ValidOperationID(value.RuntimeOperationID) {
		return false, domain.NewError(domain.CodeConflict, "stored Host resource operation identity is unavailable")
	}
	mapping, ok := resourceCancellationMapping(value)
	if !ok {
		return false, domain.NewError(domain.CodeConflict, "stored Host resource operation has no supported runtime contract")
	}
	session, err := r.runtime.ConnectResourceCancellation(ctx, value.HostID, value.Fence)
	if err != nil {
		return false, err
	}
	defer session.Close()
	current, err := session.GetOperation(ctx, value.RuntimeTaskID, value.RuntimeOperationID, value.LeaseVersion)
	if err != nil {
		// A missing Host journal is not proof that the operation never ran.
		return false, err
	}
	if !resourceCancellationRuntimeResultMatches(current, value, mapping) {
		return false, domain.NewError(domain.CodeUpstreamError, "Host returned a different resource operation during cancellation")
	}
	terminal, status, evidence, err := resourceCancellationTerminal(current, value)
	if err != nil || terminal {
		if err != nil {
			return false, err
		}
		_, err = r.store.SettleRevokedOpenMausBotResourceOperation(ctx, value.Key, r.workerID, value.LeaseVersion, status, evidence)
		return err == nil, err
	}
	current, err = session.CancelOperation(ctx, value.RuntimeOperationID)
	if err != nil {
		// In particular, a not-found response does not settle an uncertain write.
		return false, err
	}
	if !resourceCancellationRuntimeResultMatches(current, value, mapping) {
		return false, domain.NewError(domain.CodeUpstreamError, "Host returned a different resource operation after cancellation")
	}
	terminal, status, evidence, err = resourceCancellationTerminal(current, value)
	if err != nil || !terminal {
		return false, err
	}
	_, err = r.store.SettleRevokedOpenMausBotResourceOperation(ctx, value.Key, r.workerID, value.LeaseVersion, status, evidence)
	return err == nil, err
}

func resourceCancellationMapping(value OpenMausBotResourceOperationRecord) (runtimeToolMapping, bool) {
	permission, allowed := openMausBotPermissionForTool(value.Operation)
	if !allowed || permission != value.Action {
		return runtimeToolMapping{}, false
	}
	for _, mapping := range runtimeToolMappings {
		if mapping.name == value.Operation && !mapping.internal {
			return mapping, true
		}
	}
	return runtimeToolMapping{}, false
}

func resourceCancellationRuntimeResultMatches(result runtimeclient.Operation, value OpenMausBotResourceOperationRecord, mapping runtimeToolMapping) bool {
	return result.HostID == value.HostID && result.RuntimeGeneration == value.Fence.RuntimeGeneration &&
		result.RuntimeInstanceID == value.Fence.RuntimeInstanceID && result.ControlVersion == value.Fence.ControlVersion &&
		result.TaskID == value.RuntimeTaskID && result.OperationID == value.RuntimeOperationID && result.LeaseVersion == value.LeaseVersion &&
		result.Capability == mapping.capability && result.Action == mapping.action &&
		result.WorkspaceID == value.WorkspaceID && result.BindingVersion == value.WorkspaceBindingVersion
}

func resourceCancellationTerminal(value runtimeclient.Operation, operation OpenMausBotResourceOperationRecord) (bool, task.OperationStatus, json.RawMessage, error) {
	status := task.OperationStatus("")
	switch value.Status {
	case runtimeclient.OperationSucceeded:
		status = task.OperationSucceeded
	case runtimeclient.OperationFailed:
		status = task.OperationFailed
	case runtimeclient.OperationCancelled:
		status = task.OperationCancelled
	case runtimeclient.OperationAccepted, runtimeclient.OperationRunning, runtimeclient.OperationCancelling, runtimeclient.OperationUnknown:
		return false, "", nil, nil
	default:
		return false, "", nil, domain.NewError(domain.CodeUpstreamError, "Host returned an invalid resource operation status")
	}
	evidence, err := json.Marshal(struct {
		RuntimeStatus     string `json:"runtime_status"`
		OperationID       string `json:"operation_id"`
		RuntimeGeneration int64  `json:"runtime_generation"`
		RuntimeInstanceID string `json:"runtime_instance_id"`
		ControlVersion    int64  `json:"control_version"`
		LeaseVersion      int64  `json:"lease_version"`
		HostID            string `json:"host_id"`
		RuntimeTaskID     string `json:"runtime_task_id"`
	}{string(value.Status), value.OperationID, value.RuntimeGeneration, value.RuntimeInstanceID,
		value.ControlVersion, value.LeaseVersion, value.HostID, value.TaskID})
	if err != nil {
		return false, "", nil, domain.NewError(domain.CodeInternal, "resource cancellation evidence could not be encoded")
	}
	return true, status, evidence, nil
}

func validOpenMausBotCancellationOperation(value OpenMausBotResourceOperationRecord, workerID string) bool {
	return validOpenMausBotCancellationWorkerID(workerID) && value.CancellationClaimOwner == workerID && value.CancellationAttempts > 0 &&
		validOpenMausBotResourceToolCallID(value.Key.ToolCallID) && domain.ValidUserID(value.Key.OwnerID) &&
		domain.ValidServiceInstanceID(value.Key.CapabilityID) && domain.ValidServiceInstanceID(value.OperationID) &&
		domain.ValidTaskID(value.RuntimeTaskID) && domain.ValidBotProfileID(value.BotID) && domain.ValidConversationID(value.ConversationID) &&
		validOpenMausBotMessageSendID(value.SendID) && domain.ValidHostID(value.HostID) && domain.ValidWorkspaceID(value.WorkspaceID) &&
		value.GrantVersion > 0 && value.Action.Valid() && value.LeaseVersion > 0 && value.Fence.RuntimeGeneration > 0 &&
		domain.ValidHostRuntimeInstanceID(value.Fence.RuntimeInstanceID) && value.Fence.ControlVersion >= 0 && value.Fence.AIAllowed &&
		value.WorkspaceBindingVersion > 0 && (value.Status == task.OperationPrepared || value.Status == task.OperationDispatched || value.Status == task.OperationUnknown)
}

func validOpenMausBotCancellationWorkerID(value string) bool {
	return len(value) > 0 && len(value) <= 128 && strings.TrimSpace(value) == value
}

func resourceCancellationRetryDelay(attempts int) time.Duration {
	if attempts < 1 {
		return time.Second
	}
	delay := time.Second
	for i := 1; i < attempts && delay < time.Minute; i++ {
		delay *= 2
	}
	if delay > time.Minute {
		return time.Minute
	}
	return delay
}

type runtimeControlResourceCancellationRuntime struct {
	control *RuntimeControl
}

func NewRuntimeControlResourceCancellationRuntime(control *RuntimeControl) (OpenMausBotResourceCancellationRuntime, error) {
	if control == nil {
		return nil, domain.NewError(domain.CodeInvalidArgument, "runtime control is required for resource cancellation")
	}
	return runtimeControlResourceCancellationRuntime{control: control}, nil
}

func (r runtimeControlResourceCancellationRuntime) ConnectResourceCancellation(ctx context.Context, hostID string,
	fence AgentHostFence) (OpenMausBotResourceCancellationSession, error) {
	session, err := r.control.Connect(ctx, hostID, &fence)
	if err != nil {
		return nil, err
	}
	if session.Fence.HostID != hostID || session.Fence.RuntimeGeneration != fence.RuntimeGeneration ||
		session.Fence.RuntimeInstanceID != fence.RuntimeInstanceID || session.Fence.ControlVersion != fence.ControlVersion || !fence.AIAllowed {
		session.Close()
		return nil, domain.NewError(domain.CodeInvalidState, "Host resource cancellation fence changed")
	}
	return session, nil
}
