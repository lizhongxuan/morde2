package postgres

import (
	"context"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

func TestOpenMausBotResourceProjectBoundary(t *testing.T) {
	store, pool := newTemporaryStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	f := newOpenMausBotResourceAuthorizationFixture(t, ctx, store)
	createOpenMausBotResourceHostMember(t, ctx, store, f, []string{"workspace:file:read"})
	project := createProjectStoreFixture(t, ctx, store, f.botOwnerID, "Project resource", "Synthetic project", "project-bot-resource-001")

	// A project profile owned by the same actor must not inherit the personal
	// Bot's Host permissions, even if it already has an active mapping.
	const projectBot = "bot_dddddddddddddddddddddddddddddddd"
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO bot_profiles(id,owner_id,project_id) VALUES ($1,$2,$3)`,
		projectBot, f.botOwnerID, project.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO bot_profile_versions(bot_id,version,display_name,created_by)
VALUES ($1,1,'Synthetic project bot',$2)`, projectBot, f.botOwnerID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO openmausbot_bot_mappings(bot_id,owner_id,scope_key,upstream_bot_id,create_request_key,request_hash,state)
VALUES ($1,$2,$3,$1,'project-create',decode(repeat('cd',32),'hex'),'active')`, projectBot, f.botOwnerID, project.ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	checkPersonalOpenMausBotProjectBoundary(t, ctx, store, f.botOwnerID, f.botID, projectBot, project.ID)
	caps, err := app.NewOpenMausBotResourceCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	service, err := app.NewOpenMausBotResourceService(store, store, store, store, caps)
	if err != nil {
		t.Fatal(err)
	}
	actor := identity.Principal{UserID: f.botOwnerID, Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	grant := app.PutOpenMausBotResourceGrantCommand{
		BotID: f.botID, HostID: f.hostID, WorkspaceID: f.workspaceID, Permissions: []app.OpenMausBotResourcePermission{app.OpenMausBotResourceRead},
	}
	if _, err := service.Put(ctx, actor, grant); err != nil {
		t.Fatal(err)
	}
	assertOpenMausBotResourceDelegationDenied(t, ctx, store, f.botOwnerID, projectBot, f.hostID, f.workspaceID, app.OpenMausBotResourceRead)
	grant.BotID = projectBot
	if _, err := service.Put(ctx, actor, grant); domain.CodeOf(err) != domain.CodeNotFound && domain.CodeOf(err) != domain.CodeForbidden {
		t.Errorf("project Bot could use personal grant endpoint: %v", err)
	}
	if items, err := service.List(ctx, actor, projectBot); domain.CodeOf(err) != domain.CodeNotFound || len(items) != 0 {
		t.Errorf("personal resources exposed project Bot: items=%d err=%v", len(items), err)
	}

	if _, err := pool.Exec(ctx, `UPDATE users SET status='disabled' WHERE id=$1`, f.hostOwnerID); err != nil {
		t.Fatal(err)
	}
	assertOpenMausBotResourceDelegationDenied(t, ctx, store, f.botOwnerID, f.botID, f.hostID, f.workspaceID, app.OpenMausBotResourceRead)
}

func TestOpenMausBotResourceCapabilityRequiresActiveOwnerAndProfile(t *testing.T) {
	store, pool := newTemporaryStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	owner, bot, conversation := createOpenMausBotMessageFixture(t, store)
	caps, token, _ := issueResourceTestCapability(t, ctx, store, owner.ID, bot, conversation)
	if _, err := pool.Exec(ctx, `UPDATE bot_profiles SET state='disabled' WHERE id=$1`, bot); err != nil {
		t.Fatal(err)
	}
	if _, err := caps.Verify(ctx, token); err == nil {
		t.Error("disabled Bot retained resource authorization")
	}
	if _, err := pool.Exec(ctx, `UPDATE bot_profiles SET state='active' WHERE id=$1`, bot); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET status='disabled' WHERE id=$1`, owner.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := caps.Verify(ctx, token); err == nil {
		t.Error("disabled user retained resource authorization")
	}
}
