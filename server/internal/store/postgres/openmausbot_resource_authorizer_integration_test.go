package postgres

import (
	"context"
	"sync"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

func TestOpenMausBotResourceDelegationAuthorizerChecksCurrentResourceOwnership(t *testing.T) {
	store, pool := newTemporaryStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	fixture := newOpenMausBotResourceAuthorizationFixture(t, ctx, store)
	createOpenMausBotResourceHostMember(t, ctx, store, fixture, []string{
		"workspace:file:read", "terminal:control", "desktop:control", "mcp:control",
	})
	authorizer := store

	for _, permission := range []app.OpenMausBotResourcePermission{
		app.OpenMausBotResourceRead, app.OpenMausBotResourceTerminal, app.OpenMausBotResourceUI,
	} {
		if err := authorizer.AuthorizeOpenMausBotResourceDelegation(ctx, fixture.botOwnerID, fixture.botID,
			fixture.hostID, fixture.workspaceID, permission); err != nil {
			t.Errorf("active Host member permission %q was denied: %v", permission, err)
		}
	}
	assertOpenMausBotResourceDelegationDenied(t, ctx, authorizer, fixture.botOwnerID, fixture.botID,
		fixture.hostID, fixture.workspaceID, app.OpenMausBotResourceWrite)
	if _, err := pool.Exec(ctx, `UPDATE host_members SET permissions=$3::text[], updated_at=clock_timestamp()
WHERE host_id=$1 AND user_id=$2`, fixture.hostID, fixture.botOwnerID,
		[]string{"desktop:view", "terminal:control", "mcp:control"}); err != nil {
		t.Fatalf("remove explicit shared Workspace read and UI-control permissions: %v", err)
	}
	assertOpenMausBotResourceDelegationDenied(t, ctx, authorizer, fixture.botOwnerID, fixture.botID,
		fixture.hostID, fixture.workspaceID, app.OpenMausBotResourceRead)
	if err := authorizer.AuthorizeOpenMausBotResourceDelegation(ctx, fixture.botOwnerID, fixture.botID,
		fixture.hostID, fixture.workspaceID, app.OpenMausBotResourceTerminal); err != nil {
		t.Fatalf("exact shared terminal permission was not honored: %v", err)
	}
	assertOpenMausBotResourceDelegationDenied(t, ctx, authorizer, fixture.botOwnerID, fixture.botID,
		fixture.hostID, fixture.workspaceID, app.OpenMausBotResourceUI)
	if _, err := pool.Exec(ctx, `UPDATE host_members SET permissions=$3::text[], updated_at=clock_timestamp()
WHERE host_id=$1 AND user_id=$2`, fixture.hostID, fixture.botOwnerID,
		[]string{"workspace:file:read", "terminal:control", "desktop:control", "mcp:control"}); err != nil {
		t.Fatalf("restore explicit shared resource permissions: %v", err)
	}

	// Host ownership authorizes all four categories for a personal Bot owner.
	createOpenMausBotResourceTestMapping(t, ctx, store, fixture.hostOwnerID, fixture.hostOwnerBotID)
	for _, permission := range []app.OpenMausBotResourcePermission{
		app.OpenMausBotResourceRead, app.OpenMausBotResourceWrite,
		app.OpenMausBotResourceTerminal, app.OpenMausBotResourceUI,
	} {
		if err := authorizer.AuthorizeOpenMausBotResourceDelegation(ctx, fixture.hostOwnerID, fixture.hostOwnerBotID,
			fixture.hostID, fixture.workspaceID, permission); err != nil {
			t.Errorf("Host owner permission %q was denied: %v", permission, err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE workspaces SET is_read_only=true, updated_at=clock_timestamp() WHERE id=$1`, fixture.workspaceID); err != nil {
		t.Fatalf("make owner Workspace read-only: %v", err)
	}
	assertOpenMausBotResourceDelegationDenied(t, ctx, authorizer, fixture.hostOwnerID, fixture.hostOwnerBotID,
		fixture.hostID, fixture.workspaceID, app.OpenMausBotResourceWrite)
	if _, err := pool.Exec(ctx, `UPDATE workspaces SET is_read_only=false, updated_at=clock_timestamp() WHERE id=$1`, fixture.workspaceID); err != nil {
		t.Fatalf("restore owner Workspace write state: %v", err)
	}

	// A valid Bot owned by another user cannot be used to authorize this Host,
	// and this Bot owner cannot substitute a different user's Bot identity.
	createOpenMausBotResourceTestMapping(t, ctx, store, fixture.otherUserID, fixture.otherBotID)
	assertOpenMausBotResourceDelegationDenied(t, ctx, authorizer, fixture.otherUserID, fixture.botID,
		fixture.hostID, fixture.workspaceID, app.OpenMausBotResourceRead)
	assertOpenMausBotResourceDelegationDenied(t, ctx, authorizer, fixture.botOwnerID, fixture.otherBotID,
		fixture.hostID, fixture.workspaceID, app.OpenMausBotResourceRead)

	// Neither a different Workspace on the same Host nor a Workspace owned by
	// another user is authorized without the exact active binding.
	secondWorkspace := createTestWorkspace(t, ctx, store, fixture.hostOwnerID, "unbound-workspace")
	foreignWorkspace := createTestWorkspace(t, ctx, store, fixture.otherUserID, "foreign-workspace")
	for _, workspaceID := range []string{secondWorkspace.ID, foreignWorkspace.ID} {
		assertOpenMausBotResourceDelegationDenied(t, ctx, authorizer, fixture.botOwnerID, fixture.botID,
			fixture.hostID, workspaceID, app.OpenMausBotResourceRead)
	}

	// A completed ownership transfer retains the historical binding owner;
	// the authorizer must compare the current Workspace owner as well.
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin synthetic Workspace ownership transfer: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE workspace_ownership_history SET ended_at=GREATEST(clock_timestamp(), started_at + interval '1 microsecond')
WHERE workspace_id=$1 AND owner_id=$2 AND ended_at IS NULL`, fixture.workspaceID, fixture.hostOwnerID); err != nil {
		t.Fatalf("close previous Workspace owner history: %v", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE workspaces SET owner_id=$2, updated_at=clock_timestamp() WHERE id=$1`, fixture.workspaceID, fixture.otherUserID); err != nil {
		t.Fatalf("transfer Workspace owner: %v", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE workspace_volumes SET owner_id=$2, updated_at=clock_timestamp() WHERE workspace_id=$1`, fixture.workspaceID, fixture.otherUserID); err != nil {
		t.Fatalf("transfer Workspace volume owner: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO workspace_ownership_history(workspace_id, owner_id, started_at)
VALUES ($1, $2, clock_timestamp())`, fixture.workspaceID, fixture.otherUserID); err != nil {
		t.Fatalf("record current Workspace owner: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit synthetic Workspace ownership transfer: %v", err)
	}
	assertOpenMausBotResourceDelegationDenied(t, ctx, authorizer, fixture.botOwnerID, fixture.botID,
		fixture.hostID, fixture.workspaceID, app.OpenMausBotResourceRead)
}

func TestOpenMausBotResourceDelegationAuthorizerRechecksRevocationBindingAndState(t *testing.T) {
	store, pool := newTemporaryStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	fixture := newOpenMausBotResourceAuthorizationFixture(t, ctx, store)
	createOpenMausBotResourceHostMember(t, ctx, store, fixture, []string{"workspace:file:read"})
	authorizeRead := func() error {
		return store.AuthorizeOpenMausBotResourceDelegation(ctx, fixture.botOwnerID, fixture.botID,
			fixture.hostID, fixture.workspaceID, app.OpenMausBotResourceRead)
	}
	if err := authorizeRead(); err != nil {
		t.Fatalf("initial delegated read authorization: %v", err)
	}

	if _, err := pool.Exec(ctx, `UPDATE host_members SET revoked_at=clock_timestamp(), updated_at=clock_timestamp()
WHERE host_id=$1 AND user_id=$2 AND revoked_at IS NULL`, fixture.hostID, fixture.botOwnerID); err != nil {
		t.Fatalf("revoke current Host membership: %v", err)
	}
	if err := authorizeRead(); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("revoked Host membership authorization = %v, want forbidden", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE host_members SET revoked_at=NULL, updated_at=clock_timestamp()
WHERE host_id=$1 AND user_id=$2`, fixture.hostID, fixture.botOwnerID); err != nil {
		t.Fatalf("restore Host membership for unbind case: %v", err)
	}
	if err := authorizeRead(); err != nil {
		t.Fatalf("restored delegated read authorization: %v", err)
	}

	if _, err := pool.Exec(ctx, `UPDATE workspace_bindings SET state='detached', updated_at=clock_timestamp()
WHERE host_id=$1 AND workspace_id=$2`, fixture.hostID, fixture.workspaceID); err != nil {
		t.Fatalf("detach current Host-Workspace binding: %v", err)
	}
	if err := authorizeRead(); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("detached Workspace authorization = %v, want forbidden", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE workspace_bindings SET state='active', updated_at=clock_timestamp()
WHERE host_id=$1 AND workspace_id=$2`, fixture.hostID, fixture.workspaceID); err != nil {
		t.Fatalf("restore Workspace binding for state case: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE workspaces SET state='deleting', updated_at=clock_timestamp() WHERE id=$1`, fixture.workspaceID); err != nil {
		t.Fatalf("mark Workspace deleting: %v", err)
	}
	if err := authorizeRead(); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("deleting Workspace authorization = %v, want forbidden", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE workspaces SET state='ready', updated_at=clock_timestamp() WHERE id=$1`, fixture.workspaceID); err != nil {
		t.Fatalf("restore Workspace for Host state case: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE hosts SET state='failed', updated_at=clock_timestamp() WHERE id=$1`, fixture.hostID); err != nil {
		t.Fatalf("mark Host failed: %v", err)
	}
	if err := authorizeRead(); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("non-running Host authorization = %v, want forbidden", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE hosts SET state='running', updated_at=clock_timestamp() WHERE id=$1`, fixture.hostID); err != nil {
		t.Fatalf("restore Host for Bot state case: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE bot_profiles SET state='disabled' WHERE id=$1 AND owner_id=$2`, fixture.botID, fixture.botOwnerID); err != nil {
		t.Fatalf("disable Bot profile: %v", err)
	}
	if err := authorizeRead(); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("disabled Bot authorization = %v, want forbidden", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE bot_profiles SET state='active' WHERE id=$1 AND owner_id=$2`, fixture.botID, fixture.botOwnerID); err != nil {
		t.Fatalf("restore Bot profile for account state case: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE openmausbot_bot_mappings SET state='deleting', updated_at=clock_timestamp()
WHERE bot_id=$1 AND owner_id=$2`, fixture.botID, fixture.botOwnerID); err != nil {
		t.Fatalf("mark Bot mapping deleting: %v", err)
	}
	if err := authorizeRead(); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("deleting Bot mapping authorization = %v, want forbidden", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE openmausbot_bot_mappings SET state='active', updated_at=clock_timestamp()
WHERE bot_id=$1 AND owner_id=$2`, fixture.botID, fixture.botOwnerID); err != nil {
		t.Fatalf("restore Bot mapping for account state case: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET status='disabled', updated_at=clock_timestamp() WHERE id=$1`, fixture.botOwnerID); err != nil {
		t.Fatalf("disable Bot owner account: %v", err)
	}
	if err := authorizeRead(); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("disabled owner authorization = %v, want forbidden", err)
	}
}

func TestOpenMausBotResourceDelegationRevocationRaceDoesNotReuseOldMembership(t *testing.T) {
	store, pool := newTemporaryStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	fixture := newOpenMausBotResourceAuthorizationFixture(t, ctx, store)
	createOpenMausBotResourceHostMember(t, ctx, store, fixture, []string{"workspace:file:read"})
	const workers = 12
	start := make(chan struct{})
	results := make(chan error, workers)
	var group sync.WaitGroup
	for index := 0; index < workers; index++ {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			results <- store.AuthorizeOpenMausBotResourceDelegation(ctx, fixture.botOwnerID, fixture.botID,
				fixture.hostID, fixture.workspaceID, app.OpenMausBotResourceRead)
		}()
	}
	close(start)
	if _, err := pool.Exec(ctx, `UPDATE host_members SET revoked_at=clock_timestamp(), updated_at=clock_timestamp()
WHERE host_id=$1 AND user_id=$2 AND revoked_at IS NULL`, fixture.hostID, fixture.botOwnerID); err != nil {
		t.Fatalf("revoke Host membership during authorization race: %v", err)
	}
	group.Wait()
	close(results)
	for err := range results {
		if err != nil && domain.CodeOf(err) != domain.CodeForbidden {
			t.Fatalf("racing authorization returned unexpected error: %v", err)
		}
	}
	if err := store.AuthorizeOpenMausBotResourceDelegation(ctx, fixture.botOwnerID, fixture.botID,
		fixture.hostID, fixture.workspaceID, app.OpenMausBotResourceRead); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("authorization after committed revocation = %v, want forbidden", err)
	}
}

type openMausBotResourceAuthorizationFixture struct {
	hostOwnerID    string
	botOwnerID     string
	otherUserID    string
	botID          string
	hostOwnerBotID string
	otherBotID     string
	hostID         string
	workspaceID    string
}

func newOpenMausBotResourceAuthorizationFixture(t *testing.T, ctx context.Context, store *Store) openMausBotResourceAuthorizationFixture {
	t.Helper()
	hostOwner := createTestUser(t, store, 2, 2000, 4096)
	botOwner := createTestUser(t, store, 2, 2000, 4096)
	otherUser := createTestUser(t, store, 2, 2000, 4096)
	workspaceValue := createTestWorkspace(t, ctx, store, hostOwner.ID, "OpenMausBot authorization test")
	hostValue := createTestHost(t, ctx, store, hostOwner.ID, app.Capacity{CPUMilli: 100_000, MemMiB: 200_000}, []string{workspaceValue.ID})
	if _, err := store.pool.Exec(ctx, `UPDATE hosts SET state='running', updated_at=clock_timestamp() WHERE id=$1`, hostValue.ID); err != nil {
		t.Fatalf("make authorization Host running: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE workspace_bindings SET state='active', updated_at=clock_timestamp()
WHERE host_id=$1 AND workspace_id=$2`, hostValue.ID, workspaceValue.ID); err != nil {
		t.Fatalf("activate authorization Host-Workspace binding: %v", err)
	}
	fixture := openMausBotResourceAuthorizationFixture{
		hostOwnerID: hostOwner.ID, botOwnerID: botOwner.ID, otherUserID: otherUser.ID,
		botID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", hostOwnerBotID: "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		otherBotID: "bot_cccccccccccccccccccccccccccccccc", hostID: hostValue.ID, workspaceID: workspaceValue.ID,
	}
	createOpenMausBotResourceTestMapping(t, ctx, store, botOwner.ID, fixture.botID)
	return fixture
}

func createOpenMausBotResourceHostMember(t *testing.T, ctx context.Context, store *Store,
	fixture openMausBotResourceAuthorizationFixture, permissions []string) {
	t.Helper()
	if _, err := store.pool.Exec(ctx, `INSERT INTO host_members(host_id, owner_id, user_id, permissions)
VALUES ($1, $2, $3, $4::text[])`, fixture.hostID, fixture.hostOwnerID, fixture.botOwnerID, permissions); err != nil {
		t.Fatalf("create synthetic Host member: %v", err)
	}
}

func assertOpenMausBotResourceDelegationDenied(t *testing.T, ctx context.Context, authorizer app.OpenMausBotResourceDelegationAuthorizer,
	ownerID, botID, hostID, workspaceID string, permission app.OpenMausBotResourcePermission) {
	t.Helper()
	if err := authorizer.AuthorizeOpenMausBotResourceDelegation(ctx, ownerID, botID, hostID, workspaceID, permission); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("authorization for owner=%q bot=%q host=%q workspace=%q permission=%q = %v, want forbidden",
			ownerID, botID, hostID, workspaceID, permission, err)
	}
}
