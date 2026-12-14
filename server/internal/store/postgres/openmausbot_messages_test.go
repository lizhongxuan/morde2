package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

func TestOpenMausBotMessageReservationsAreConcurrentAndIdempotent(t *testing.T) {
	store, _ := newTemporaryStore(t)
	ctx := context.Background()
	owner, botID, conversationID := createOpenMausBotMessageFixture(t, store)
	const clientMessageID = "client-msg-0001"
	const idempotencyKey = "send.request~0001"
	const content = "hello from a synthetic integration test"
	requestHash := openMausBotMessageRequestHash(clientMessageID, idempotencyKey, content)
	sendID := openMausBotMessageSendID(owner.ID, botID, conversationID, clientMessageID)

	type result struct {
		delivery app.OpenMausBotMessageDelivery
		replayed bool
		err      error
	}
	results := make([]result, 2)
	var wait sync.WaitGroup
	for i := range results {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			results[index].delivery, results[index].replayed, results[index].err = store.ReserveOpenMausBotMessage(
				ctx, owner.ID, botID, conversationID, clientMessageID, idempotencyKey, sendID, content, requestHash[:])
		}(i)
	}
	wait.Wait()
	if results[0].err != nil || results[1].err != nil {
		t.Fatalf("concurrent reservation errors: %v, %v", results[0].err, results[1].err)
	}
	if results[0].delivery.ClientMessageID != clientMessageID || results[1].delivery.ClientMessageID != clientMessageID ||
		results[0].delivery.IdempotencyKey != idempotencyKey || results[1].delivery.IdempotencyKey != idempotencyKey ||
		results[0].delivery.SendID != sendID || results[1].delivery.SendID != sendID || results[0].delivery.Content != content || results[1].delivery.Content != content {
		t.Fatalf("concurrent reservation deliveries: %+v / %+v", results[0].delivery, results[1].delivery)
	}
	if results[0].delivery.CreatedAt != results[1].delivery.CreatedAt || results[0].replayed == results[1].replayed {
		t.Fatalf("expected one insert and one replay of the same row: %+v / %+v", results[0], results[1])
	}
}

func TestOpenMausBotMessageReservationRejectsIdentityAndContentConflicts(t *testing.T) {
	store, _ := newTemporaryStore(t)
	ctx := context.Background()
	owner, botID, conversationID := createOpenMausBotMessageFixture(t, store)
	const clientMessageID = "client-msg-0002"
	const idempotencyKey = "send.request~0002"
	const content = "original message"
	requestHash := openMausBotMessageRequestHash(clientMessageID, idempotencyKey, content)
	sendID := openMausBotMessageSendID(owner.ID, botID, conversationID, clientMessageID)
	if _, replayed, err := store.ReserveOpenMausBotMessage(ctx, owner.ID, botID, conversationID,
		clientMessageID, idempotencyKey, sendID, content, requestHash[:]); err != nil || replayed {
		t.Fatalf("reserve original message: replayed=%t err=%v", replayed, err)
	}

	changedContent := "changed message"
	changedHash := openMausBotMessageRequestHash(clientMessageID, idempotencyKey, changedContent)
	if _, _, err := store.ReserveOpenMausBotMessage(ctx, owner.ID, botID, conversationID,
		clientMessageID, idempotencyKey, sendID, changedContent, changedHash[:]); domain.CodeOf(err) != domain.CodeIdempotencyConflict {
		t.Fatalf("same idempotency key with changed content error = %v", err)
	}
	if _, _, err := store.ReserveOpenMausBotMessage(ctx, owner.ID, botID, conversationID,
		clientMessageID, "send.request~0003", sendID, changedContent,
		openMausBotMessageRequestHash(clientMessageID, "send.request~0003", changedContent)[:]); domain.CodeOf(err) != domain.CodeIdempotencyConflict {
		t.Fatalf("same client message id with changed key/content error = %v", err)
	}
	if _, _, err := store.ReserveOpenMausBotMessage(ctx, owner.ID, botID, conversationID,
		"client-msg-0003", idempotencyKey, openMausBotMessageSendID(owner.ID, botID, conversationID, "client-msg-0003"), content,
		openMausBotMessageRequestHash("client-msg-0003", idempotencyKey, content)[:]); domain.CodeOf(err) != domain.CodeIdempotencyConflict {
		t.Fatalf("same idempotency key with changed client message id error = %v", err)
	}
	if _, _, err := store.ReserveOpenMausBotMessage(ctx, owner.ID, botID, conversationID,
		"client-msg-0004", "invalid/key-0001", openMausBotMessageSendID(owner.ID, botID, conversationID, "client-msg-0004"), content,
		openMausBotMessageRequestHash("client-msg-0004", "invalid/key-0001", content)[:]); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("invalid idempotency key error = %v", err)
	}

	other := createPreRetirementTestUser(t, store, 2, 2000, 4096)
	if deliveries, err := store.ListOpenMausBotMessageDeliveries(ctx, other.ID, botID, conversationID); err != nil || len(deliveries) != 0 {
		t.Fatalf("cross-owner delivery list = %+v err=%v", deliveries, err)
	}
	if _, _, err := store.ReserveOpenMausBotMessage(ctx, other.ID, botID, conversationID,
		"client-msg-0005", "send-request-0005", openMausBotMessageSendID(other.ID, botID, conversationID, "client-msg-0005"), content,
		openMausBotMessageRequestHash("client-msg-0005", "send-request-0005", content)[:]); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("cross-owner conversation reservation error = %v", err)
	}
}

