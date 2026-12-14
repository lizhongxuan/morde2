package postgres

import (
	"context"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

// useLegacyRouteDecisionFixture models a pending v1 classifier receipt for
// tests of ApplyConversationRoute(New). Never change a claimed Turn or use
// this fixture for a main Agent handoff.
func useLegacyRouteDecisionFixture(t *testing.T, store *Store, messageID string) {
	t.Helper()
	tag, err := store.pool.Exec(context.Background(), `UPDATE conversation_message_routes
SET execution_version=1, main_agent_tools_enabled=false
WHERE message_id=$1 AND state='pending' AND lease_version=0 AND NOT main_agent_dispatch_closed`, messageID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("prepare pending classifier receipt: updated=%d err=%v", tag.RowsAffected(), err)
	}
}

// Migration 342 preserves existing classifier leases. A replacement worker
// may take over only after the original worker's lease expires.
func expireMigratedClassifierLease(t *testing.T, store *Store, claim app.ConversationRouteClaim) {
	t.Helper()
	ctx := context.Background()
	if _, found, err := store.ClaimConversationRoute(ctx, "before-migrated-lease-expiry", time.Minute); err != nil || found {
		t.Fatalf("live classifier lease was reclaimed: found=%t err=%v", found, err)
	}
	tag, err := store.pool.Exec(ctx, `UPDATE conversation_message_routes
SET lease_expires_at=clock_timestamp()-interval '1 second'
WHERE message_id=$1 AND state='processing' AND execution_version=1 AND lease_owner=$2 AND lease_version=$3
 AND lease_expires_at>clock_timestamp()`, claim.Message.ID, claim.LeaseOwner, claim.LeaseVersion)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("expire preserved classifier lease: updated=%d err=%v", tag.RowsAffected(), err)
	}
}

func TestMainAgentRejectsDirectTaskRouteEvenWithCandidateSnapshot(t *testing.T) {
	ctx := context.Background()
	f := newRouteActionsTestFixture(t)
	claim := f.receiveMainAgent(t, "dispatch-direct-task-001", "Prepare a report", app.ConversationRoutingInput{})
	if !claim.MainAgentToolsEnabled {
		t.Fatal("main Agent tools are disabled")
	}
	snapshot, err := f.store.LoadConversationRouteSnapshot(ctx, claim)
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Context.ModelID = claim.Input.ModelID
	candidates, err := f.store.CaptureConversationTaskCandidateSnapshot(ctx, claim)
	if err != nil || candidates.SnapshotID == "" {
		t.Fatalf("capture candidate snapshot: %v", err)
	}
	if err := f.store.ValidateConversationTaskCandidateSnapshot(ctx, claim, candidates.SnapshotID); err != nil {
		t.Fatal(err)
	}
	err = f.store.ApplyConversationRoute(ctx, claim, snapshot, app.ConversationRouteDecision{Action: app.ConversationRouteNew})
	if domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("direct Task route without a handoff: %v", err)
	}
	var untouched bool
	if err := f.store.pool.QueryRow(ctx, `SELECT r.state='processing' AND m.task_id IS NULL
 AND NOT EXISTS (SELECT 1 FROM tasks WHERE conversation_id=m.conversation_id)
FROM conversation_message_routes r JOIN conversation_messages m ON m.id=r.message_id WHERE r.message_id=$1`,
		claim.Message.ID).Scan(&untouched); err != nil || !untouched {
		t.Fatalf("rejected route did not preserve the unassigned Turn: untouched=%t err=%v", untouched, err)
	}
}
