package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/audit"
	"morde/server/internal/domain/identity"
	"morde/server/internal/domain/task"
	"morde/server/internal/domain/workspace"
	"morde/server/internal/runtimeclient"
	"morde/server/migrations"
)

// The Host is synthetic. Identity, membership, grants, capabilities, the
// operation ledger and audit records all use the same isolated PostgreSQL DB.
type syntheticResourceHost struct {
	ownerID, hostID, workspaceID string
	fence                        app.AgentHostFence
	file                         workspace.File
	content                      []byte
	onRead                       func()
	onHead                       func()
	reads                        int
}

func (h *syntheticResourceHost) ReadTaskFence(_ context.Context, ownerID, hostID string) (app.AgentHostFence, error) {
	if ownerID != h.ownerID || hostID != h.hostID {
		return app.AgentHostFence{}, domain.NewError(domain.CodeForbidden, "unexpected Host")
	}
	return h.fence, nil
}

func (h *syntheticResourceHost) ReadOpenMausBotResourceWorkspaceHead(_ context.Context, ownerID, hostID, workspaceID string) (int64, int64, error) {
	if ownerID != h.ownerID || hostID != h.hostID || workspaceID != h.workspaceID {
		return 0, 0, domain.NewError(domain.CodeForbidden, "unexpected Workspace")
	}
	if h.onHead != nil {
		h.onHead()
	}
	return 1, 7, nil
}

func (h *syntheticResourceHost) ReadOpenMausBotResourceWorkspaceSnapshot(ctx context.Context, ownerID, hostID, workspaceID string) (app.OpenMausBotResourceWorkspaceSnapshot, error) {
	binding, revision, err := h.ReadOpenMausBotResourceWorkspaceHead(ctx, ownerID, hostID, workspaceID)
	digest := sha256.Sum256([]byte("synthetic workspace"))
	return app.OpenMausBotResourceWorkspaceSnapshot{BindingVersion: binding, Revision: revision, ManifestSHA256: digest[:], Files: []workspace.File{h.file}}, err
}

func (h *syntheticResourceHost) ReadOpenMausBotResourceWorkspaceFile(ctx context.Context, ownerID, hostID, workspaceID string, revision int64, path string, limit int64) (workspace.File, []byte, error) {
	_, current, err := h.ReadOpenMausBotResourceWorkspaceHead(ctx, ownerID, hostID, workspaceID)
	if err != nil || revision != current || path != h.file.Path || limit < h.file.SizeBytes {
		return workspace.File{}, nil, domain.NewError(domain.CodeForbidden, "unexpected file")
	}
	h.reads++
	if h.onRead != nil {
		h.onRead()
	}
	return h.file, h.content, nil
}

type resourceSettlementObserver struct {
	*Store
	onSuccess func()
}

func (s resourceSettlementObserver) SettleOpenMausBotResourceOperation(ctx context.Context, key app.OpenMausBotResourceOperationKey,
	lease int64, status task.OperationStatus, metadata json.RawMessage) (app.OpenMausBotResourceOperationRecord, error) {
	value, err := s.Store.SettleOpenMausBotResourceOperation(ctx, key, lease, status, metadata)
	if err == nil && status == task.OperationSucceeded && s.onSuccess != nil {
		s.onSuccess()
	}
	return value, err
}

