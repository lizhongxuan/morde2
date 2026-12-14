package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"morde/server/internal/domain"
	"morde/server/internal/domain/task"
	"morde/server/internal/runtimeclient"
)

type resourceCancellationStoreStub struct {
	operations []OpenMausBotResourceOperationRecord
	settled    []OpenMausBotResourceOperationRecord
	statuses   []task.OperationStatus
	evidence   []json.RawMessage
	released   int
	retryAfter time.Duration
}

func (s *resourceCancellationStoreStub) ClaimOpenMausBotResourceOperationsForCancellation(_ context.Context, workerID string,
	_ time.Duration, _ int) ([]OpenMausBotResourceOperationRecord, error) {
	values := append([]OpenMausBotResourceOperationRecord(nil), s.operations...)
	for index := range values {
		values[index].CancellationClaimOwner = workerID
		values[index].CancellationAttempts++
	}
	return values, nil
}

func (s *resourceCancellationStoreStub) ReleaseOpenMausBotResourceCancellationClaim(_ context.Context,
	_ OpenMausBotResourceOperationKey, _ string, retryAfter time.Duration) error {
	s.released++
	s.retryAfter = retryAfter
	return nil
}

func (s *resourceCancellationStoreStub) SettleRevokedOpenMausBotResourceOperation(_ context.Context,
	key OpenMausBotResourceOperationKey, _ string, _ int64, status task.OperationStatus,
	evidence json.RawMessage) (OpenMausBotResourceOperationRecord, error) {
	for index := range s.operations {
		if s.operations[index].Key == key {
			s.operations[index].Status = status
			s.settled = append(s.settled, s.operations[index])
			s.statuses = append(s.statuses, status)
			s.evidence = append(s.evidence, append(json.RawMessage(nil), evidence...))
			return s.operations[index], nil
		}
	}
	return OpenMausBotResourceOperationRecord{}, domain.NewError(domain.CodeNotFound, "resource operation not found")
}

type resourceCancellationRuntimeStub struct {
	session *resourceCancellationSessionStub
	connect int
	hostID  string
	fence   AgentHostFence
}

func (s *resourceCancellationRuntimeStub) ConnectResourceCancellation(_ context.Context, hostID string,
	fence AgentHostFence) (OpenMausBotResourceCancellationSession, error) {
	s.connect++
	s.hostID, s.fence = hostID, fence
	return s.session, nil
}

type resourceCancellationSessionStub struct {
	getResult    runtimeclient.Operation
	getErr       error
	cancelResult runtimeclient.Operation
	cancelErr    error
	gets         int
	cancels      int
	closed       int
}

func (s *resourceCancellationSessionStub) GetOperation(context.Context, string, string, int64) (runtimeclient.Operation, error) {
	s.gets++
	return s.getResult, s.getErr
}

func (s *resourceCancellationSessionStub) CancelOperation(context.Context, string) (runtimeclient.Operation, error) {
	s.cancels++
	return s.cancelResult, s.cancelErr
}

func (s *resourceCancellationSessionStub) Close() { s.closed++ }

func TestOpenMausBotResourceCancellationReconcilerCancelsPreparedWithoutHost(t *testing.T) {
	store := &resourceCancellationStoreStub{operations: []OpenMausBotResourceOperationRecord{cancellationFixture(task.OperationPrepared, OpenMausBotResourceWrite)}}
	runtime := &resourceCancellationRuntimeStub{session: &resourceCancellationSessionStub{}}
	reconciler, err := NewOpenMausBotResourceCancellationReconciler(store, runtime, "worker-resource-cancel")
	if err != nil {
		t.Fatal(err)
	}
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if runtime.connect != 0 || len(store.settled) != 1 || store.statuses[0] != task.OperationCancelled || store.released != 0 {
		t.Fatalf("prepared cancellation = connect:%d settled:%v released:%d", runtime.connect, store.statuses, store.released)
	}
	var evidence map[string]string
	if err := json.Unmarshal(store.evidence[0], &evidence); err != nil || evidence["runtime_status"] != "not_host_dispatched" {
		t.Fatalf("prepared cancellation evidence = %s err=%v", store.evidence[0], err)
	}
}

func TestOpenMausBotResourceCancellationReconcilerCancelsExactHostOperation(t *testing.T) {
	value := cancellationFixture(task.OperationDispatched, OpenMausBotResourceTerminal)
	running := cancellationRuntimeResult(value, runtimeclient.OperationRunning)
	cancelled := cancellationRuntimeResult(value, runtimeclient.OperationCancelled)
	store := &resourceCancellationStoreStub{operations: []OpenMausBotResourceOperationRecord{value}}
	session := &resourceCancellationSessionStub{getResult: running, cancelResult: cancelled}
	runtime := &resourceCancellationRuntimeStub{session: session}
	reconciler, err := NewOpenMausBotResourceCancellationReconciler(store, runtime, "worker-resource-cancel")
	if err != nil {
		t.Fatal(err)
	}
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if runtime.connect != 1 || runtime.hostID != value.HostID || runtime.fence != value.Fence ||
		session.gets != 1 || session.cancels != 1 || session.closed != 1 ||
		len(store.settled) != 1 || store.statuses[0] != task.OperationCancelled || store.released != 0 {
		t.Fatalf("Host cancellation did not settle the exact operation: runtime=%+v session=%+v store=%+v", runtime, session, store)
	}
	var evidence map[string]any
	if err := json.Unmarshal(store.evidence[0], &evidence); err != nil || evidence["operation_id"] != value.RuntimeOperationID || evidence["runtime_status"] != string(runtimeclient.OperationCancelled) {
		t.Fatalf("cancellation receipt evidence = %s err=%v", store.evidence[0], err)
	}
}

