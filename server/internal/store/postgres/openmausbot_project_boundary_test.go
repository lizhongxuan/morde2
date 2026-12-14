package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"testing"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

func checkPersonalOpenMausBotProjectBoundary(t *testing.T, ctx context.Context, store *Store, ownerID, personalBot, projectBot, projectID string) {
	t.Helper()
	const projectThread = "c1234567"
	const personalThread = "c7654321"
	const projectRuntime = "thread_project_0001"
	hash := sha256.Sum256([]byte("synthetic"))
	if _, err := store.pool.Exec(ctx, `INSERT INTO openmausbot_conversation_mappings
(conversation_id,owner_id,bot_id,scope_key,upstream_thread_id,create_request_key,request_hash,title,state,participant_bot_ids)
VALUES ($1,$2,$3,$4,$5,'project-conversation',$6,'Project','active','{}'),
       ($7,$2,$8,'','thread_personal_0001','personal-conversation',$6,'Personal','active',ARRAY[$3])`,
		projectThread, ownerID, projectBot, projectID, projectRuntime, hash[:], personalThread, personalBot); err != nil {
		t.Fatal(err)
	}
	if _, replay, err := store.ReserveOpenMausBot(ctx, ownerID, projectBot, "project-create", bytes.Repeat([]byte{0xcd}, 32), "Project", ""); replay || domain.CodeOf(err) != domain.CodeConflict {
		t.Errorf("personal Bot replay accessed project mapping: replay=%t err=%v", replay, err)
	}
	if bots, err := store.ListOpenMausBots(ctx, ownerID); err != nil || len(bots) != 1 || bots[0].ID != personalBot {
		t.Errorf("personal list returned %d Bots, err=%v", len(bots), err)
	}
	if _, err := store.GetOpenMausBot(ctx, ownerID, projectBot); domain.CodeOf(err) != domain.CodeNotFound {
		t.Errorf("personal Bot lookup disclosed project mapping: %v", err)
	}
	if items, err := store.ListOpenMausBotConversations(ctx, ownerID, projectBot); err != nil || len(items) != 0 {
		t.Errorf("personal list exposed %d project conversations, err=%v", len(items), err)
	}
	if _, err := store.GetOpenMausBotConversation(ctx, ownerID, projectBot, projectThread); domain.CodeOf(err) != domain.CodeNotFound {
		t.Errorf("project conversation disclosed: %v", err)
	}
	if value, err := store.GetOpenMausBotConversation(ctx, ownerID, personalBot, personalThread); err != nil || len(value.ParticipantBotIDs) != 0 {
		t.Errorf("personal conversation included project participants, err=%v", err)
	}
	if items, err := store.ListOpenMausBotConversations(ctx, ownerID, personalBot); err != nil || len(items) != 1 || len(items[0].ParticipantBotIDs) != 0 {
		t.Errorf("participant scope mismatch in personal list, err=%v", err)
	}
	if _, _, err := store.ReserveOpenMausBotConversation(ctx, ownerID, projectBot, projectThread, "project-conversation", hash[:], "Project"); domain.CodeOf(err) != domain.CodeNotFound {
		t.Errorf("personal replay reached project conversation: %v", err)
	}
	if _, err := store.ActivateOpenMausBotConversation(ctx, ownerID, projectBot, projectThread, projectRuntime, "Changed"); err == nil {
		t.Error("personal activation modified project conversation")
	}
	if _, err := store.UpdateOpenMausBotConversationTitle(ctx, ownerID, projectBot, projectThread, "Changed"); err == nil {
		t.Error("personal title update modified project conversation")
	}
	if err := store.SetOpenMausBotConversationState(ctx, ownerID, projectBot, projectThread, app.OpenMausBotConversationDeleted); err == nil {
		t.Error("personal deletion modified project conversation")
	}
	if _, err := store.SetOpenMausBotState(ctx, ownerID, projectBot, app.OpenMausBotDeleting); domain.CodeOf(err) != domain.CodeNotFound {
		t.Errorf("personal deletion reached project Bot: %v", err)
	}
	if _, _, err := store.BeginOpenMausBotProfileSync(ctx, ownerID, projectBot, 1, "Changed", "Synthetic"); domain.CodeOf(err) != domain.CodeNotFound {
		t.Errorf("personal profile update reached project Bot: %v", err)
	}
	var unchanged bool
	if err := store.pool.QueryRow(ctx, `SELECT c.state='active' AND c.title='Project' AND b.state='active'
FROM openmausbot_bot_mappings b JOIN openmausbot_conversation_mappings c USING(owner_id,bot_id,scope_key)
WHERE c.conversation_id=$1`, projectThread).Scan(&unchanged); err != nil || !unchanged {
		t.Errorf("project rows changed, err=%v", err)
	}
}
