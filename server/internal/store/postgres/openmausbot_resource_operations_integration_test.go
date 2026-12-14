package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/audit"
	"morde/server/internal/domain/task"
)

func issueResourceTestCapability(t *testing.T, ctx context.Context, store *Store, ownerID, botID, conversationID string) (
	*app.OpenMausBotResourceCapabilityService, string, app.OpenMausBotResourceCapability) {
	t.Helper()
	const thread = "thread_message_test_0001"
	const clientID = "resource-ledger-message-001"
	sendID := openMausBotMessageSendID(ownerID, botID, conversationID, clientID)
	hash := openMausBotMessageRequestHash(clientID, "resource-ledger-idem-001", "synthetic")
	delivery, _, err := store.ReserveOpenMausBotMessage(ctx, ownerID, botID, conversationID, clientID, "resource-ledger-idem-001", sendID, "synthetic", hash)
	if err != nil {
		t.Fatal(err)
	}
	modelService, err := app.NewOpenMausBotModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	modelToken, err := modelService.Issue(ctx, ownerID, botID, botID, conversationID, thread, sendID)
	if err != nil {
		t.Fatal(err)
	}
	resourceService, err := app.NewOpenMausBotResourceCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	resourceToken, err := resourceService.IssueForSend(ctx, delivery, modelToken, botID, thread)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := modelService.Bind(ctx, modelToken, "resource_message_001", "resource_execution_001"); err != nil {
		t.Fatal(err)
	}
	resource, err := resourceService.Verify(ctx, resourceToken)
	if err != nil {
		t.Fatal(err)
	}
	return resourceService, resourceToken, resource
}