func TestOpenMausBotResourceCancellationReconcilerRetainsUnverifiedOperations(t *testing.T) {
	value := cancellationFixture(task.OperationUnknown, OpenMausBotResourceTerminal)
	wrong := cancellationRuntimeResult(value, runtimeclient.OperationRunning)
	wrong.OperationID = "operation_other_0001"
	store := &resourceCancellationStoreStub{operations: []OpenMausBotResourceOperationRecord{value}}
	session := &resourceCancellationSessionStub{getResult: wrong}
	runtime := &resourceCancellationRuntimeStub{session: session}
	reconciler, err := NewOpenMausBotResourceCancellationReconciler(store, runtime, "worker-resource-cancel")
	if err != nil {
		t.Fatal(err)
	}
	if err := reconciler.Reconcile(context.Background()); err == nil {
		t.Fatal("mismatched Host operation identity was accepted")
	}
	if len(store.settled) != 0 || session.cancels != 0 || store.released != 1 || store.retryAfter <= 0 {
		t.Fatalf("unverified operation was not safely retained: store=%+v session=%+v", store, session)
	}
}

func TestOpenMausBotResourceCancellationReconcilerDoesNotReplayMissingHostOperation(t *testing.T) {
	value := cancellationFixture(task.OperationDispatched, OpenMausBotResourceTerminal)
	store := &resourceCancellationStoreStub{operations: []OpenMausBotResourceOperationRecord{value}}
	session := &resourceCancellationSessionStub{getErr: domain.NewError(domain.CodeNotFound, "operation not found")}
	runtime := &resourceCancellationRuntimeStub{session: session}
	reconciler, err := NewOpenMausBotResourceCancellationReconciler(store, runtime, "worker-resource-cancel")
	if err != nil {
		t.Fatal(err)
	}
	if err := reconciler.Reconcile(context.Background()); err == nil {
		t.Fatal("missing Host journal was treated as cancellation proof")
	}
	if len(store.settled) != 0 || session.cancels != 0 || store.released != 1 {
		t.Fatalf("missing Host operation was not retained: store=%+v session=%+v", store, session)
	}
}

func TestOpenMausBotResourceCancellationReconcilerRetainsNonterminalCancellation(t *testing.T) {
	value := cancellationFixture(task.OperationDispatched, OpenMausBotResourceTerminal)
	running := cancellationRuntimeResult(value, runtimeclient.OperationRunning)
	store := &resourceCancellationStoreStub{operations: []OpenMausBotResourceOperationRecord{value}}
	session := &resourceCancellationSessionStub{getResult: running, cancelResult: running}
	runtime := &resourceCancellationRuntimeStub{session: session}
	reconciler, err := NewOpenMausBotResourceCancellationReconciler(store, runtime, "worker-resource-cancel")
	if err != nil {
		t.Fatal(err)
	}
	if err := reconciler.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.settled) != 0 || session.cancels != 1 || store.released != 1 || store.retryAfter != time.Second {
		t.Fatalf("nonterminal Host cancellation was settled: store=%+v session=%+v", store, session)
	}
}

func cancellationFixture(status task.OperationStatus, action OpenMausBotResourcePermission) OpenMausBotResourceOperationRecord {
	operation := runtimeToolShellExec
	if action == OpenMausBotResourceWrite {
		operation = runtimeToolFileWrite
	}
	return OpenMausBotResourceOperationRecord{
		Key:                OpenMausBotResourceOperationKey{OwnerID: "u1234567", CapabilityID: "123e4567-e89b-12d3-a456-426614174000", ToolCallID: "call-cancel-test-001"},
		ExecutionSessionID: "123e4567-e89b-12d3-a456-426614174001", OperationID: "123e4567-e89b-12d3-a456-426614174002", RuntimeOperationID: "o1234567", RuntimeTaskID: "q1234567",
		BotID: "bot_0123456789abcdef0123456789abcdef", ConversationID: "c1234567", SendID: "morde_" + strings.Repeat("a", 64),
		HostID: "h1234567", WorkspaceID: "w1234567", GrantVersion: 3, Action: action, Operation: operation,
		Fence:                   AgentHostFence{RuntimeGeneration: 4, RuntimeInstanceID: "123e4567-e89b-12d3-a456-426614174001", ControlVersion: 7, AIAllowed: true},
		WorkspaceBindingVersion: 2, LeaseVersion: 5, LeaseExpiresAt: time.Now().Add(time.Minute), Status: status,
	}
}

func cancellationRuntimeResult(value OpenMausBotResourceOperationRecord, status runtimeclient.OperationStatus) runtimeclient.Operation {
	mapping, _ := resourceCancellationMapping(value)
	return runtimeclient.Operation{
		HostID: value.HostID, RuntimeGeneration: value.Fence.RuntimeGeneration, RuntimeInstanceID: value.Fence.RuntimeInstanceID,
		ControlVersion: value.Fence.ControlVersion, TaskID: value.RuntimeTaskID, WorkspaceID: value.WorkspaceID,
		BindingVersion: value.WorkspaceBindingVersion, OperationID: value.RuntimeOperationID, LeaseVersion: value.LeaseVersion,
		Capability: mapping.capability, Action: mapping.action, Status: status,
	}
}

var _ OpenMausBotResourceCancellationStore = (*resourceCancellationStoreStub)(nil)
var _ OpenMausBotResourceCancellationRuntime = (*resourceCancellationRuntimeStub)(nil)
var _ OpenMausBotResourceCancellationSession = (*resourceCancellationSessionStub)(nil)
