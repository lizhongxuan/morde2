package postgres

import (
	"context"
	"sync"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

func TestOpenMausBotResourceGrantPostgresLifecycleAndCAS(t *testing.T) {
	store, pool := newTemporaryStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	owner := createTestUser(t, store, 2, 2000, 4096)
	botID := "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	otherBotID := "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	createOpenMausBotResourceTestMapping(t, ctx, store, owner.ID, botID)
	createOpenMausBotResourceTestMapping(t, ctx, store, owner.ID, otherBotID)

	const hostID = "h0000000"
	const workspaceOne = "w0000000"
	const workspaceTwo = "w0000001"
	grant := app.OpenMausBotResourceGrant{
		OwnerID: owner.ID, BotID: botID, HostID: hostID, WorkspaceID: workspaceOne,
		Permissions: []app.OpenMausBotResourcePermission{app.OpenMausBotResourceRead},
	}
	created, err := store.PutOpenMausBotResourceGrant(ctx, grant, 0)
	if err != nil {
		t.Fatalf("create resource grant: %v", err)
	}
	if created.Version != 1 || created.RevokedAt != nil || created.CreatedAt.IsZero() || created.UpdatedAt.Before(created.CreatedAt) {
		t.Fatalf("unexpected created grant: %#v", created)
	}
	if _, err := store.PutOpenMausBotResourceGrant(ctx, grant, 0); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("create-only Put returned %v, want conflict", err)
	}
	if _, err := store.PutOpenMausBotResourceGrant(ctx, grant, 2); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("Put with a future expected version returned %v, want conflict", err)
	}

	second := grant
	second.WorkspaceID = workspaceTwo
	second.Permissions = []app.OpenMausBotResourcePermission{app.OpenMausBotResourceUI}
	if active, err := store.PutOpenMausBotResourceGrant(ctx, second, 0); err != nil || active.Version != 1 {
		t.Fatalf("create second resource grant: value=%#v err=%v", active, err)
	}

	start := make(chan struct{})
	results := make(chan error, 2)
	var group sync.WaitGroup
	for _, permission := range []app.OpenMausBotResourcePermission{app.OpenMausBotResourceWrite, app.OpenMausBotResourceTerminal} {
		permission := permission
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			update := grant
			update.Permissions = []app.OpenMausBotResourcePermission{permission}
			_, err := store.PutOpenMausBotResourceGrant(ctx, update, 1)
			results <- err
		}()
	}
	close(start)
	group.Wait()
	close(results)
	successes, conflicts := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case domain.CodeOf(err) == domain.CodeConflict:
			conflicts++
		default:
			t.Fatalf("concurrent Put returned unexpected error: %v", err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent Put successes=%d conflicts=%d, want one each", successes, conflicts)
	}
	current, err := store.GetOpenMausBotResourceGrant(ctx, owner.ID, botID, hostID, workspaceOne)
	if err != nil || current.Version != 2 || current.RevokedAt != nil || !current.UpdatedAt.After(created.UpdatedAt) {
		t.Fatalf("read updated grant: value=%#v err=%v", current, err)
	}
	if _, err := store.PutOpenMausBotResourceGrant(ctx, grant, 1); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("stale Put returned %v, want conflict", err)
	}

	listed, err := store.ListOpenMausBotResourceGrants(ctx, owner.ID, botID)
	if err != nil || len(listed) != 2 || listed[0].WorkspaceID != workspaceOne || listed[1].WorkspaceID != workspaceTwo {
		t.Fatalf("list active grants was not stable: values=%#v err=%v", listed, err)
	}

	revoked, err := store.RevokeOpenMausBotResourceGrant(ctx, owner.ID, botID, hostID, workspaceOne, 2)
	if err != nil || revoked.Version != 3 || revoked.RevokedAt == nil || revoked.RevokedAt.Before(revoked.CreatedAt) || revoked.RevokedAt.After(revoked.UpdatedAt) {
		t.Fatalf("revoke resource grant: value=%#v err=%v", revoked, err)
	}
	readRevoked, err := store.GetOpenMausBotResourceGrant(ctx, owner.ID, botID, hostID, workspaceOne)
	if err != nil || readRevoked.RevokedAt == nil || readRevoked.Version != 3 {
		t.Fatalf("Get did not return revoked grant: value=%#v err=%v", readRevoked, err)
	}
	listed, err = store.ListOpenMausBotResourceGrants(ctx, owner.ID, botID)
	if err != nil || len(listed) != 2 || listed[0].RevokedAt == nil || listed[0].Version != 3 || listed[1].RevokedAt != nil {
		t.Fatalf("List did not return active and revoked grants in stable order: values=%#v err=%v", listed, err)
	}
	if _, err := store.RevokeOpenMausBotResourceGrant(ctx, owner.ID, botID, hostID, workspaceOne, 3); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("repeat Revoke returned %v, want conflict", err)
	}
	if _, err := store.PutOpenMausBotResourceGrant(ctx, grant, 0); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("create-only Put against revoked grant returned %v, want conflict", err)
	}
	if _, err := store.PutOpenMausBotResourceGrant(ctx, grant, 2); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("stale reauthorization returned %v, want conflict", err)
	}

	grant.Permissions = []app.OpenMausBotResourcePermission{app.OpenMausBotResourceRead, app.OpenMausBotResourceWrite}
	reauthorized, err := store.PutOpenMausBotResourceGrant(ctx, grant, 3)
	if err != nil || reauthorized.Version != 4 || reauthorized.RevokedAt != nil || len(reauthorized.Permissions) != 2 || reauthorized.Permissions[0] != app.OpenMausBotResourceRead || reauthorized.Permissions[1] != app.OpenMausBotResourceWrite {
		t.Fatalf("CAS reauthorization did not advance and clear revocation: value=%#v err=%v", reauthorized, err)
	}
	if _, err := store.PutOpenMausBotResourceGrant(ctx, grant, 3); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("stale reauthorization returned %v, want conflict", err)
	}

	otherBotGrants, err := store.ListOpenMausBotResourceGrants(ctx, owner.ID, otherBotID)
	if err != nil || len(otherBotGrants) != 0 {
		t.Fatalf("List crossed Bot scope: values=%#v err=%v", otherBotGrants, err)
	}
	if _, err := store.GetOpenMausBotResourceGrant(ctx, owner.ID, otherBotID, hostID, workspaceOne); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("Get crossed Bot scope: %v", err)
	}

	otherOwner := createTestUser(t, store, 2, 2000, 4096)
	if _, err := pool.Exec(ctx, `INSERT INTO openmausbot_resource_grants (owner_id, bot_id, host_id, workspace_id, permissions)
VALUES ($1, $2, 'h0000099', 'w0000099', ARRAY['read']::text[])`, otherOwner.ID, botID); err == nil {
		t.Fatal("resource grant without an owner-matching personal Bot mapping was accepted")
	}
	constraintCases := []struct {
		name        string
		ownerID     string
		botID       string
		hostID      string
		workspaceID string
		permissions []string
		scopeKey    string
	}{
		{name: "malformed owner ID", ownerID: "owner-invalid", botID: botID, hostID: "h0000094", workspaceID: "w0000094", permissions: []string{"read"}},
		{name: "malformed Bot ID", botID: "bot-invalid", hostID: "h0000093", workspaceID: "w0000093", permissions: []string{"read"}},
		{name: "malformed Host ID", hostID: "host-invalid", workspaceID: "w0000098", permissions: []string{"read"}},
		{name: "malformed Workspace ID", hostID: "h0000092", workspaceID: "workspace-invalid", permissions: []string{"read"}},
		{name: "empty permissions", hostID: "h0000098", workspaceID: "w0000098", permissions: []string{}},
		{name: "unknown permission", hostID: "h0000097", workspaceID: "w0000097", permissions: []string{"admin"}},
		{name: "duplicate permission", hostID: "h0000096", workspaceID: "w0000096", permissions: []string{"read", "read"}},
		{name: "project scope", hostID: "h0000095", workspaceID: "w0000095", permissions: []string{"read"}, scopeKey: "project-scope"},
	}
	for _, testCase := range constraintCases {
		t.Run(testCase.name, func(t *testing.T) {
			ownerID := owner.ID
			if testCase.ownerID != "" {
				ownerID = testCase.ownerID
			}
			resourceBotID := botID
			if testCase.botID != "" {
				resourceBotID = testCase.botID
			}
			_, err := pool.Exec(ctx, `INSERT INTO openmausbot_resource_grants (owner_id, bot_id, scope_key, host_id, workspace_id, permissions)
VALUES ($1, $2, $3, $4, $5, $6)`, ownerID, resourceBotID, testCase.scopeKey, testCase.hostID, testCase.workspaceID, testCase.permissions)
			if err == nil {
				t.Fatal("database accepted invalid resource grant")
			}
		})
	}
}

func createOpenMausBotResourceTestMapping(t *testing.T, ctx context.Context, store *Store, ownerID, botID string) {
	t.Helper()
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin test Bot mapping transaction: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO bot_profiles (id, owner_id, project_id, is_default, current_version)
VALUES ($1, $2, NULL, false, 1)`, botID, ownerID); err != nil {
		t.Fatalf("insert test Bot profile: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO bot_profile_versions (bot_id, version, display_name, created_by)
VALUES ($1, 1, 'Resource grant test', $2)`, botID, ownerID); err != nil {
		t.Fatalf("insert test Bot profile version: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO openmausbot_bot_mappings
(bot_id, owner_id, upstream_bot_id, create_request_key, request_hash, state)
VALUES ($1, $2, $3, $4, decode(repeat('ab', 32), 'hex'), 'active')`,
		botID, ownerID, "upstream-"+botID, "create-"+botID); err != nil {
		t.Fatalf("insert test Bot mapping: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit test Bot mapping: %v", err)
	}
}