func TestOpenMausBotMessageStateTransitionsAndListing(t *testing.T) {
	store, _ := newTemporaryStore(t)
	ctx := context.Background()
	owner, botID, conversationID := createOpenMausBotMessageFixture(t, store)
	const clientMessageID = "client-msg-0005"
	const idempotencyKey = "send-request-0005"
	const content = "state machine test"
	requestHash := openMausBotMessageRequestHash(clientMessageID, idempotencyKey, content)
	sendID := openMausBotMessageSendID(owner.ID, botID, conversationID, clientMessageID)
	created, replayed, err := store.ReserveOpenMausBotMessage(ctx, owner.ID, botID, conversationID,
		clientMessageID, idempotencyKey, sendID, content, requestHash[:])
	if err != nil || replayed || created.State != app.OpenMausBotMessageSending || created.Queued {
		t.Fatalf("initial delivery = %+v replayed=%t err=%v", created, replayed, err)
	}

	unknown, err := store.SetOpenMausBotMessageState(ctx, owner.ID, botID, conversationID, clientMessageID,
		app.OpenMausBotMessageUnknown, "", "")
	if err != nil || unknown.State != app.OpenMausBotMessageUnknown || unknown.Queued || unknown.UpdatedAt.Before(created.UpdatedAt) {
		t.Fatalf("sending -> unknown = %+v err=%v", unknown, err)
	}
	retrying, err := store.SetOpenMausBotMessageState(ctx, owner.ID, botID, conversationID, clientMessageID,
		app.OpenMausBotMessageSending, "", "")
	if err != nil || retrying.State != app.OpenMausBotMessageSending {
		t.Fatalf("unknown -> sending = %+v err=%v", retrying, err)
	}
	queued, err := store.SetOpenMausBotMessageState(ctx, owner.ID, botID, conversationID, clientMessageID,
		app.OpenMausBotMessageQueued, "", "queue-item-0001")
	if err != nil || queued.State != app.OpenMausBotMessageQueued || !queued.Queued || queued.QueueID != "queue-item-0001" {
		t.Fatalf("sending -> queued = %+v err=%v", queued, err)
	}
	accepted, err := store.SetOpenMausBotMessageState(ctx, owner.ID, botID, conversationID, clientMessageID,
		app.OpenMausBotMessageAccepted, "runtime-message-0001", "queue-item-0001")
	if err != nil || accepted.State != app.OpenMausBotMessageAccepted || accepted.Queued || accepted.RuntimeMessageID != "runtime-message-0001" {
		t.Fatalf("queued -> accepted = %+v err=%v", accepted, err)
	}
	unchanged, err := store.SetOpenMausBotMessageState(ctx, owner.ID, botID, conversationID, clientMessageID,
		app.OpenMausBotMessageRejected, "", "")
	if err != nil || unchanged.State != app.OpenMausBotMessageAccepted || unchanged.RuntimeMessageID != "runtime-message-0001" {
		t.Fatalf("accepted delivery regressed after a later rejection = %+v err=%v", unchanged, err)
	}
	if _, err := store.SetOpenMausBotMessageState(ctx, owner.ID, botID, conversationID, "missing-msg-0001",
		app.OpenMausBotMessageAccepted, "runtime-message-0001", ""); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("missing message state update error = %v", err)
	}
	if _, err := store.SetOpenMausBotMessageState(ctx, owner.ID, botID, conversationID, clientMessageID,
		app.OpenMausBotMessageState("unsupported"), "", ""); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("invalid message state error = %v", err)
	}

	listed, err := store.ListOpenMausBotMessageDeliveries(ctx, owner.ID, botID, conversationID)
	if err != nil || len(listed) != 1 || listed[0].State != app.OpenMausBotMessageAccepted || listed[0].Content != content ||
		listed[0].RuntimeMessageID != "runtime-message-0001" || listed[0].QueueID != "queue-item-0001" {
		t.Fatalf("message delivery list = %+v err=%v", listed, err)
	}
}

