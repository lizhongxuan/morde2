package app

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
)

func TestOpenMausBotModelInterruptedStreamsAndReplay(t *testing.T) {
	ctx := context.Background()
	const bot = "bot_0123456789abcdef0123456789abcdef"
	caps := newOpenMausBotCapabilityServiceForTest(t)
	token, err := caps.Issue(ctx, "u1234567", bot, bot, "c1234567", "thread_12345678", "morde_"+strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	capability, err := caps.Bind(ctx, token, "message_12345678", "execution_12345678")
	if err != nil {
		t.Fatal(err)
	}
	call := ModelCall{Source: ModelCallOpenMausBot, ModelID: "p1234567", CallID: "synthetic-model-001", OpenMausBot: &capability,
		Request: ModelRequest{Input: []ModelInput{{Type: "message", Role: "user", Text: "hello"}}, MaxOutputTokens: 16}}
	usage := ModelUsage{Known: true, InputTokens: 3, OutputTokens: 4}
	for _, test := range []struct {
		name    string
		usage   ModelUsage
		failure error
		tools   []ModelToolCall
	}{
		{name: "partial stream with usage", usage: usage, failure: io.ErrUnexpectedEOF},
		{name: "partial stream without usage", failure: io.ErrUnexpectedEOF},
		{name: "invalid tool cannot be replayed", usage: usage, tools: []ModelToolCall{{Name: "undeclared", CallID: "one", Arguments: "{}"}}},
		{name: "over budget output", usage: ModelUsage{Known: true, InputTokens: 500000, OutputTokens: 12}},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := &modelGatewayStoreTest{}
			client := &modelGatewayClientTest{response: ModelResponse{Text: "partial", ToolCalls: test.tools, Usage: test.usage}, err: test.failure}
			service, err := NewModelGatewayService(store, &modelGatewayResolverTest{}, client)
			if err != nil {
				t.Fatal(err)
			}
			setTestModelResponseSealer(t, service)
			if result, err := service.Complete(ctx, call); err == nil || result.Text != "" {
				t.Fatal("released an incomplete or invalid response")
			}
			if store.settleN != 1 || store.settlement.Unknown == test.usage.Known || store.settlement.Usage != test.usage ||
				len(store.settlement.OpenMausBotResponse) != 0 {
				t.Fatal("incorrect settlement or recoverable partial result")
			}
		})
	}
	t.Run("sealed replay retains tool and usage but excludes reasoning", func(t *testing.T) {
		store := &replayModelStore{modelGatewayStoreTest: &modelGatewayStoreTest{}}
		call.Request.Tools = []ModelTool{{Name: "ask_user", Parameters: []byte(`{"type":"object"}`)}}
		client := &modelGatewayClientTest{response: ModelResponse{Text: "private synthetic text", Reasoning: "private reasoning", Usage: usage,
			ToolCalls: []ModelToolCall{{Name: "ask_user", CallID: "one", Arguments: "{}"}}}}
		service, err := NewModelGatewayService(store, &modelGatewayResolverTest{}, client)
		if err != nil {
			t.Fatal(err)
		}
		setTestModelResponseSealer(t, service)
		if _, err := service.Complete(ctx, call); err != nil {
			t.Fatal(err)
		}
		replayed, err := service.Complete(ctx, call)
		if err != nil || replayed.Text != client.response.Text || replayed.Usage != usage || replayed.Reasoning != "" ||
			len(replayed.ToolCalls) != 1 || replayed.ToolCalls[0].CallID != "one" || client.calls != 1 || store.settleN != 1 ||
			bytes.Contains(store.settlement.OpenMausBotResponse, []byte(client.response.Text)) {
			t.Fatalf("unexpected replay or extra model charge: %v", err)
		}
		call.CallID += "-other"
		if _, err := service.Complete(ctx, call); err == nil || client.calls != 1 {
			t.Fatal("replayed ciphertext across two different logical calls")
		}
	})
}

type replayModelStore struct{ *modelGatewayStoreTest }

func (s *replayModelStore) RecoverOpenMausBotModelResponse(context.Context, ModelCallReservation) ([]byte, error) {
	return s.settlement.OpenMausBotResponse, nil
}