func TestPostgresOpenMausBotResourceOperationLedgerFencesAndNeverReplaysUnknown(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store, pool := newTemporaryStore(t)
	owner, botID, conversationID := createOpenMausBotMessageFixture(t, store)
	resourceService, resourceToken, resource := issueResourceTestCapability(t, ctx, store, owner.ID, botID, conversationID)
	sendID := resource.SendID
	permissions := []string{"read", "write", "terminal"}
	if _, err := pool.Exec(ctx, `INSERT INTO openmausbot_resource_grants(owner_id,bot_id,host_id,workspace_id,permissions,version) VALUES($1,$2,'h1234567','w1234567',$3,1)`, owner.ID, botID, permissions); err != nil {
		t.Fatal(err)
	}
	storeService := app.OpenMausBotResourceOperationStore(store)
	assertOperationAudit := func(operationID string, want []map[string]string, forbidden ...string) {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT actor_id,actor_kind,action,target,detail::text FROM audit_logs WHERE target=$1 ORDER BY id`, operationID)
		if err != nil {
			t.Fatalf("query resource operation audit: %v", err)
		}
		defer rows.Close()
		index := 0
		for rows.Next() {
			var actorID, actorKind, action, target string
			var rawDetail []byte
			if err := rows.Scan(&actorID, &actorKind, &action, &target, &rawDetail); err != nil {
				t.Fatalf("scan resource operation audit: %v", err)
			}
			if index >= len(want) {
				t.Fatalf("unexpected extra resource operation audit event: %s", rawDetail)
			}
			if actorID != owner.ID || actorKind != "client" || action != "openmausbot.resource.operation" || target != operationID {
				t.Fatalf("resource operation audit identity = %s/%s %s target=%s", actorID, actorKind, action, target)
			}
			var detail map[string]any
			if err := json.Unmarshal(rawDetail, &detail); err != nil {
				t.Fatalf("decode resource operation audit detail: %v", err)
			}
			for key, expected := range want[index] {
				if actual, ok := detail[key].(string); !ok || actual != expected {
					t.Fatalf("audit event %d %s = %#v, want %q; detail=%s", index, key, detail[key], expected, rawDetail)
				}
			}
			for _, value := range forbidden {
				if bytes.Contains(rawDetail, []byte(value)) {
					t.Fatalf("sensitive value %q leaked into resource operation audit: %s", value, rawDetail)
				}
			}
			index++
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("iterate resource operation audits: %v", err)
		}
		if index != len(want) {
			t.Fatalf("resource operation audit count = %d, want %d", index, len(want))
		}
	}
	opID, _ := domain.NewOperationID()
	taskID, _ := domain.NewTaskID()
	var instanceID string
	if err := pool.QueryRow(ctx, `SELECT instance_id::text FROM service_identity WHERE singleton=true`).Scan(&instanceID); err != nil {
		t.Fatal(err)
	}
	params := json.RawMessage(`{"path":"src/main.go","mode":"read"}`)
	inputManifest := sha256.Sum256([]byte("input-manifest"))
	checkpointManifest := sha256.Sum256([]byte("checkpoint-0"))
	begin := app.BeginOpenMausBotResourceOperation{Key: app.OpenMausBotResourceOperationKey{OwnerID: owner.ID, CapabilityID: resource.ID, ToolCallID: "call-read-0001"},
		NewOperationID: opID, NewRuntimeTaskID: taskID, BotID: botID, ConversationID: conversationID, SendID: sendID, HostID: "h1234567", WorkspaceID: "w1234567",
		ExpectedGrantVersion: 1, Action: app.OpenMausBotResourceRead, Operation: "workspace.file.read", Parameters: params,
		Fence: app.AgentHostFence{RuntimeGeneration: 1, RuntimeInstanceID: instanceID, ControlVersion: 0, AIAllowed: true}, WorkspaceBindingVersion: 1, InputRevision: 0, WorkspaceCheckpointRevision: 0, ManifestSHA256: inputManifest[:], WorkspaceCheckpointManifestSHA256: checkpointManifest[:], LeaseDuration: time.Minute}
	var wg sync.WaitGroup
	results := make(chan app.OpenMausBotResourceOperationRecord, 2)
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			v, _, e := storeService.BeginOpenMausBotResourceOperation(ctx, begin)
			if e != nil {
				errs <- e
				return
			}
			results <- v
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
	var first app.OpenMausBotResourceOperationRecord
	count := 0
	for v := range results {
		first = v
		count++
	}
	if count != 2 || first.Status != task.OperationPrepared {
		t.Fatalf("idempotent concurrent Begin count=%d status=%s", count, first.Status)
	}
	if len(first.ParameterDigest) != 32 || first.ResultAvailable {
		t.Fatalf("parameter digest missing: %+v", first)
	}
	var persisted bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('openmausbot_resource_operations') IS NOT NULL AND NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='openmausbot_resource_operations' AND column_name IN ('parameters','result'))`).Scan(&persisted); err != nil || !persisted {
		t.Fatalf("ledger raw payload columns exist: %v", err)
	}
	secondCall := begin
	secondCall.Key.ToolCallID = "call-read-0002"
	secondCall.NewOperationID, _ = domain.NewOperationID()
	secondCall.NewRuntimeTaskID, _ = domain.NewTaskID()
	secondCall.Parameters = json.RawMessage(`{"path":"README.md","mode":"read"}`)
	thirdCall := secondCall
	thirdCall.Key.ToolCallID = "call-read-0003"
	thirdCall.NewOperationID, _ = domain.NewOperationID()
	thirdCall.NewRuntimeTaskID, _ = domain.NewTaskID()
	var concurrent sync.WaitGroup
	createdRecords := make(chan app.OpenMausBotResourceOperationRecord, 2)
	createErrors := make(chan error, 2)
	for _, input := range []app.BeginOpenMausBotResourceOperation{secondCall, thirdCall} {
		concurrent.Add(1)
		go func(input app.BeginOpenMausBotResourceOperation) {
			defer concurrent.Done()
			v, created, e := storeService.BeginOpenMausBotResourceOperation(ctx, input)
			if e != nil {
				createErrors <- e
				return
			}
			if !created {
				createErrors <- fmt.Errorf("distinct tool call %s was not created", input.Key.ToolCallID)
				return
			}
			createdRecords <- v
		}(input)
	}
	concurrent.Wait()
	close(createdRecords)
	close(createErrors)
	for e := range createErrors {
		t.Fatal(e)
	}
	for v := range createdRecords {
		if v.RuntimeTaskID != first.RuntimeTaskID || v.ExecutionSessionID != first.ExecutionSessionID {
			t.Fatalf("parallel call did not reuse canonical session: %+v", v)
		}
	}
	changed := begin
	changed.Parameters = json.RawMessage(`{"path":"other.txt"}`)
	if _, _, err := storeService.BeginOpenMausBotResourceOperation(ctx, changed); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("same tool call with different params = %v", err)
	}
	dispatched, err := storeService.MarkOpenMausBotResourceOperationDispatched(ctx, begin.Key, first.LeaseVersion, begin.Fence)
	if err != nil || dispatched.Status != task.OperationDispatched {
		t.Fatalf("dispatch = %+v %v", dispatched, err)
	}
	unknown, err := storeService.SettleOpenMausBotResourceOperation(ctx, begin.Key, dispatched.LeaseVersion, task.OperationUnknown, json.RawMessage(`{"reason":"timeout"}`))
	if err != nil || unknown.Status != task.OperationUnknown || unknown.ResultAvailable {
		t.Fatalf("unknown settlement = %+v %v", unknown, err)
	}
	replay, created, err := storeService.BeginOpenMausBotResourceOperation(ctx, begin)
	if err != nil || created || replay.Status != task.OperationUnknown {
		t.Fatalf("unknown replay = %+v created=%v err=%v", replay, created, err)
	}
	if _, err := storeService.RenewOpenMausBotResourceOperationLease(ctx, begin.Key, unknown.LeaseVersion, 1, begin.Fence, time.Minute); err == nil {
		t.Fatal("unknown operation lease renewed")
	}
	assertOperationAudit(first.OperationID, []map[string]string{
		{"phase": "admitted", "status": "prepared"},
		{"phase": "state_transition", "from_status": "prepared", "status": "dispatched"},
		{"phase": "settled", "from_status": "dispatched", "status": "unknown"},
	}, "src/main.go", "timeout", "parameter_digest", "result_digest")
	writeCall := begin
	writeCall.Key.ToolCallID = "call-write-0001"
	writeCall.NewOperationID, _ = domain.NewOperationID()
	writeCall.NewRuntimeTaskID, _ = domain.NewTaskID() // session must reuse its first canonical task ID
	writeCall.Action = app.OpenMausBotResourceWrite
	writeCall.Operation = "workspace.file.write"
	writeCall.Parameters = json.RawMessage(`{"path":"src/new.txt","content":"ephemeral-only"}`)
	writeOp, created, err := storeService.BeginOpenMausBotResourceOperation(ctx, writeCall)
	if err != nil || !created || writeOp.RuntimeTaskID != first.RuntimeTaskID {
		t.Fatalf("begin write operation = %+v created=%v err=%v", writeOp, created, err)
	}
	writeDispatch, err := storeService.MarkOpenMausBotResourceOperationDispatched(ctx, writeCall.Key, writeOp.LeaseVersion, begin.Fence)
	if err != nil {
		t.Fatal(err)
	}
	writeSettled, err := storeService.SettleOpenMausBotResourceOperation(ctx, writeCall.Key, writeDispatch.LeaseVersion, task.OperationSucceeded, json.RawMessage(`{"bytes_written":12}`))
	if err != nil {
		t.Fatal(err)
	}
	nextManifest := sha256.Sum256([]byte("checkpoint-1"))
	advanced, err := storeService.AdvanceOpenMausBotResourceWorkspaceCheckpoint(ctx, writeCall.Key, begin.HostID, begin.WorkspaceID, writeSettled.LeaseVersion, 1, begin.Fence, 0, 1, nextManifest[:])
	if err != nil || advanced.WorkspaceCheckpointRevision != 1 || !bytes.Equal(advanced.ManifestSHA256, inputManifest[:]) || !bytes.Equal(advanced.WorkspaceCheckpointManifestSHA256, nextManifest[:]) {
		t.Fatalf("advance checkpoint = %+v err=%v", advanced, err)
	}
	assertOperationAudit(writeOp.OperationID, []map[string]string{
		{"phase": "admitted", "status": "prepared"},
		{"phase": "state_transition", "from_status": "prepared", "status": "dispatched"},
		{"phase": "settled", "from_status": "dispatched", "status": "succeeded"},
		{"phase": "workspace_checkpoint", "from_status": "succeeded", "status": "succeeded"},
	}, "src/new.txt", "ephemeral-only", "bytes_written", "checkpoint-1", "manifest_sha256", "result_digest", "parameter_digest")
	if _, err := storeService.AdvanceOpenMausBotResourceWorkspaceCheckpoint(ctx, writeCall.Key, begin.HostID, begin.WorkspaceID, writeSettled.LeaseVersion, 1, begin.Fence, 0, 1, nextManifest[:]); err == nil {
		t.Fatal("stale checkpoint advance succeeded")
	}
	writeRetry := writeCall
	writeRetry.NewOperationID, _ = domain.NewOperationID()
	writeRetry.NewRuntimeTaskID, _ = domain.NewTaskID()
	writeRetry.WorkspaceCheckpointRevision = 1
	writeRetry.WorkspaceCheckpointManifestSHA256 = nextManifest[:]
	replayedWrite, created, err := storeService.BeginOpenMausBotResourceOperation(ctx, writeRetry)
	if err != nil || created || replayedWrite.Status != task.OperationSucceeded || replayedWrite.WorkspaceCheckpointRevision != 1 {
		t.Fatalf("successful write idempotency after checkpoint advance = %+v created=%v err=%v", replayedWrite, created, err)
	}
	readAfterWrite := begin
	readAfterWrite.Key.ToolCallID = "call-read-0004"
	readAfterWrite.NewOperationID, _ = domain.NewOperationID()
	readAfterWrite.NewRuntimeTaskID, _ = domain.NewTaskID()
	readAfterWrite.WorkspaceCheckpointRevision = 1
	readAfterWrite.WorkspaceCheckpointManifestSHA256 = nextManifest[:]
	readAfter, created, err := storeService.BeginOpenMausBotResourceOperation(ctx, readAfterWrite)
	if err != nil || !created || readAfter.WorkspaceCheckpointRevision != 1 || !bytes.Equal(readAfter.ManifestSHA256, inputManifest[:]) {
		t.Fatalf("begin after checkpoint advance = %+v created=%v err=%v", readAfter, created, err)
	}
	readDispatch, err := storeService.MarkOpenMausBotResourceOperationDispatched(ctx, readAfterWrite.Key, readAfter.LeaseVersion, begin.Fence)
	if err != nil {
		t.Fatal(err)
	}
	hostOperation := begin
	hostOperation.Key.ToolCallID = "call-terminal-pending-001"
	hostOperation.NewOperationID, _ = domain.NewOperationID()
	hostOperation.NewRuntimeTaskID, _ = domain.NewTaskID()
	hostOperation.Action = app.OpenMausBotResourceTerminal
	hostOperation.Operation = "shell_exec"
	hostOperation.Parameters = json.RawMessage(`{"command":"printf synthetic"}`)
	if _, created, err := storeService.BeginOpenMausBotResourceOperation(ctx, hostOperation); created || domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("stale Host operation after checkpoint advance: created=%v err=%v", created, err)
	}
	hostOperation.WorkspaceCheckpointRevision = advanced.WorkspaceCheckpointRevision
	hostOperation.WorkspaceCheckpointManifestSHA256 = advanced.WorkspaceCheckpointManifestSHA256
	hostPrepared, created, err := storeService.BeginOpenMausBotResourceOperation(ctx, hostOperation)
	if err != nil || !created {
		t.Fatalf("begin pending Host operation = %+v created=%v err=%v", hostPrepared, created, err)
	}
	hostDispatched, err := storeService.MarkOpenMausBotResourceOperationDispatched(ctx, hostOperation.Key, hostPrepared.LeaseVersion, begin.Fence)
	if err != nil || hostDispatched.Status != task.OperationDispatched {
		t.Fatalf("dispatch pending Host operation = %+v err=%v", hostDispatched, err)
	}
	revoked, err := store.RevokeOpenMausBotResourceGrant(ctx, owner.ID, botID, "h1234567", "w1234567", 1)
	if err != nil || revoked.Version != 2 || revoked.RevokedAt == nil {
		t.Fatalf("revoke resource grant = %+v, %v", revoked, err)
	}
	resourceAuthorization, err := app.NewOpenMausBotResourceService(store, store, store, store, resourceService)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resourceAuthorization.AuthorizeOperation(ctx, resourceToken, app.OpenMausBotResourceOperation{
		HostID: "h1234567", WorkspaceID: "w1234567", Action: app.OpenMausBotResourceRead,
	}); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("operation after grant revocation = %v, want forbidden", err)
	}
	var deniedActor, deniedActorKind, deniedAction, deniedReason, deniedDetail string
	if err := pool.QueryRow(ctx, `SELECT actor_id,actor_kind,action,detail->>'reason',detail::text FROM audit_logs WHERE action=$1 AND target=$2 ORDER BY id DESC LIMIT 1`,
		string(audit.ActionOpenMausBotResourceDenied), "w1234567").Scan(&deniedActor, &deniedActorKind, &deniedAction, &deniedReason, &deniedDetail); err != nil {
		t.Fatalf("read revoked resource denial audit: %v", err)
	}
	if deniedActor != owner.ID || deniedActorKind != "client" || deniedAction != string(audit.ActionOpenMausBotResourceDenied) || deniedReason != string(app.OpenMausBotResourceDenialGrantRejected) ||
		bytes.Contains([]byte(deniedDetail), []byte("src/")) || bytes.Contains([]byte(deniedDetail), []byte("ephemeral-only")) {
		t.Fatalf("revoked resource denial audit is invalid or contains tool data: actor=%s kind=%s action=%s reason=%s detail=%s", deniedActor, deniedActorKind, deniedAction, deniedReason, deniedDetail)
	}
	var sessionState string
	var sessionLease int64
	if err := pool.QueryRow(ctx, `SELECT state,lease_version FROM openmausbot_resource_execution_sessions WHERE id=$1::uuid`, readDispatch.ExecutionSessionID).Scan(&sessionState, &sessionLease); err != nil {
		t.Fatal(err)
	}
	if sessionState != "revoked" || sessionLease <= readDispatch.LeaseVersion {
		t.Fatalf("resource execution session after revoke = state:%s lease:%d; want revoked with a newer lease", sessionState, sessionLease)
	}
	readAfterRevoke, err := storeService.GetOpenMausBotResourceOperation(ctx, readAfterWrite.Key)
	if err != nil || readAfterRevoke.Status != task.OperationCancelled {
		t.Fatalf("revoked immutable Workspace read = %+v err=%v", readAfterRevoke, err)
	}
	assertOperationAudit(readAfter.OperationID, []map[string]string{
		{"phase": "admitted", "status": "prepared"},
		{"phase": "state_transition", "from_status": "prepared", "status": "dispatched"},
		{"phase": "settled", "from_status": "dispatched", "status": "cancelled"},
	}, "src/main.go", "file_read")
	claims, err := store.ClaimOpenMausBotResourceOperationsForCancellation(ctx, "worker-resource-cancel", 30*time.Second, 8)
	if err != nil || len(claims) != 1 || claims[0].OperationID != hostDispatched.OperationID ||
		claims[0].CancellationClaimOwner != "worker-resource-cancel" || claims[0].CancellationAttempts != 1 {
		t.Fatalf("claim revoked Host operation = %+v err=%v", claims, err)
	}
	other, err := store.ClaimOpenMausBotResourceOperationsForCancellation(ctx, "worker-other", 30*time.Second, 8)
	if err != nil || len(other) != 0 {
		t.Fatalf("active cancellation claim was taken again: count=%d err=%v", len(other), err)
	}
	if err := store.ReleaseOpenMausBotResourceCancellationClaim(ctx, hostOperation.Key, "worker-other", time.Second); err == nil {
		t.Fatal("different worker released a cancellation claim")
	}
	cancellationProof := json.RawMessage(`{"runtime_status":"cancelled","operation_id":"` + hostDispatched.OperationID + `"}`)
	if _, err := store.SettleRevokedOpenMausBotResourceOperation(ctx, hostOperation.Key, "worker-other",
		claims[0].LeaseVersion, task.OperationCancelled, cancellationProof); err == nil {
		t.Fatal("a different worker settled an active cancellation claim")
	}
	settled, err := store.SettleRevokedOpenMausBotResourceOperation(ctx, hostOperation.Key, "worker-resource-cancel",
		claims[0].LeaseVersion, task.OperationCancelled, cancellationProof)
	if err != nil || settled.Status != task.OperationCancelled || settled.CancellationClaimOwner != "" {
		t.Fatalf("settle revoked Host operation = %+v err=%v", settled, err)
	}
	assertOperationAudit(hostDispatched.OperationID, []map[string]string{
		{"phase": "admitted", "status": "prepared"},
		{"phase": "state_transition", "from_status": "prepared", "status": "dispatched"},
		{"phase": "cancellation_requested", "from_status": "dispatched", "status": "dispatched"},
		{"phase": "reconciled", "from_status": "dispatched", "status": "cancelled"},
	}, "printf synthetic")
	if _, err := storeService.SettleOpenMausBotResourceOperation(ctx, readAfterWrite.Key, readDispatch.LeaseVersion,
		task.OperationSucceeded, json.RawMessage(`{"kind":"file_read","bytes":12}`)); err == nil {
		t.Fatal("resource read result was admitted after its grant version changed")
	}
	afterRevoke := readAfterWrite
	afterRevoke.Key.ToolCallID = "call-read-after-revoke"
	afterRevoke.NewOperationID, _ = domain.NewOperationID()
	afterRevoke.NewRuntimeTaskID, _ = domain.NewTaskID()
	if _, _, err := storeService.BeginOpenMausBotResourceOperation(ctx, afterRevoke); err == nil {
		t.Fatal("resource operation was admitted after its grant was revoked")
	}
}

