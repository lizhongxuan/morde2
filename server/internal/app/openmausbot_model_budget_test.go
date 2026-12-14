package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"morde/server/internal/domain"
)

type botOutputCapacityStore struct {
	*modelGatewayStoreTest
	ownerID string
	input   int64
	output  int64
}

func (s *botOutputCapacityStore) ReadModelAccountOutputCapacity(_ context.Context, owner string, input int64) (*int64, error) {
	s.ownerID, s.input = owner, input
	return &s.output, nil
}

func TestOpenMausBotModelOutputReservation(t *testing.T) {
	const owner = "u1234567"
	const bot = "bot_0123456789abcdef0123456789abcdef"
	for _, source := range []ModelCallSource{ModelCallOpenMausBot, ModelCallOpenMausBotRoutine} {
		t.Run(string(source), func(t *testing.T) {
			ctx := context.Background()
			call := ModelCall{Source: source, ModelID: "p1234567", CallID: "synthetic-model-001", OpenMausBotDefaultOutput: true,
				Request: ModelRequest{Input: []ModelInput{{Type: "message", Role: "user", Text: "hello"}}, MaxOutputTokens: MaxModelInteractiveOutputTokens}}
			if source == ModelCallOpenMausBot {
				caps := newOpenMausBotCapabilityServiceForTest(t)
				token, err := caps.Issue(ctx, owner, bot, bot, "c1234567", "thread_12345678", "morde_"+strings.Repeat("a", 64))
				if err != nil {
					t.Fatal(err)
				}
				capability, err := caps.Bind(ctx, token, "message_12345678", "execution_12345678")
				if err != nil {
					t.Fatal(err)
				}
				call.OpenMausBot = &capability
			} else {
				call.OpenMausBotRoutineCapability = &OpenMausBotRoutineModelCapability{
					TurnID: "00000000-0000-4000-8000-000000000001", OwnerID: owner, BotID: bot, RuntimeBotID: bot,
					RoutineID: "routine-main-01", RoutineRunID: "run-main-01", RuntimeConversationID: "thread_12345678",
					RuntimeExecutionID: "execution_12345678", Scope: OpenMausBotRoutineModelCapabilityScope, ExpiresAt: time.Now().Add(time.Minute)}
			}
			store := &botOutputCapacityStore{modelGatewayStoreTest: &modelGatewayStoreTest{}, output: 17}
			client := &modelGatewayClientTest{response: ModelResponse{Text: "done", StopReason: "stop",
				Usage: ModelUsage{Known: true, InputTokens: 3, OutputTokens: 4}}}
			capacity := 256
			service, err := NewModelGatewayService(store, &modelGatewayResolverTest{maxOutputTokens: &capacity}, client)
			if err != nil {
				t.Fatal(err)
			}
			// A stale preview never grants permission to dispatch.
			store.reserveErr = domain.NewError(domain.CodeQuotaExceeded, "synthetic concurrent reservation")
			if _, err := service.Complete(ctx, call); domain.CodeOf(err) != domain.CodeQuotaExceeded || client.calls != 0 || store.reserveN != 1 {
				t.Fatalf("locked reservation lost: calls=%d reservations=%d err=%v", client.calls, store.reserveN, err)
			}
			store.reserveErr = nil
			if _, err := service.Complete(ctx, call); err != nil {
				t.Fatal(err)
			}
			if store.ownerID != owner || store.input != modelRequestInputTokenReservation(call.Request) ||
				store.reservation.ReservedTokens != store.input+17 || store.reservation.Source != source ||
				client.calls != 1 || client.request.MaxOutputTokens != 17 || client.request.Endpoint.VerifiedMaxOutputTokens != capacity {
				t.Fatalf("owner=%s input=%d reservation=%d output=%d calls=%d", store.ownerID, store.input,
					store.reservation.ReservedTokens, client.request.MaxOutputTokens, client.calls)
			}
		})
	}
}