func TestOpenMausBotPageDeliveryListingIncludesActiveOutboxAndRequestedSendIDs(t *testing.T) {
	store, _ := newTemporaryStore(t)
	ctx := context.Background()
	owner, botID, conversationID := createOpenMausBotMessageFixture(t, store)
	clientIDs := []string{"client-page-0001", "client-page-0002"}
	idempotencyKeys := []string{"page-request-0001", "page-request-0002"}
	sendIDs := make([]string, 0, len(clientIDs))
	for index, clientID := range clientIDs {
		idempotencyKey := idempotencyKeys[index]
		content := "synthetic page body " + clientID
		sendID := openMausBotMessageSendID(owner.ID, botID, conversationID, clientID)
		if _, replayed, err := store.ReserveOpenMausBotMessage(ctx, owner.ID, botID, conversationID, clientID,
			idempotencyKey, sendID, content, openMausBotMessageRequestHash(clientID, idempotencyKey, content)); err != nil || replayed {
			t.Fatalf("reserve page fixture %s: replayed=%t err=%v", clientID, replayed, err)
		}
		sendIDs = append(sendIDs, sendID)
	}

	listed, err := store.ListOpenMausBotMessageDeliveriesForPage(ctx, owner.ID, botID, conversationID, []string{sendIDs[1]})
	hasActiveHead, hasRequestedQueued := false, false
	for _, delivery := range listed {
		if delivery.ClientMessageID == clientIDs[0] && delivery.SendID == sendIDs[0] && delivery.State == app.OpenMausBotMessageSending {
			hasActiveHead = true
		}
		if delivery.ClientMessageID == clientIDs[1] && delivery.SendID == sendIDs[1] && delivery.State == app.OpenMausBotMessageQueued {
			hasRequestedQueued = true
		}
		if delivery.Content != "" {
			t.Fatalf("page delivery query returned stored message text: %+v", delivery)
		}
	}
	if err != nil || len(listed) != 2 || !hasActiveHead || !hasRequestedQueued {
		t.Fatalf("page-scoped deliveries = %+v err=%v", listed, err)
	}
	if _, err := store.ReconcileOpenMausBotMessageAccepted(ctx, owner.ID, botID, conversationID,
		clientIDs[0], sendIDs[0], "runtime-message-0001", "synthetic page body "+clientIDs[0]); err != nil {
		t.Fatalf("accept terminal page fixture: %v", err)
	}
	active, err := store.ListOpenMausBotMessageDeliveriesForPage(ctx, owner.ID, botID, conversationID, nil)
	if err != nil || len(active) != 1 || active[0].ClientMessageID != clientIDs[1] || active[0].State != app.OpenMausBotMessageQueued || active[0].Content != "" {
		t.Fatalf("empty transcript page active outbox = %+v err=%v", active, err)
	}
	tooMany := make([]string, 201)
	if _, err := store.ListOpenMausBotMessageDeliveriesForPage(ctx, owner.ID, botID, conversationID, tooMany); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("oversized page send ID list error = %v", err)
	}
	other := createPreRetirementTestUser(t, store, 2, 2000, 4096)
	crossOwner, err := store.ListOpenMausBotMessageDeliveriesForPage(ctx, other.ID, botID, conversationID, []string{sendIDs[1]})
	if err != nil || len(crossOwner) != 0 {
		t.Fatalf("cross-owner page deliveries = %+v err=%v", crossOwner, err)
	}
}