func TestPostgresOpenMausBotResourceOperationRejectsGrantRevisionCapabilityAndFenceChanges(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store, pool := newTemporaryStore(t)
	owner, botID, conversationID := createOpenMausBotMessageFixture(t, store)
	const thread = "thread_message_test_0001"
	const clientID = "resource-fence-message-001"
	sendID := openMausBotMessageSendID(owner.ID, botID, conversationID, clientID)
	delivery, _, err := store.ReserveOpenMausBotMessage(ctx, owner.ID, botID, conversationID, clientID, "resource-fence-idem-001", sendID, "synthetic", openMausBotMessageRequestHash(clientID, "resource-fence-idem-001", "synthetic"))
	if err != nil {
		t.Fatal(err)
	}
	modelService, _ := app.NewOpenMausBotModelCapabilityService(store)
	modelToken, err := modelService.Issue(ctx, owner.ID, botID, botID, conversationID, thread, sendID)
	if err != nil {
		t.Fatal(err)
	}
	resourceService, _ := app.NewOpenMausBotResourceCapabilityService(store)
	resourceToken, err := resourceService.IssueForSend(ctx, delivery, modelToken, botID, thread)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := modelService.Bind(ctx, modelToken, "resource_message_002", "resource_execution_002"); err != nil {
		t.Fatal(err)
	}
	resource, err := resourceService.Verify(ctx, resourceToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO openmausbot_resource_grants(owner_id,bot_id,host_id,workspace_id,permissions,version) VALUES($1,$2,'h1234567','w1234567',ARRAY['read'],1)`, owner.ID, botID); err != nil {
		t.Fatal(err)
	}
	opID, _ := domain.NewOperationID()
	taskID, _ := domain.NewTaskID()
	var instanceID string
	if err := pool.QueryRow(ctx, `SELECT instance_id::text FROM service_identity WHERE singleton=true`).Scan(&instanceID); err != nil {
		t.Fatal(err)
	}
	key := app.OpenMausBotResourceOperationKey{OwnerID: owner.ID, CapabilityID: resource.ID, ToolCallID: "call-fence-0001"}
	fence := app.AgentHostFence{RuntimeGeneration: 1, RuntimeInstanceID: instanceID, AIAllowed: true}
	inputManifest := sha256.Sum256([]byte("input-manifest"))
	checkpointManifest := sha256.Sum256([]byte("checkpoint-0"))
	input := app.BeginOpenMausBotResourceOperation{Key: key, NewOperationID: opID, NewRuntimeTaskID: taskID, BotID: botID, ConversationID: conversationID, SendID: sendID, HostID: "h1234567", WorkspaceID: "w1234567", ExpectedGrantVersion: 1, Action: app.OpenMausBotResourceRead, Operation: "workspace.file.read", Parameters: json.RawMessage(`{"path":"a"}`), Fence: fence, WorkspaceBindingVersion: 1, InputRevision: 0, WorkspaceCheckpointRevision: 0, ManifestSHA256: inputManifest[:], WorkspaceCheckpointManifestSHA256: checkpointManifest[:], LeaseDuration: time.Minute}
	service := app.OpenMausBotResourceOperationStore(store)
	prepared, _, err := service.BeginOpenMausBotResourceOperation(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.MarkOpenMausBotResourceOperationDispatched(ctx, key, prepared.LeaseVersion, app.AgentHostFence{RuntimeGeneration: 2, RuntimeInstanceID: instanceID, AIAllowed: true}); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("changed Host fence = %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE openmausbot_conversation_mappings SET upstream_thread_id='thread_replaced_0001'
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3`, owner.ID, botID, conversationID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.MarkOpenMausBotResourceOperationDispatched(ctx, key, prepared.LeaseVersion, fence); domain.CodeOf(err) != domain.CodeUnauthenticated {
		t.Fatalf("dispatch after conversation remap = %v, want unauthenticated", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE openmausbot_conversation_mappings SET upstream_thread_id=$4
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3`, owner.ID, botID, conversationID, thread); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE openmausbot_resource_grants SET version=2,permissions=ARRAY['read','write'],updated_at=clock_timestamp() WHERE owner_id=$1 AND bot_id=$2 AND host_id='h1234567' AND workspace_id='w1234567'`, owner.ID, botID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RenewOpenMausBotResourceOperationLease(ctx, key, prepared.LeaseVersion, 1, fence, time.Minute); err == nil {
		t.Fatal("renewal survived grant version change")
	}
	if _, err := service.MarkOpenMausBotResourceOperationDispatched(ctx, key, prepared.LeaseVersion, fence); err == nil {
		t.Fatal("dispatch survived grant version change")
	}
	if _, err := pool.Exec(ctx, `UPDATE openmausbot_resource_turn_capabilities SET created_at=clock_timestamp()-interval '1 day',expires_at=clock_timestamp()-interval '1 second' WHERE id=$1::uuid`, resource.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RenewOpenMausBotResourceOperationLease(ctx, key, prepared.LeaseVersion, 2, fence, time.Minute); err == nil {
		t.Fatal("renewal survived capability expiry")
	}
	if _, err := pool.Exec(ctx, `UPDATE openmausbot_resource_turn_capabilities SET expires_at=clock_timestamp()+interval '5 minutes' WHERE id=$1::uuid`, resource.ID); err != nil {
		t.Fatal(err)
	}
	if err := resourceService.RevokeSend(ctx, owner.ID, botID, conversationID, sendID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.RenewOpenMausBotResourceOperationLease(ctx, key, prepared.LeaseVersion, 2, fence, time.Minute); err == nil {
		t.Fatal("renewal survived capability revocation")
	}
}
