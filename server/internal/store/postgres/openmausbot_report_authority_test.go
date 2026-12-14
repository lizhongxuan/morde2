package postgres

import (
	"bytes"
	"context"
	"reflect"
	"testing"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/project"
	"morde/server/internal/domain/task"
)

func requireReportDenied(t *testing.T, store *Store, key app.OpenMausBotResourceOperationKey) {
	t.Helper()
	got, err := store.CheckOpenMausBotReportAuthority(context.Background(), key)
	if domain.CodeOf(err) != domain.CodeForbidden || !reflect.DeepEqual(got, app.OpenMausBotResourceOperationRecord{}) {
		t.Fatalf("expected denial without ledger data, operation returned=%t, err=%v", got.OperationID != "", err)
	}
}

func TestOpenMausBotReportAuthority(t *testing.T) {
	ctx := context.Background()
	store, input := newOpenMausBotReportFixture(t, "ri_0123456789abcdefghijklmn")
	got, err := store.CheckOpenMausBotReportAuthority(ctx, input.Key)
	if err != nil {
		t.Fatal(err)
	}
	args, digest, err := canonicalResourceOperationParameters(input.Parameters)
	if err != nil || got.Key != input.Key || got.Status != task.OperationDispatched || got.LeaseVersion != 1 ||
		got.RuntimeTaskID != input.NewRuntimeTaskID || got.RuntimeOperationID != input.NewOperationID ||
		got.Action != app.OpenMausBotResourceWrite || got.Operation != input.Operation || got.Fence != input.Fence ||
		got.WorkspaceID != input.WorkspaceID || got.HostID != input.HostID || !bytes.Equal(got.ManifestSHA256, input.ManifestSHA256) ||
		!bytes.Equal(got.ParameterDigest, digest) || got.ParameterBytes != int64(len(args)) {
		t.Fatal("missing report identity, fence, or digest")
	}
	again, err := store.CheckOpenMausBotReportAuthority(ctx, input.Key)
	if err != nil || !reflect.DeepEqual(again, got) {
		t.Fatalf("read-only preflight modified operation: %v", err)
	}
	requireReportDenied(t, store, app.OpenMausBotResourceOperationKey{})
	wrong := input.Key
	wrong.ToolCallID = "report-call-0002"
	requireReportDenied(t, store, wrong)
	wrong = input.Key
	wrong.OwnerID = createTestUser(t, store, 2, 2000, 4096).ID
	requireReportDenied(t, store, wrong)
	if _, err := store.pool.Exec(ctx, "UPDATE openmausbot_resource_operations SET runtime_operation_id=NULL"); err != nil {
		t.Fatal(err)
	}
	requireReportDenied(t, store, input.Key)
}

