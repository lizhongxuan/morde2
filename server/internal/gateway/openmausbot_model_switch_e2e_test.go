package gateway

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

func TestManagedOpenMausBotInFlightModelSwitch(t *testing.T) {
	testManagedOpenMausBotPostgresModelGateway(t, managedBotScenario{switchInFlight: true})
}

type inFlightModelSwitch struct {
	started chan string
	release chan struct{}
}

func (m *inFlightModelSwitch) complete(ctx context.Context, request app.ModelRequest) (app.ModelResponse, error) {
	name := request.Endpoint.ModelID
	select {
	case m.started <- name:
	case <-ctx.Done():
		return app.ModelResponse{}, ctx.Err()
	}
	select {
	case <-m.release:
	case <-ctx.Done():
		return app.ModelResponse{}, ctx.Err()
	}
	if name == "synthetic-alternate" && request.MaxOutputTokens != 256 {
		return app.ModelResponse{}, fmt.Errorf("unexpected synthetic model output cap %d", request.MaxOutputTokens)
	}
	return app.ModelResponse{Text: "Reply from " + name, StopReason: "stop",
		Usage: app.ModelUsage{Known: true, InputTokens: 3, OutputTokens: 4}}, nil
}

func runManagedInFlightSwitch(t *testing.T, ctx context.Context, service *app.OpenMausBotService,
	manager *OpenMausBotManager, model *postgresSyntheticModel, principal identity.Principal,
	bot app.OpenMausBot, conversation app.OpenMausBotConversation, ciphertext []byte) {
	t.Helper()
	var once sync.Once
	release := func() { once.Do(func() { close(model.switching.release) }) }
	defer release()
	if _, err := model.pool.Exec(ctx, `INSERT INTO model_connections
(id,owner_id,name,base_url,model_name,api_key_cipher,capability_text,checked_at,
 max_output_tokens,max_output_override_tokens,max_output_source)
VALUES ('p7654321',$1,'alternate','https://model.example/v1','synthetic-alternate',$2,true,now(),256,256,'override')`,
		principal.UserID, ciphertext); err != nil {
		t.Fatal(err)
	}
	send := func(thread app.OpenMausBotConversation, key, expected string) string {
		t.Helper()
		delivery, _, err := service.SendConversationMessage(ctx, principal, app.SendOpenMausBotMessageCommand{
			BotID: bot.ID, ConversationID: thread.ID, ClientMessageID: key,
			IdempotencyKey: "key-" + key, Text: "Check selection for " + key})
		if err != nil || delivery.State != app.OpenMausBotMessageAccepted {
			t.Fatalf("send %s: state=%s err=%v", key, delivery.State, err)
		}
		select {
		case actual := <-model.switching.started:
			if actual != expected {
				t.Fatalf("%s used %s, want %s", key, actual, expected)
			}
		case <-time.After(15 * time.Second):
			t.Fatalf("no provider call for %s", key)
		}
		return delivery.SendID
	}
	wait := func(thread app.OpenMausBotConversation, name string) {
		t.Helper()
		deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := waitForManagedOpenMausBotReply(deadline, manager, principal.UserID, bot.RuntimeID, thread.RuntimeID, "Reply from "+name); err != nil {
			t.Fatalf("reply from %s: %v", name, err)
		}
	}
	first := send(conversation, "synthetic_switch_first", "synthetic-model")
	// The runtime rejects changes on the selected busy thread. A new idle
	// thread can change the default without rewriting an existing call.
	for range 2 {
		if err := service.SetBotModel(ctx, principal, bot.ID, "p7654321"); domain.CodeOf(err) != domain.CodeConflict {
			t.Fatalf("busy switch: %v", err)
		}
		snapshot, err := service.GetSettingsSummary(ctx, principal, bot.ID)
		if err != nil || snapshot.ModelID != "p1234567" {
			t.Fatalf("busy switch changed selection: selected=%s err=%v", snapshot.ModelID, err)
		}
	}
	next, _, err := service.CreateConversation(ctx, principal, app.CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Idle conversation", IdempotencyKey: "real-db-conversation-2"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"p7654321", "p1234567", "p7654321"} {
		if err := service.SetBotModel(ctx, principal, bot.ID, id); err != nil {
			t.Fatalf("switch to %s: %v", id, err)
		}
		snapshot, err := service.GetSettingsSummary(ctx, principal, bot.ID)
		if err != nil || snapshot.ModelID != id {
			t.Fatalf("after switch to %s: selected=%s err=%v", id, snapshot.ModelID, err)
		}
	}
	if err := manager.RotateBridgeCapability(principal.UserID); err != nil {
		t.Fatalf("rotate while the provider is blocked: %v", err)
	}
	var state, id string
	if err := model.pool.QueryRow(ctx, `SELECT state,model_id FROM model_call_ledger WHERE source='openmausbot'`).
		Scan(&state, &id); err != nil || state != "dispatched" || id != "p1234567" {
		t.Fatalf("original call during switches: state=%s model=%s err=%v", state, id, err)
	}
	release()
	wait(conversation, "synthetic-model")
	// A personal connection must not spend or require the platform balance.
	if _, err := model.pool.Exec(ctx, `UPDATE model_account_budgets SET token_limit=7 WHERE owner_id=$1`, principal.UserID); err != nil {
		t.Fatal(err)
	}
	second := send(next, "synthetic_switch_second", "synthetic-alternate")
	wait(next, "synthetic-alternate")
	var calls, matched, turns int
	err = model.pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (
 WHERE l.owner_id=$1 AND t.bot_id=$2 AND l.source='openmausbot'
 AND l.state='settled' AND l.input_tokens=3 AND l.output_tokens=4
 AND ((t.conversation_id=$3 AND t.send_id=$4 AND l.model_id='p1234567' AND NOT l.personal_model)
   OR (t.conversation_id=$6 AND t.send_id=$5 AND l.model_id='p7654321' AND l.personal_model))),
 count(DISTINCT t.id) FROM model_call_ledger l
 LEFT JOIN openmausbot_model_turns t ON t.id=l.openmausbot_turn_id AND t.owner_id=l.owner_id`,
		principal.UserID, bot.ID, conversation.ID, first, second, next.ID).Scan(&calls, &matched, &turns)
	if err != nil || calls != 2 || matched != 2 || turns != 2 {
		t.Fatalf("switch attribution: calls=%d matched=%d turns=%d err=%v", calls, matched, turns, err)
	}
	t.Log("two busy conflicts, three switches on an idle thread and live bridge rotation during the original blocked call; original shared and subsequent personal calls settled on separate turns with 3/4 tokens each")
}
