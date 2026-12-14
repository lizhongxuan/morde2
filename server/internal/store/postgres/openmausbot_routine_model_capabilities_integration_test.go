package postgres

import (
	"context"
	"crypto/sha256"
	"testing"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

func TestPostgresOpenMausBotRoutineCapabilityBindsModelUsageToOwnerLedger(t *testing.T) {
	ctx := context.Background()
	store, _, reservation := modelUsageFixture(t)
	const botID = "bot_0123456789abcdef0123456789abcdef"
	botHash := sha256.Sum256([]byte("synthetic routine model Bot"))
	if _, _, err := store.ReserveOpenMausBot(ctx, reservation.OwnerID, botID, "routine-model-bot-001", botHash[:], "Routine Bot", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetOpenMausBotState(ctx, reservation.OwnerID, botID, app.OpenMausBotActive); err != nil {
		t.Fatal(err)
	}
	service, err := app.NewOpenMausBotRoutineModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	token, err := service.Issue(ctx, reservation.OwnerID, botID, botID, "routine-main-01", "run-main-01", "thread_12345678")
	if err != nil {
		t.Fatal(err)
	}
	capability, err := service.Bind(ctx, token, "execution_12345678")
	if err != nil {
		t.Fatal(err)
	}
	var storedDigest []byte
	if err := store.pool.QueryRow(ctx, `SELECT capability_digest FROM openmausbot_routine_model_turns WHERE id=$1::uuid`, capability.TurnID).
		Scan(&storedDigest); err != nil {
		t.Fatal(err)
	}
	wantDigest := sha256.Sum256([]byte(token))
	if string(storedDigest) != string(wantDigest[:]) {
		t.Fatal("routine capability table did not persist the bearer digest")
	}
	reservation.Source = app.ModelCallOpenMausBotRoutine
	reservation.Principal = identity.Principal{}
	reservation.CallID = "routine-model-call-001"
	reservation.OpenMausBotRoutineCapability = &capability
	if err := store.ReserveModelCall(ctx, reservation); err != nil {
		t.Fatalf("reserve routine model usage against the owner's model ledger: %v", err)
	}
	var source, ownerID, routineTurnID, messageTurnID string
	if err := store.pool.QueryRow(ctx, `SELECT source,owner_id,COALESCE(openmausbot_routine_turn_id::text,''),
COALESCE(openmausbot_turn_id::text,'') FROM model_call_ledger WHERE source='openmausbot_routine' AND call_id=$1`, reservation.CallID).
		Scan(&source, &ownerID, &routineTurnID, &messageTurnID); err != nil {
		t.Fatal(err)
	}
	if source != string(app.ModelCallOpenMausBotRoutine) || ownerID != reservation.OwnerID ||
		routineTurnID != capability.TurnID || messageTurnID != "" {
		t.Fatalf("routine model ledger attribution = source %q, owner %q, routine turn %q, message turn %q",
			source, ownerID, routineTurnID, messageTurnID)
	}
	if err := store.BeginModelCallDispatch(ctx, reservation); err != nil {
		t.Fatalf("valid routine model capability did not pass the final dispatch check: %v", err)
	}
	if err := service.Revoke(ctx, token); err != nil {
		t.Fatal(err)
	}
	if err := store.BeginModelCallDispatch(ctx, reservation); domain.CodeOf(err) != domain.CodeUnauthenticated {
		t.Fatalf("revoked routine capability dispatch = %v, want unauthenticated", err)
	}
}