// Each mutation changes one fact after dispatch. The fixture is a private
// migrated database, so a one-row update is also an assertion on the target.
func TestOpenMausBotReportLiveFences(t *testing.T) {
	ctx := context.Background()
	store, input := newOpenMausBotReportFixture(t, "ri_0123456789abcdefghijklmn")
	const (
		operation = "openmausbot_resource_operations"
		session   = "openmausbot_resource_execution_sessions"
		grant     = "openmausbot_resource_grants"
	)
	tests := []struct{ name, table, change, restore, filter string }{
		{"prepared", operation, "status='prepared'", "status='dispatched'", ""},
		{"cancelled", operation, "status='cancelled'", "status='dispatched'", ""},
		{"uncertain", operation, "status='unknown'", "status='dispatched'", ""},
		{"cancel pending", operation, "cancel_requested_at=clock_timestamp()", "cancel_requested_at=NULL", ""},
		{"cancel worker", operation, "cancellation_attempts=1", "cancellation_attempts=0", ""},
		{"other action", operation, "action='read'", "action='write'", ""},
		{"other operation", operation, "operation='workspace.file.read'", "operation='workspace.file.write'", ""},
		{"expired operation", operation, "lease_expires_at=clock_timestamp()-interval '1 second'", "lease_expires_at=clock_timestamp()+interval '3 minutes'", ""},
		{"expired session", session, "lease_expires_at=clock_timestamp()-interval '1 second'", "lease_expires_at=clock_timestamp()+interval '3 minutes'", ""},
		{"revoked session", session, "state='revoked'", "state='active'", ""},
		{"superseded lease", session, "lease_version=2", "lease_version=1", ""},
		{"other workspace", session, "workspace_id='w0000000'", "workspace_id=(SELECT workspace_id FROM openmausbot_resource_operations)", ""},
		{"grant version", grant, "version=2", "version=1", ""},
		{"read-only grant", grant, "permissions=ARRAY['read']", "permissions=ARRAY['read','write']", ""},
		{"capability revoked", "openmausbot_resource_turn_capabilities", "revoked_at=clock_timestamp()", "revoked_at=NULL", ""},
		{"model revoked", "openmausbot_model_turns", "revoked_at=clock_timestamp()", "revoked_at=NULL", ""},
		{"user stop", "openmausbot_message_deliveries", "stop_requested_at=clock_timestamp()", "stop_requested_at=NULL", ""},
		{"remapped thread", "openmausbot_conversation_mappings", "upstream_thread_id='thread_remapped_001'", "upstream_thread_id='thread_message_test_0001'", ""},
		{"bot disabled", "bot_profiles", "state='disabled'", "state='active'", " WHERE id=(SELECT bot_id FROM openmausbot_resource_operations)"},
		{"user disabled", "users", "status='disabled'", "status='approved'", " WHERE id=(SELECT owner_id FROM openmausbot_resource_operations)"},
		{"host restarted", "hosts", "runtime_generation=2", "runtime_generation=1", ""},
		{"host replaced", "hosts", "runtime_instance_id='ri_abcdefghijklmn0123456789'", "runtime_instance_id='ri_0123456789abcdefghijklmn'", ""},
		{"host control changed", "hosts", "control_version=1", "control_version=0", ""},
		{"binding changed", "workspace_bindings", "binding_version=2", "binding_version=1", ""},
		{"binding detached", "workspace_bindings", "state='detached'", "state='active'", ""},
		{"workspace read-only", "workspaces", "is_read_only=true", "is_read_only=false", ""},
		{"manifest changed", "workspace_revision_directories", "mode=493", "mode=448", " WHERE directory_path='reports'"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			update := func(values string) {
				t.Helper()
				result, err := store.pool.Exec(ctx, "UPDATE "+test.table+" SET "+values+test.filter)
				if err != nil || result.RowsAffected() != 1 {
					t.Fatalf("expected one fixture row changed, got %d: %v", result.RowsAffected(), err)
				}
			}
			update(test.change)
			defer update(test.restore)
			requireReportDenied(t, store, input.Key)
		})
		if _, err := store.CheckOpenMausBotReportAuthority(ctx, input.Key); err != nil {
			t.Fatalf("fixture not restored after %q: %v", test.name, err)
		}
	}
	if _, err := store.RevokeOpenMausBotResourceGrant(ctx, input.Key.OwnerID, input.BotID, input.HostID, input.WorkspaceID, input.ExpectedGrantVersion); err != nil {
		t.Fatal(err)
	}
	requireReportDenied(t, store, input.Key)
}

// Even a dispatched ledger entry with a stale write grant cannot substitute
// for personal ownership. Project and Host membership cannot grant file writes.
func TestOpenMausBotReportRejectsSharedHost(t *testing.T) {
	ctx := context.Background()
	hostID, err := domain.NewHostID()
	if err != nil {
		t.Fatal(err)
	}
	store, input := newOpenMausBotReportLedger(t, hostID, "ri_0123456789abcdefghijklmn", true)
	var hostOwnerID string
	if err := store.pool.QueryRow(ctx, "SELECT owner_id FROM hosts WHERE id=$1", hostID).Scan(&hostOwnerID); err != nil {
		t.Fatal(err)
	}
	actor := input.Key.OwnerID
	shared := createProjectStoreFixture(t, ctx, store, hostOwnerID, "Shared report", "Synthetic project", "project-report-001")
	if _, err := inviteAndAcceptProjectStoreMember(t, ctx, store, hostOwnerID, actor, shared, project.RoleMember, 1, "report-invite-001", "report-accept-001"); err != nil {
		t.Fatal(err)
	}
	createOpenMausBotResourceHostMember(t, ctx, store, openMausBotResourceAuthorizationFixture{hostID: hostID, hostOwnerID: hostOwnerID, botOwnerID: actor}, []string{"workspace:file:read", "terminal:control", "desktop:control"})
	if err := store.AuthorizeOpenMausBotResourceDelegation(ctx, actor, input.BotID, hostID, input.WorkspaceID, app.OpenMausBotResourceRead); err != nil {
		t.Fatal(err)
	}
	assertOpenMausBotResourceDelegationDenied(t, ctx, store, actor, input.BotID, hostID, input.WorkspaceID, app.OpenMausBotResourceWrite)
	requireReportDenied(t, store, input.Key)
}
