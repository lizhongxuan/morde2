package postgres

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

func newOpenMausBotReportFixture(t *testing.T, runtimeInstanceID string, customize ...func(*app.BeginOpenMausBotResourceOperation)) (*Store, app.BeginOpenMausBotResourceOperation) {
	t.Helper()
	hostID, err := domain.NewHostID()
	if err != nil {
		t.Fatal(err)
	}
	return newOpenMausBotReportHostFixture(t, hostID, runtimeInstanceID, customize...)
}

// This creates only synthetic ledger records, with a stable Agent Workspace
// containing an empty reports directory. No Host file is written.
func newOpenMausBotReportHostFixture(t *testing.T, hostID, runtimeInstanceID string, customize ...func(*app.BeginOpenMausBotResourceOperation)) (*Store, app.BeginOpenMausBotResourceOperation) {
	t.Helper()
	return newOpenMausBotReportLedger(t, hostID, runtimeInstanceID, false, customize...)
}

func newOpenMausBotReportLedger(t *testing.T, hostID, runtimeInstanceID string, sharedHost bool, customize ...func(*app.BeginOpenMausBotResourceOperation)) (*Store, app.BeginOpenMausBotResourceOperation) {
	t.Helper()
	ctx := context.Background()
	store, pool := newTemporaryStore(t)
	owner, botID, conversationID := createOpenMausBotMessageFixture(t, store)
	_, _, capability := issueResourceTestCapability(t, ctx, store, owner.ID, botID, conversationID)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(query string, args ...any) { t.Helper(); _, err := pool.Exec(ctx, query, args...); must(err) }
	hostOwnerID := owner.ID
	if sharedHost {
		hostOwnerID = createTestUser(t, store, 2, 2000, 4096).ID
	}
	ws, _, err := store.CreateAgentWorkspace(ctx, newAgentWorkspaceCandidate(t, hostOwnerID))
	must(err)
	must(store.MarkAgentWorkspaceDirectoryInitialized(ctx, hostOwnerID, ws.ID))
	params := testCreateHostParams(t, store, hostOwnerID, app.Capacity{CPUMilli: 100000, MemMiB: 200000}, []string{ws.ID})
	params.Host.ID = hostID
	_, _, err = store.CreateHost(ctx, params)
	must(err)
	exec(`UPDATE hosts SET state='running',control_state='ai',control_version=0,runtime_generation=1,runtime_instance_id=$2 WHERE id=$1`, hostID, runtimeInstanceID)
	exec(`UPDATE workspace_bindings SET state='active',sync_state='healthy',sync_conflicts='{}',desired_revision=0,applied_revision=0
        WHERE host_id=$1 AND workspace_id=$2`, hostID, ws.ID)
	exec(`DELETE FROM workspace_revision_directories WHERE workspace_id=$1`, ws.ID)
	exec(`INSERT INTO workspace_revision_directories(workspace_id,valid_from_revision,directory_path,folded_path,mode,mod_time_ns,metadata_known)
        VALUES ($1,0,'.','.',$2,$3,true),($1,0,'reports','reports',$2,$3,true)`, ws.ID, 0o700, time.Unix(1700000000, 0).UnixNano())
	exec(`INSERT INTO workspace_revision_empty_directories(workspace_id,valid_from_revision,directory_path,folded_path)
        VALUES ($1,0,'reports','reports')`, ws.ID)
	exec(`UPDATE workspace_revisions SET directory_count=1 WHERE workspace_id=$1 AND revision=0`, ws.ID)
	var digest []byte
	must(store.WithTx(ctx, func(tx pgx.Tx) error {
		var err error
		digest, err = conversationRouteWorkspaceManifestDigest(ctx, tx, ws.ID, 0)
		return err
	}))
	exec(`INSERT INTO openmausbot_resource_grants(owner_id,bot_id,host_id,workspace_id,permissions,version)
        VALUES ($1,$2,$3,$4,ARRAY['read','write'],1)`, owner.ID, botID, hostID, ws.ID)
	operationID, err := domain.NewOperationID()
	must(err)
	taskID, err := domain.NewTaskID()
	must(err)
	input := app.BeginOpenMausBotResourceOperation{
		Key:            app.OpenMausBotResourceOperationKey{OwnerID: owner.ID, CapabilityID: capability.ID, ToolCallID: "report-call-0001"},
		NewOperationID: operationID, NewRuntimeTaskID: taskID, BotID: botID, ConversationID: conversationID, SendID: capability.SendID,
		HostID: hostID, WorkspaceID: ws.ID, ExpectedGrantVersion: 1, Action: app.OpenMausBotResourceWrite, Operation: "workspace.file.write",
		Parameters: json.RawMessage(`{"path":"reports/check.md","content":"synthetic report"}`),
		Fence:      app.AgentHostFence{RuntimeGeneration: 1, RuntimeInstanceID: runtimeInstanceID, AIAllowed: true}, WorkspaceBindingVersion: 1,
		ManifestSHA256: digest, WorkspaceCheckpointManifestSHA256: digest, LeaseDuration: 3 * time.Minute,
	}
	for _, configure := range customize {
		configure(&input)
	}
	row, created, err := store.BeginOpenMausBotResourceOperation(ctx, input)
	must(err)
	if !created || row.LeaseVersion != 1 || row.RuntimeTaskID != input.NewRuntimeTaskID {
		t.Fatal("unexpected report operation identity")
	}
	_, err = store.MarkOpenMausBotResourceOperationDispatched(ctx, input.Key, row.LeaseVersion, input.Fence)
	must(err)
	return store, input
}
