package postgres

import (
	"context"
	"testing"

	"morde/server/internal/domain"
	"morde/server/internal/domain/conversation"
)

// The conversation and its default Bot must be created in the same project scope.
func createProjectBudgetConversation(t *testing.T, store *Store, ownerID, projectID string) conversation.Conversation {
	t.Helper()
	id := mustID(t, domain.NewConversationID)
	key := testIdempotency(ownerID, "project_conversation.create", "budget-conversation-"+id)
	created, replay, err := store.CreateProjectConversation(context.Background(), ownerID,
		conversation.Conversation{ID: id, OwnerID: ownerID, ProjectID: projectID}, key)
	if err != nil || replay || created.ID != id || created.OwnerID != ownerID || created.ProjectID != projectID {
		t.Fatalf("create budget conversation: id=%q owner=%q project=%q replay=%t err=%v",
			created.ID, created.OwnerID, created.ProjectID, replay, err)
	}
	return created
}

func setProjectBudgetAccountLimit(t *testing.T, store *Store, ownerID string, limit int64) {
	t.Helper()
	if _, err := store.pool.Exec(context.Background(), `INSERT INTO model_account_budgets(owner_id,token_limit,max_concurrent)
VALUES ($1,$2,10) ON CONFLICT (owner_id) DO UPDATE SET token_limit=EXCLUDED.token_limit,max_concurrent=EXCLUDED.max_concurrent`, ownerID, limit); err != nil {
		t.Fatalf("set platform model account allowance: %v", err)
	}
}