func TestOpenMausBotMessageQueueHasBoundedConversationOutbox(t *testing.T) {
	store, _ := newTemporaryStore(t)
	ctx := context.Background()
	owner, botID, conversationID := createOpenMausBotMessageFixture(t, store)
	for index := 0; index < openMausBotMessageActiveDeliveryLimit; index++ {
		clientMessageID := fmt.Sprintf("client-queue-%04d", index)
		idempotencyKey := fmt.Sprintf("queue-request-%04d", index)
		content := "synthetic queued message"
		sendID := openMausBotMessageSendID(owner.ID, botID, conversationID, clientMessageID)
		hash := openMausBotMessageRequestHash(clientMessageID, idempotencyKey, content)
		if _, replayed, err := store.ReserveOpenMausBotMessage(ctx, owner.ID, botID, conversationID,
			clientMessageID, idempotencyKey, sendID, content, hash); err != nil || replayed {
			t.Fatalf("reserve bounded outbox item %d: replayed=%t err=%v", index, replayed, err)
		}
	}
	clientMessageID := "client-queue-overflow"
	idempotencyKey := "queue-request-overflow"
	content := "must not grow the outbox without bound"
	sendID := openMausBotMessageSendID(owner.ID, botID, conversationID, clientMessageID)
	hash := openMausBotMessageRequestHash(clientMessageID, idempotencyKey, content)
	if _, _, err := store.ReserveOpenMausBotMessage(ctx, owner.ID, botID, conversationID,
		clientMessageID, idempotencyKey, sendID, content, hash); domain.CodeOf(err) != domain.CodeQueueFull {
		t.Fatalf("outbox overflow error = %v", err)
	}
	active, err := store.ListOpenMausBotMessageDeliveriesForPage(ctx, owner.ID, botID, conversationID, nil)
	if err != nil || len(active) != openMausBotMessageActiveDeliveryLimit {
		t.Fatalf("bounded active outbox count = %d err=%v", len(active), err)
	}
}

func TestOpenMausBotMessageReconciliationRequiresExactIdentityAndIsIdempotent(t *testing.T) {
	store, _ := newTemporaryStore(t)
	ctx := context.Background()
	owner, botID, conversationID := createOpenMausBotMessageFixture(t, store)
	const clientMessageID = "client-reconcile-01"
	const idempotencyKey = "reconcile-request-01"
	const content = "synthetic accepted message"
	const runtimeMessageID = "runtime-message-0001"
	sendID := openMausBotMessageSendID(owner.ID, botID, conversationID, clientMessageID)
	requestHash := openMausBotMessageRequestHash(clientMessageID, idempotencyKey, content)
	if _, replayed, err := store.ReserveOpenMausBotMessage(ctx, owner.ID, botID, conversationID, clientMessageID,
		idempotencyKey, sendID, content, requestHash); err != nil || replayed {
		t.Fatalf("reserve reconciliation fixture: replayed=%t err=%v", replayed, err)
	}
	if _, err := store.SetOpenMausBotMessageState(ctx, owner.ID, botID, conversationID, clientMessageID,
		app.OpenMausBotMessageUnknown, "", ""); err != nil {
		t.Fatal(err)
	}
	queued, err := store.SetOpenMausBotMessageState(ctx, owner.ID, botID, conversationID, clientMessageID,
		app.OpenMausBotMessageQueued, "", "queue-item-0001")
	if err != nil || queued.State != app.OpenMausBotMessageQueued {
		t.Fatalf("set queued state: delivery=%+v err=%v", queued, err)
	}
	unmatched, err := store.ReconcileOpenMausBotMessageAccepted(ctx, owner.ID, botID, conversationID,
		clientMessageID, sendID, runtimeMessageID, "different transcript text")
	if err != nil || unmatched.State != app.OpenMausBotMessageQueued {
		t.Fatalf("mismatched transcript text changed delivery state: %+v err=%v", unmatched, err)
	}
	accepted, err := store.ReconcileOpenMausBotMessageAccepted(ctx, owner.ID, botID, conversationID,
		clientMessageID, sendID, runtimeMessageID, content)
	if err != nil || accepted.State != app.OpenMausBotMessageAccepted || accepted.Queued || accepted.RuntimeMessageID != runtimeMessageID || accepted.QueueID != "queue-item-0001" {
		t.Fatalf("reconciled queued delivery = %+v err=%v", accepted, err)
	}
	lateReceipt, err := store.SetOpenMausBotMessageState(ctx, owner.ID, botID, conversationID, clientMessageID,
		app.OpenMausBotMessageQueued, runtimeMessageID, "queue-item-0001")
	if err != nil || lateReceipt.State != app.OpenMausBotMessageAccepted || lateReceipt.RuntimeMessageID != runtimeMessageID {
		t.Fatalf("late queue receipt downgraded transcript acceptance: %+v err=%v", lateReceipt, err)
	}
	again, err := store.ReconcileOpenMausBotMessageAccepted(ctx, owner.ID, botID, conversationID,
		clientMessageID, sendID, runtimeMessageID, content)
	if err != nil || again.State != app.OpenMausBotMessageAccepted || again.RuntimeMessageID != runtimeMessageID {
		t.Fatalf("idempotent reconciliation = %+v err=%v", again, err)
	}
	lateFailure, err := store.SetOpenMausBotMessageState(ctx, owner.ID, botID, conversationID, clientMessageID,
		app.OpenMausBotMessageRejected, "", "")
	if err != nil || lateFailure.State != app.OpenMausBotMessageAccepted || lateFailure.RuntimeMessageID != runtimeMessageID {
		t.Fatalf("late failure downgraded transcript acceptance: %+v err=%v", lateFailure, err)
	}
	if _, err := store.ReconcileOpenMausBotMessageAccepted(ctx, owner.ID, botID, conversationID, clientMessageID,
		openMausBotMessageSendID(owner.ID, botID, conversationID, "another-client-id"), runtimeMessageID, content); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("mismatched send ID error = %v", err)
	}
	if _, err := store.ReconcileOpenMausBotMessageAccepted(ctx, owner.ID, botID, conversationID,
		clientMessageID, sendID, runtimeMessageID, "different accepted text"); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("accepted delivery accepted mismatched transcript text: %v", err)
	}
	other := createPreRetirementTestUser(t, store, 2, 2000, 4096)
	if _, err := store.ReconcileOpenMausBotMessageAccepted(ctx, other.ID, botID, conversationID,
		clientMessageID, sendID, runtimeMessageID, content); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("cross-owner reconciliation error = %v", err)
	}
}