func TestOpenMausBotResourceExecutionThroughPostgres(t *testing.T) {
	store, pool := newTemporaryStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	owner, botID, conversationID := createOpenMausBotMessageFixture(t, store)
	caps, token, cap := issueResourceTestCapability(t, ctx, store, owner.ID, botID, conversationID)
	hostOwner := createTestUser(t, store, 2, 2000, 4096)
	ws := createTestWorkspace(t, ctx, store, hostOwner.ID, "synthetic resources")
	host := createTestHost(t, ctx, store, hostOwner.ID, app.Capacity{CPUMilli: 100000, MemMiB: 200000}, []string{ws.ID})
	if _, err := pool.Exec(ctx, "UPDATE hosts SET state='running' WHERE id=$1", host.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE workspace_bindings SET state='active' WHERE host_id=$1 AND workspace_id=$2", host.ID, ws.ID); err != nil {
		t.Fatal(err)
	}
	createOpenMausBotResourceHostMember(t, ctx, store, openMausBotResourceAuthorizationFixture{
		hostOwnerID: hostOwner.ID, botOwnerID: owner.ID, hostID: host.ID,
	}, []string{"workspace:file:read"})
	resources, err := app.NewOpenMausBotResourceService(store, store, store, store, caps)
	if err != nil {
		t.Fatal(err)
	}
	const content = "synthetic-private-data"
	digest := sha256.Sum256([]byte(content))
	chunk := workspace.Chunk{SHA256: hex.EncodeToString(digest[:]), SizeBytes: int64(len(content))}
	reader := &syntheticResourceHost{ownerID: owner.ID, hostID: host.ID, workspaceID: ws.ID,
		fence: app.AgentHostFence{RuntimeGeneration: 1, RuntimeInstanceID: "123e4567-e89b-12d3-a456-426614174000", AIAllowed: true},
		file: workspace.File{Kind: workspace.FileKindRegular, Path: "example.md", Mode: 0644,
			SizeBytes: chunk.SizeBytes, SHA256: chunk.SHA256, Chunks: []workspace.Chunk{chunk}}, content: []byte(content)}
	ledger := &resourceSettlementObserver{Store: store}
	exec, err := app.NewOpenMausBotResourceToolExecutionService(resources, reader, reader, ledger)
	if err != nil {
		t.Fatal(err)
	}
	name := "morde__file_read__" + host.ID + "__" + ws.ID
	args := json.RawMessage(`{"path":"example.md"}`)
	deny := func(callID, tool string, payload json.RawMessage, want domain.ErrorCode, reason app.OpenMausBotResourceOperationDenialReason) {
		t.Helper()
		if result, err := exec.Execute(ctx, token, callID, tool, payload); result != "" || domain.CodeOf(err) != want {
			t.Fatalf("%s returned %d bytes, error %v", callID, len(result), err)
		}
		var detail, actual string
		if err := pool.QueryRow(ctx, `SELECT detail::text,detail->>'reason' FROM audit_logs WHERE actor_id=$1 AND action=$2 ORDER BY id DESC LIMIT 1`,
			owner.ID, string(audit.ActionOpenMausBotResourceDenied)).Scan(&detail, &actual); err != nil {
			t.Fatal(err)
		}
		if actual != string(reason) || strings.Contains(detail, content) || strings.Contains(detail, token) || strings.Contains(detail, "example.md") || strings.Contains(detail, ".env") {
			t.Fatalf("incorrect or unsafe denial audit for %s", callID)
		}
	}
	deny("call-default", name, args, domain.CodeForbidden, app.OpenMausBotResourceDenialGrantMissing)
	principal := identity.Principal{UserID: owner.ID, Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	grant, err := resources.Put(ctx, principal, app.PutOpenMausBotResourceGrantCommand{
		BotID: botID, HostID: host.ID, WorkspaceID: ws.ID, Permissions: []app.OpenMausBotResourcePermission{app.OpenMausBotResourceRead}})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := resources.ListToolsForCapability(ctx, token)
	if err != nil || len(tools) != 3 {
		t.Fatalf("expected three read-only tools, got %d, err %v", len(tools), err)
	}
	deny("call-wrong-target", strings.Replace(name, ws.ID, "w7654321", 1), args, domain.CodeForbidden, app.OpenMausBotResourceDenialGrantMissing)
	deny("call-sensitive", name, json.RawMessage(`{"path":".env"}`), domain.CodeForbidden, app.OpenMausBotResourceDenialRequestRejected)
	reader.fence.AIAllowed = false
	deny("call-unavailable", name, args, domain.CodeHostNotReady, app.OpenMausBotResourceDenialTargetUnavailable)
	reader.fence.AIAllowed = true
	if reader.reads != 0 {
		t.Fatal("a denied operation read the file")
	}
	if result, err := exec.Execute(ctx, token, "call-success", name, args); err != nil || result != content {
		t.Fatalf("authorized read returned %d bytes, error %v", len(result), err)
	}
	revokeMembership := func() {
		if _, err := pool.Exec(ctx, "UPDATE host_members SET revoked_at=clock_timestamp() WHERE host_id=$1 AND user_id=$2", host.ID, owner.ID); err != nil {
			t.Fatal(err)
		}
	}
	restoreMembership := func() {
		if _, err := pool.Exec(ctx, "UPDATE host_members SET revoked_at=NULL WHERE host_id=$1 AND user_id=$2", host.ID, owner.ID); err != nil {
			t.Fatal(err)
		}
	}
	reader.onRead = revokeMembership
	deny("call-membership", name, args, domain.CodeForbidden, app.OpenMausBotResourceDenialDelegationDenied)
	restoreMembership()
	// Change membership while validating the final Workspace head, including
	// on an idempotent retry of a previously successful read.
	for _, call := range []string{"call-membership-head", "call-success"} {
		reader.onRead = func() { reader.onHead = revokeMembership }
		deny(call, name, args, domain.CodeForbidden, app.OpenMausBotResourceDenialDelegationDenied)
		reader.onHead = nil
		restoreMembership()
	}
	// A successful ledger entry cannot authorize the release of bytes if
	// membership is revoked immediately after committing that entry.
	reader.onRead = nil
	ledger.onSuccess = revokeMembership
	deny("call-membership-settled", name, args, domain.CodeForbidden, app.OpenMausBotResourceDenialDelegationDenied)
	ledger.onSuccess = nil
	restoreMembership()
	reader.onRead = func() {
		if _, err := resources.Revoke(ctx, principal, app.RevokeOpenMausBotResourceGrantCommand{
			BotID: botID, HostID: host.ID, WorkspaceID: ws.ID, ExpectedVersion: grant.Version}); err != nil {
			t.Fatal(err)
		}
	}
	deny("call-revoked", name, args, domain.CodeForbidden, app.OpenMausBotResourceDenialGrantRejected)
	deny("call-success", name, args, domain.CodeForbidden, app.OpenMausBotResourceDenialGrantRejected)
	if reader.reads != 6 {
		t.Fatalf("unexpected reads after revocation: %d", reader.reads)
	}
	for id, want := range map[string]task.OperationStatus{
		"call-success": task.OperationSucceeded, "call-membership": task.OperationFailed,
		"call-membership-settled": task.OperationSucceeded,
		"call-membership-head":    task.OperationFailed, "call-revoked": task.OperationCancelled,
	} {
		record, err := store.GetOpenMausBotResourceOperation(ctx, app.OpenMausBotResourceOperationKey{OwnerID: owner.ID, CapabilityID: cap.ID, ToolCallID: id})
		if err != nil || record.Status != want || record.ResultAvailable {
			t.Fatalf("%s status=%s, want %s without raw result, error %v", id, record.Status, want, err)
		}
	}
}

type syntheticCancellationHost struct {
	expected app.OpenMausBotResourceOperationRecord
	calls    int
	cancels  int
}

func (h *syntheticCancellationHost) ConnectResourceCancellation(_ context.Context, hostID string, fence app.AgentHostFence) (app.OpenMausBotResourceCancellationSession, error) {
	h.calls++
	if hostID != h.expected.HostID || fence != h.expected.Fence {
		return nil, domain.NewError(domain.CodeForbidden, "unexpected cancellation Host")
	}
	return h, nil
}

func (h *syntheticCancellationHost) GetOperation(_ context.Context, taskID, operationID string, lease int64) (runtimeclient.Operation, error) {
	v := h.expected
	if taskID != v.RuntimeTaskID || operationID != v.RuntimeOperationID || lease != v.LeaseVersion {
		return runtimeclient.Operation{}, domain.NewError(domain.CodeConflict, "unexpected Host operation")
	}
	return runtimeclient.Operation{
		Status: runtimeclient.OperationRunning, TaskID: taskID, OperationID: operationID, LeaseVersion: lease,
		HostID: v.HostID, RuntimeGeneration: v.Fence.RuntimeGeneration, RuntimeInstanceID: v.Fence.RuntimeInstanceID,
		ControlVersion: v.Fence.ControlVersion, WorkspaceID: v.WorkspaceID, BindingVersion: v.WorkspaceBindingVersion,
		Capability: "shell.exec", Action: "run",
	}, nil
}

func (h *syntheticCancellationHost) CancelOperation(ctx context.Context, operationID string) (runtimeclient.Operation, error) {
	h.cancels++
	op, err := h.GetOperation(ctx, h.expected.RuntimeTaskID, operationID, h.expected.LeaseVersion)
	op.Status = runtimeclient.OperationCancelled
	return op, err
}

func (h *syntheticCancellationHost) Close() {}

func TestOpenMausBotResourceCancellationAcrossRuntimeIdentityMigration(t *testing.T) {
	store, pool := newTemporaryStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	owner, botID, conversationID := createOpenMausBotMessageFixture(t, store)
	_, _, capability := issueResourceTestCapability(t, ctx, store, owner.ID, botID, conversationID)
	const hostID, workspaceID = "h1234567", "w1234567"
	// Seed historical ledger entries only. No Host action is enabled or executed.
	if _, err := pool.Exec(ctx, `INSERT INTO openmausbot_resource_grants(owner_id, bot_id, host_id, workspace_id, permissions, version)
VALUES ($1,$2,$3,$4,ARRAY['terminal'],1)`, owner.ID, botID, hostID, workspaceID); err != nil {
		t.Fatal(err)
	}
	seed := func(callID string) app.OpenMausBotResourceOperationRecord {
		t.Helper()
		digest := sha256.Sum256([]byte("synthetic manifest"))
		opID, _ := domain.NewOperationID()
		taskID, _ := domain.NewTaskID()
		input := app.BeginOpenMausBotResourceOperation{
			Key:            app.OpenMausBotResourceOperationKey{OwnerID: owner.ID, CapabilityID: capability.ID, ToolCallID: callID},
			NewOperationID: opID, NewRuntimeTaskID: taskID, BotID: botID, ConversationID: conversationID, SendID: capability.SendID,
			HostID: hostID, WorkspaceID: workspaceID, ExpectedGrantVersion: 1, Action: app.OpenMausBotResourceTerminal,
			Operation: "shell_exec", Parameters: json.RawMessage(`{}`), LeaseDuration: time.Minute,
			Fence:                   app.AgentHostFence{RuntimeGeneration: 1, RuntimeInstanceID: "123e4567-e89b-12d3-a456-426614174000", AIAllowed: true},
			WorkspaceBindingVersion: 1, ManifestSHA256: digest[:], WorkspaceCheckpointManifestSHA256: digest[:],
		}
		record, created, err := store.BeginOpenMausBotResourceOperation(ctx, input)
		if err != nil || !created || record.RuntimeOperationID != opID || !domain.ValidServiceInstanceID(record.OperationID) {
			t.Fatalf("ledger and Host IDs were not retained: %v", err)
		}
		input.NewOperationID, _ = domain.NewOperationID()
		replay, created, err := store.BeginOpenMausBotResourceOperation(ctx, input)
		if err != nil || created || replay.OperationID != record.OperationID || replay.RuntimeOperationID != opID {
			t.Fatalf("idempotent retry changed Host identity: %v", err)
		}
		dispatched, err := store.MarkOpenMausBotResourceOperationDispatched(ctx, record.Key, record.LeaseVersion, record.Fence)
		if err != nil {
			t.Fatal(err)
		}
		return dispatched
	}
	legacy := seed("call-historical")
	sql, err := migrations.FS.ReadFile("00375_openmausbot_resource_runtime_operation.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, down, found := strings.Cut(string(sql), "-- +goose Down")
	if !found {
		t.Fatal("missing rollback")
	}
	if _, err := pool.Exec(ctx, down); err == nil || !strings.Contains(err.Error(), "cannot drop persisted Host operation identities") {
		t.Fatalf("rollback would lose Host identities: %v", err)
	}
	// Rehearse the migration on a disposable copy of a pre-upgrade row.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "UPDATE openmausbot_resource_operations SET runtime_operation_id=NULL"); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, down); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, up); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	current := seed("call-current")
	if _, err := store.RevokeOpenMausBotResourceGrant(ctx, owner.ID, botID, hostID, workspaceID, 1); err != nil {
		t.Fatal(err)
	}
	host := &syntheticCancellationHost{expected: current}
	worker, err := app.NewOpenMausBotResourceCancellationReconciler(store, host, "resource-migration-worker")
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.Reconcile(ctx); err == nil || host.calls != 1 || host.cancels != 1 {
		t.Fatalf("unexpected reconciliation: connections=%d cancels=%d error=%v", host.calls, host.cancels, err)
	}
	after, err := store.GetOpenMausBotResourceOperation(ctx, current.Key)
	if err != nil || after.Status != task.OperationCancelled || after.RuntimeOperationID != current.RuntimeOperationID || after.CancellationClaimOwner != "" {
		t.Fatalf("exact Host cancellation did not settle: %s, %v", after.Status, err)
	}
	historical, err := store.GetOpenMausBotResourceOperation(ctx, legacy.Key)
	if err != nil || historical.RuntimeOperationID != "" || historical.OperationID != legacy.OperationID || historical.Status != task.OperationDispatched ||
		historical.CancellationAttempts != 1 || historical.CancellationClaimOwner != "" || len(historical.ResultDigest) != 0 {
		t.Fatalf("uncertain pre-upgrade operation was lost or settled: %s, %v", historical.Status, err)
	}
}
