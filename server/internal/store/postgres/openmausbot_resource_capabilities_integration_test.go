package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"morde/server/internal/app"
)

func TestPostgresOpenMausBotResourceCapabilitiesBindDirectAndQueuedTurns(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store, pool := newTemporaryStore(t) // full Goose migration chain, including 00364
	owner, botID, conversationID := createOpenMausBotMessageFixture(t, store)
	const runtimeThread = "thread_message_test_0001"
	modelCaps, err := app.NewOpenMausBotModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	resourceCaps, err := app.NewOpenMausBotResourceCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	newDelivery := func(id string) app.OpenMausBotMessageDelivery {
		t.Helper()
		key := "resource-idem-" + id
		sendID := openMausBotMessageSendID(owner.ID, botID, conversationID, id)
		payload, _ := json.Marshal(map[string]string{"client_message_id": id, "idempotency_key": key, "text": "synthetic"})
		hash := sha256.Sum256(payload)
		delivery, _, err := store.ReserveOpenMausBotMessage(ctx, owner.ID, botID, conversationID, id, key, sendID, "synthetic", hash[:])
		if err != nil {
			t.Fatal(err)
		}
		return delivery
	}

	// Direct-send path: the model token is bound to the current delivery; the
	// separate resource token stores only a digest and is unusable before Bind.
	direct := newDelivery("resource-direct-001")
	modelToken, err := modelCaps.Issue(ctx, owner.ID, botID, botID, conversationID, runtimeThread, direct.SendID)
	if err != nil {
		t.Fatal(err)
	}
	resourceToken, err := resourceCaps.IssueForSend(ctx, direct, modelToken, botID, runtimeThread)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resourceCaps.Verify(ctx, resourceToken); err == nil {
		t.Fatal("unbound runtime execution was accepted")
	}
	if _, err := modelCaps.Bind(ctx, modelToken, "message_resource_001", "execution_resource_001"); err != nil {
		t.Fatal(err)
	}
	verified, err := resourceCaps.Verify(ctx, resourceToken)
	if err != nil || verified.OwnerID != owner.ID || verified.SendID != direct.SendID || verified.RuntimeExecutionID != "execution_resource_001" {
		t.Fatalf("direct resource authorization binding = %+v, %v", verified, err)
	}
	var storedDigest []byte
	if err := pool.QueryRow(ctx, `SELECT capability_digest FROM openmausbot_resource_turn_capabilities WHERE model_turn_id=$1::uuid`, verified.ModelTurnID).Scan(&storedDigest); err != nil {
		t.Fatal(err)
	}
	wantDigest := sha256.Sum256([]byte(resourceToken))
	if string(storedDigest) != string(wantDigest[:]) || strings.Contains(string(storedDigest), resourceToken) {
		t.Fatal("database did not persist only the resource-token digest")
	}

	// Current mapping changes invalidate a previously issued bearer.
	if _, err := pool.Exec(ctx, `UPDATE openmausbot_conversation_mappings SET upstream_thread_id='thread_replaced_0001' WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3`, owner.ID, botID, conversationID); err != nil {
		t.Fatal(err)
	}
	if _, err := resourceCaps.Verify(ctx, resourceToken); err == nil {
		t.Fatal("changed runtime thread mapping remained authorized")
	}
	if _, err := pool.Exec(ctx, `UPDATE openmausbot_conversation_mappings SET upstream_thread_id=$4 WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3`, owner.ID, botID, conversationID, runtimeThread); err != nil {
		t.Fatal(err)
	}

	// Concurrent reads may race with revocation, but no read after the revoke
	// transaction can succeed.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _ = resourceCaps.Verify(ctx, resourceToken) }()
	}
	if err := resourceCaps.RevokeSend(ctx, owner.ID, botID, conversationID, direct.SendID); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if _, err := resourceCaps.Verify(ctx, resourceToken); err == nil {
		t.Fatal("revoked capability remained authorized")
	}
	if _, err := store.SetOpenMausBotMessageState(ctx, owner.ID, botID, conversationID, "resource-direct-001", app.OpenMausBotMessageAccepted, "runtime_message_001", ""); err != nil {
		t.Fatal(err)
	}

	// Queued path: issuance requires the real claim lease, then binds to the
	// same model turn before the runtime accepts the execution.
	queued := newDelivery("resource-queued-001")
	if _, err := pool.Exec(ctx, `UPDATE openmausbot_message_deliveries SET state='queued',queued=true,dispatch_state='pending',next_dispatch_at=clock_timestamp() WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND send_id=$4`, owner.ID, botID, conversationID, queued.SendID); err != nil {
		t.Fatal(err)
	}
	claim, found, err := store.ClaimNextOpenMausBotMessage(ctx, strings.Repeat("b", 64), 90*time.Second)
	if err != nil || !found || claim.Delivery.SendID != queued.SendID {
		t.Fatalf("claim queued message = %v %+v", err, claim)
	}
	queuedModelToken, err := modelCaps.IssueForDispatch(ctx, claim, botID, runtimeThread)
	if err != nil {
		t.Fatal(err)
	}
	queuedResourceToken, err := resourceCaps.IssueForDispatch(ctx, claim, queuedModelToken, botID, runtimeThread)
	if err != nil {
		t.Fatal(err)
	}
	if begun, err := store.BeginOpenMausBotMessageDispatch(ctx, claim); err != nil || !begun {
		t.Fatalf("begin queued dispatch = %v, %v", begun, err)
	}
	if _, err := modelCaps.Bind(ctx, queuedModelToken, "message_resource_002", "execution_resource_002"); err != nil {
		t.Fatal(err)
	}
	if got, err := resourceCaps.Verify(ctx, queuedResourceToken); err != nil || got.SendID != queued.SendID {
		t.Fatalf("queued capability verify = %+v, %v", got, err)
	}
	queuedDigest := sha256.Sum256([]byte(queuedResourceToken))
	if _, err := pool.Exec(ctx, `UPDATE openmausbot_resource_turn_capabilities SET created_at=clock_timestamp()-interval '2 minutes',expires_at=clock_timestamp()-interval '1 minute' WHERE capability_digest=$1`, queuedDigest[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := resourceCaps.Verify(ctx, queuedResourceToken); err == nil {
		t.Fatal("expired capability remained authorized")
	}
	if _, err := pool.Exec(ctx, `UPDATE openmausbot_resource_turn_capabilities SET created_at=clock_timestamp()-interval '1 minute',expires_at=clock_timestamp()+interval '1 minute' WHERE capability_digest=$1`, queuedDigest[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE openmausbot_message_deliveries SET stop_requested_at=clock_timestamp() WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND send_id=$4`, owner.ID, botID, conversationID, queued.SendID); err != nil {
		t.Fatal(err)
	}
	if _, err := resourceCaps.Verify(ctx, queuedResourceToken); err == nil {
		t.Fatal("stopped message resource capability remained authorized")
	}
	if _, err := pool.Exec(ctx, `UPDATE openmausbot_message_deliveries SET stop_requested_at=NULL WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND send_id=$4`, owner.ID, botID, conversationID, queued.SendID); err != nil {
		t.Fatal(err)
	}
	if err := modelCaps.RevokeSend(ctx, owner.ID, botID, conversationID, queued.SendID); err != nil {
		t.Fatal(err)
	}
	if _, err := resourceCaps.Verify(ctx, queuedResourceToken); err == nil {
		t.Fatal("resource capability remained authorized after model turn revocation")
	}
}