func createOpenMausBotMessageFixture(t *testing.T, store *Store) (identity.User, string, string) {
	t.Helper()
	ctx := context.Background()
	owner := createPreRetirementTestUser(t, store, 2, 2000, 4096)
	const botID = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	conversationID, err := domain.NewConversationID()
	if err != nil {
		t.Fatal(err)
	}

	// Seed the already-active parent mappings directly so these tests isolate
	// message-delivery persistence from the separate Bot/conversation services.
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin message fixture: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO bot_profiles(id,owner_id,project_id,is_default,state,current_version)
VALUES ($1,$2,NULL,false,'active',1)`, botID, owner.ID); err != nil {
		t.Fatalf("insert fixture Bot profile: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO bot_profile_versions(bot_id,version,display_name,description,created_by)
VALUES ($1,1,'Synthetic messages','',$2)`, botID, owner.ID); err != nil {
		t.Fatalf("insert fixture Bot profile version: %v", err)
	}
	botHash := sha256.Sum256([]byte("synthetic OpenMausBot message test profile"))
	if _, err := tx.Exec(ctx, `INSERT INTO openmausbot_bot_mappings
(bot_id,owner_id,scope_key,upstream_bot_id,create_request_key,request_hash,state)
VALUES ($1,$2,'',$1,'message-test-bot-create',$3,'active')`, botID, owner.ID, botHash[:]); err != nil {
		t.Fatalf("insert fixture Bot mapping: %v", err)
	}
	conversationHash := sha256.Sum256([]byte("synthetic OpenMausBot message test conversation"))
	if _, err := tx.Exec(ctx, `INSERT INTO openmausbot_conversation_mappings
(conversation_id,owner_id,bot_id,scope_key,upstream_thread_id,create_request_key,request_hash,title,state)
VALUES ($1,$2,$3,'','thread_message_test_0001','message-test-conversation-create',$4,'Message test','active')`,
		conversationID, owner.ID, botID, conversationHash[:]); err != nil {
		t.Fatalf("insert fixture conversation mapping: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit message fixture: %v", err)
	}
	return owner, botID, conversationID
}

func openMausBotMessageRequestHash(clientMessageID, idempotencyKey, content string) []byte {
	payload, err := json.Marshal(struct {
		ClientMessageID string `json:"client_message_id"`
		IdempotencyKey  string `json:"idempotency_key"`
		Text            string `json:"text"`
	}{clientMessageID, idempotencyKey, content})
	if err != nil {
		panic(err)
	}
	digest := sha256.Sum256(payload)
	return digest[:]
}
