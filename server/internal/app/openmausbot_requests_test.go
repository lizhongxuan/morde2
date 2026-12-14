package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"morde/server/internal/domain"
)

type openMausBotRequestRuntimeStub struct {
	*openMausBotMessageRuntimeStub
	messagePages       []OpenMausBotRuntimeMessagePage
	messagePageCursors []string
	messagePageLimits  []int
	messagePageErr     error
	respondCalls       []openMausBotRespondCall
	respondReceipt     OpenMausBotRequestRuntimeReceipt
	respondUnknown     bool
	respondErr         error
	stopCalls          []openMausBotStopCall
	stopReceipt        OpenMausBotStopRuntimeReceipt
	stopUnknown        bool
	stopErr            error
}

type openMausBotRespondCall struct {
	OwnerID   string
	BotID     string
	ThreadID  string
	RequestID string
	Behavior  string
	Message   string
}

type openMausBotStopCall struct {
	OwnerID  string
	BotID    string
	ThreadID string
	SendID   string
}

func newOpenMausBotRequestRuntimeStub() *openMausBotRequestRuntimeStub {
	return &openMausBotRequestRuntimeStub{openMausBotMessageRuntimeStub: newOpenMausBotMessageRuntimeStub()}
}

func (r *openMausBotRequestRuntimeStub) ListOpenMausBotMessages(ctx context.Context, ownerID, botID, threadID, before string,
	limit int) (OpenMausBotRuntimeMessagePage, error) {
	r.messagePageCursors = append(r.messagePageCursors, before)
	r.messagePageLimits = append(r.messagePageLimits, limit)
	if r.messagePageErr != nil {
		return OpenMausBotRuntimeMessagePage{}, r.messagePageErr
	}
	if len(r.messagePages) == 0 {
		return r.openMausBotMessageRuntimeStub.ListOpenMausBotMessages(ctx, ownerID, botID, threadID, before, limit)
	}
	pageIndex := len(r.messagePageCursors) - 1
	if pageIndex >= len(r.messagePages) {
		return OpenMausBotRuntimeMessagePage{}, errors.New("unexpected request history page")
	}
	return r.messagePages[pageIndex], nil
}

func (r *openMausBotRequestRuntimeStub) RespondOpenMausBotRequest(_ context.Context, ownerID, botID, threadID, requestID, behavior,
	message string) (OpenMausBotRequestRuntimeReceipt, bool, error) {
	r.respondCalls = append(r.respondCalls, openMausBotRespondCall{OwnerID: ownerID, BotID: botID, ThreadID: threadID,
		RequestID: requestID, Behavior: behavior, Message: message})
	return r.respondReceipt, r.respondUnknown, r.respondErr
}

func (r *openMausBotRequestRuntimeStub) StopOpenMausBotTurn(_ context.Context, ownerID, botID, threadID, sendID string) (
	OpenMausBotStopRuntimeReceipt, bool, error) {
	r.stopCalls = append(r.stopCalls, openMausBotStopCall{OwnerID: ownerID, BotID: botID, ThreadID: threadID, SendID: sendID})
	return r.stopReceipt, r.stopUnknown, r.stopErr
}

func newOpenMausBotRequestServiceForTest(t *testing.T) (*OpenMausBotService, *openMausBotMessageStoreStub,
	*openMausBotRequestRuntimeStub, string, string) {
	t.Helper()
	store := newOpenMausBotMessageStoreStub()
	runtime := newOpenMausBotRequestRuntimeStub()
	service, err := NewOpenMausBotServiceWithModelCapabilities(store, runtime, newOpenMausBotCapabilityServiceForTest(t))
	if err != nil {
		t.Fatal(err)
	}
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(context.Background(), principal, CreateOpenMausBotCommand{Name: "Test Bot", IdempotencyKey: "request-bot-create-1"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(context.Background(), principal, CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Request thread", IdempotencyKey: "request-thread-create-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	return service, store, runtime, bot.ID, conversation.ID
}

func addOpenMausBotRequestCard(t *testing.T, runtime *openMausBotRequestRuntimeStub, card map[string]any) {
	t.Helper()
	messageID := fmt.Sprintf("message_request_%02d", len(runtime.messages))
	runtime.messages = append(runtime.messages, openMausBotRequestMessage(t, messageID, card))
}

func openMausBotRequestMessage(t *testing.T, messageID string, card map[string]any) OpenMausBotRuntimeMessage {
	t.Helper()
	message := map[string]any{"id": messageID, "role": "user", "kind": "text", "text": "context"}
	if card != nil {
		message["role"] = "bot"
		message["kind"] = "options"
		message["card"] = card
	}
	payload, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	return OpenMausBotRuntimeMessage{Payload: payload}
}

func TestOpenMausBotGetRequestFindsCardsBeyondInitialMessagePage(t *testing.T) {
	service, _, runtime, botID, conversationID := newOpenMausBotRequestServiceForTest(t)
	targetID := "older_request_123"
	newestPage := make([]OpenMausBotRuntimeMessage, openMausBotRequestMessagePageSize)
	for index := range newestPage {
		newestPage[index] = openMausBotRequestMessage(t, fmt.Sprintf("message_%08d", index+1), nil)
	}
	runtime.messagePages = []OpenMausBotRuntimeMessagePage{
		{Items: newestPage, HasMore: true},
		{Items: []OpenMausBotRuntimeMessage{openMausBotRequestMessage(t, "message_older_1", map[string]any{
			"requestId": targetID, "requestType": "question", "title": "Older question", "subtitle": "Choose a direction",
		})}},
	}

	request, err := service.GetConversationRequest(context.Background(), openMausBotTestPrincipal("u1234567"), botID, conversationID, targetID)
	if err != nil || request.RequestID != targetID || request.MessageID != "message_older_1" || request.Title != "Older question" {
		t.Fatalf("older request = %+v err=%v", request, err)
	}
	if len(runtime.messagePageCursors) != 2 || runtime.messagePageCursors[0] != "" || runtime.messagePageCursors[1] != "message_00000001" {
		t.Fatalf("history cursors = %#v", runtime.messagePageCursors)
	}
	if len(runtime.messagePageLimits) != 2 || runtime.messagePageLimits[0] != openMausBotRequestMessagePageSize || runtime.messagePageLimits[1] != openMausBotRequestMessagePageSize {
		t.Fatalf("history limits = %#v", runtime.messagePageLimits)
	}
}

func TestOpenMausBotGetRequestDistinguishesIncompleteHistoryFromMissingRequest(t *testing.T) {
	t.Run("bounded lookup is incomplete", func(t *testing.T) {
		service, _, runtime, botID, conversationID := newOpenMausBotRequestServiceForTest(t)
		for pageIndex := 0; pageIndex < openMausBotRequestLookupMaxPageCount; pageIndex++ {
			runtime.messagePages = append(runtime.messagePages, OpenMausBotRuntimeMessagePage{
				Items:   []OpenMausBotRuntimeMessage{openMausBotRequestMessage(t, fmt.Sprintf("message_page_%02d", pageIndex), nil)},
				HasMore: true,
			})
		}
		_, err := service.GetConversationRequest(context.Background(), openMausBotTestPrincipal("u1234567"), botID, conversationID, "missing_request_1")
		if domain.CodeOf(err) != domain.CodeHostNotReady {
			t.Fatalf("incomplete history error = %v", err)
		}
		if len(runtime.messagePageCursors) != openMausBotRequestLookupMaxPageCount {
			t.Fatalf("bounded lookup made %d page reads", len(runtime.messagePageCursors))
		}
	})

	t.Run("missing after complete history is not found", func(t *testing.T) {
		service, _, runtime, botID, conversationID := newOpenMausBotRequestServiceForTest(t)
		runtime.messagePages = []OpenMausBotRuntimeMessagePage{{Items: []OpenMausBotRuntimeMessage{
			openMausBotRequestMessage(t, "message_latest_1", nil),
		}}}
		_, err := service.GetConversationRequest(context.Background(), openMausBotTestPrincipal("u1234567"), botID, conversationID, "missing_request_2")
		if domain.CodeOf(err) != domain.CodeNotFound {
			t.Fatalf("complete history missing request error = %v", err)
		}
	})
}

func TestOpenMausBotRequestProjectionAllowsOnlyBasicPermissionAndQuestionCards(t *testing.T) {
	tests := []struct {
		name     string
		card     map[string]any
		kind     OpenMausBotRequestKind
		state    OpenMausBotRequestState
		readOnly bool
	}{
		{name: "permission", card: map[string]any{"requestId": "request_12345678", "requestType": "permission", "title": "Run command?", "subtitle": "git status", "options": []string{"Allow", "Deny"}, "tool": "Bash"}, kind: OpenMausBotRequestPermission, state: OpenMausBotRequestPending},
		{name: "free text question", card: map[string]any{"requestId": "request_12345678", "requestType": "question", "title": "Which branch?", "subtitle": "Choose the target branch", "options": []string{"main", "release"}}, kind: OpenMausBotRequestQuestion, state: OpenMausBotRequestPending},
		{name: "structured question", card: map[string]any{"requestId": "request_12345678", "requestType": "question", "title": "Choose", "subtitle": "Select one", "questionRequest": map[string]any{"questions": []string{"branch"}}}, kind: OpenMausBotRequestUnknown, state: OpenMausBotRequestReadOnly, readOnly: true},
		{name: "special routine request", card: map[string]any{"requestId": "request_12345678", "requestType": "permission", "title": "Run routine?", "subtitle": "Routine setup", "tool": "routine", "routineRequest": map[string]any{"id": "routine_1"}}, kind: OpenMausBotRequestUnknown, state: OpenMausBotRequestReadOnly, readOnly: true},
		{name: "extra permission protocol key", card: map[string]any{"requestId": "request_12345678", "requestType": "permission", "title": "Run?", "subtitle": "command", "tool": "Bash", "outsideWrite": map[string]any{"path": "/tmp/file"}}, kind: OpenMausBotRequestUnknown, state: OpenMausBotRequestReadOnly, readOnly: true},
		{name: "settled permission", card: map[string]any{"requestId": "request_12345678", "requestType": "permission", "title": "Run command?", "subtitle": "git status", "tool": "Bash", "answered": "deny"}, kind: OpenMausBotRequestPermission, state: OpenMausBotRequestSettled},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			payload, err := json.Marshal(map[string]any{"id": "message_12345678", "role": "bot", "kind": "options", "card": test.card})
			if err != nil {
				t.Fatal(err)
			}
			request, found, err := projectOpenMausBotRequest(payload, "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "c1234567")
			if err != nil || !found || request.Kind != test.kind || request.State != test.state {
				t.Fatalf("projected request = %+v found=%t err=%v", request, found, err)
			}
			if (request.State == OpenMausBotRequestReadOnly) != test.readOnly {
				t.Fatalf("read-only state = %q, want readOnly=%t", request.State, test.readOnly)
			}
		})
	}
}

func TestOpenMausBotRequestQuestionProtocol(t *testing.T) {
	for _, sample := range []struct {
		name, form, held string
		supported        bool
	}{
		{"custom", `{"version":1,"questions":[{"question":"Choose","options":[{"label":"A","description":"First"}]}]}`, "false", true},
		{"fixed", `{"version":1,"questions":[{"question":"Choose","options":[],"custom":false}]}`, "false", false},
		{"multiple", `{"version":1,"questions":[{"question":"Choose","options":[],"multiSelect":true}]}`, "false", false},
		{"batch", `{"version":1,"questions":[{"question":"A","options":[]},{"question":"B","options":[]}]}`, "false", false},
		{"future", `{"version":2,"questions":[{"question":"Choose","options":[]}]}`, "false", false},
		{"held", `{"version":1,"questions":[{"question":"Choose","options":[]}]}`, "true", false},
		{"invalid", `{"version":1,"questions":[{"question":"Choose","options":[]}]}`, "null", false},
	} {
		t.Run(sample.name, func(t *testing.T) {
			raw := `{"id":"message_12345678","role":"bot","kind":"options","card":{"title":"Question","requestId":"request_12345678",` +
				`"requestType":"question","held":` + sample.held + `,"questionRequest":` + sample.form + `}}`
			card, ok, err := projectOpenMausBotRequest(json.RawMessage(raw), "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "c1234567")
			if err != nil || !ok || (card.State == OpenMausBotRequestPending) != sample.supported {
				t.Fatalf("invalid question state: %+v %v", card, err)
			}
			if sample.supported && (card.Summary != "Choose\nA · First" || len(card.Options) != 1 || card.Options[0] != "A") {
				t.Fatalf("lost question details: %+v", card)
			}
		})
	}
}

func TestOpenMausBotRequestResponseScopesAndReconcilesUnknownOutcome(t *testing.T) {
	service, _, runtime, botID, conversationID := newOpenMausBotRequestServiceForTest(t)
	addOpenMausBotRequestCard(t, runtime, map[string]any{"requestId": "request_12345678", "requestType": "permission", "title": "Run?", "subtitle": "git status", "options": []string{"Allow", "Deny"}, "tool": "Bash"})
	principal := openMausBotTestPrincipal("u1234567")
	runtime.respondUnknown = true
	card, err := service.GetConversationRequest(context.Background(), principal, botID, conversationID, "request_12345678")
	if err != nil {
		t.Fatal(err)
	}
	changed := card
	changed.Summary = "different target"
	for _, stale := range []string{"", changed.Revision(principal.UserID), card.Revision("u7654321")} {
		if _, err := service.RespondConversationRequest(context.Background(), principal, botID, conversationID,
			card.RequestID, stale, "allow", ""); domain.CodeOf(err) != domain.CodeConflict || len(runtime.respondCalls) != 0 {
			t.Fatalf("stale approval reached runtime or returned wrong error: %v", err)
		}
	}
	result, err := service.RespondConversationRequest(context.Background(), principal, botID, conversationID, "request_12345678", card.Revision(principal.UserID), "allow", "")
	if err != nil || result.State != "unknown" || len(runtime.respondCalls) != 1 {
		t.Fatalf("unknown response = %+v calls=%d err=%v", result, len(runtime.respondCalls), err)
	}
	call := runtime.respondCalls[0]
	if call.OwnerID != principal.UserID || call.BotID != botID || call.ThreadID == "" || call.RequestID != "request_12345678" || call.Behavior != "allow" || call.Message != "" {
		t.Fatalf("runtime response call = %+v", call)
	}
	if _, err := service.RespondConversationRequest(context.Background(), openMausBotTestPrincipal("u7654321"), botID,
		conversationID, "request_12345678", card.Revision(principal.UserID), "allow", ""); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("cross-owner response error = %v", err)
	}
	if len(runtime.respondCalls) != 1 {
		t.Fatalf("cross-owner request reached runtime: calls=%d", len(runtime.respondCalls))
	}
}

func TestOpenMausBotRequestResponseRejectsUnsupportedAndSettledCards(t *testing.T) {
	service, _, runtime, botID, conversationID := newOpenMausBotRequestServiceForTest(t)
	principal := openMausBotTestPrincipal("u1234567")
	addOpenMausBotRequestCard(t, runtime, map[string]any{"requestId": "special_12345678", "requestType": "permission", "title": "Install?", "subtitle": "Install an extension", "tool": "extension", "routineRequest": map[string]any{"id": "r1"}})
	if _, err := service.RespondConversationRequest(context.Background(), principal, botID, conversationID, "special_12345678", "", "allow", ""); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("special request response error = %v", err)
	}
	addOpenMausBotRequestCard(t, runtime, map[string]any{"requestId": "settled_12345678", "requestType": "permission", "title": "Run?", "subtitle": "git status", "tool": "Bash", "answered": "allow"})
	if _, err := service.RespondConversationRequest(context.Background(), principal, botID, conversationID, "settled_12345678", "", "deny", ""); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("settled request response error = %v", err)
	}
	if len(runtime.respondCalls) != 0 {
		t.Fatalf("unsupported/settled card was forwarded: calls=%d", len(runtime.respondCalls))
	}
}

func TestOpenMausBotQuestionAnswerAndUnknownActionOutcome(t *testing.T) {
	service, _, runtime, botID, conversationID := newOpenMausBotRequestServiceForTest(t)
	addOpenMausBotRequestCard(t, runtime, map[string]any{"requestId": "question_12345678", "requestType": "question", "title": "Which branch?", "subtitle": "Pick a branch"})
	principal := openMausBotTestPrincipal("u1234567")
	runtime.respondErr = &OpenMausBotUnknownActionOutcomeError{Err: errors.New("connection reset")}
	card, err := service.GetConversationRequest(context.Background(), principal, botID, conversationID, "question_12345678")
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.RespondConversationRequest(context.Background(), principal, botID, conversationID, "question_12345678", card.Revision(principal.UserID), "answer", "  release  ")
	if err != nil || result.State != "unknown" || len(runtime.respondCalls) != 1 || runtime.respondCalls[0].Message != "release" {
		t.Fatalf("question answer result=%+v calls=%+v err=%v", result, runtime.respondCalls, err)
	}
	if _, err := service.RespondConversationRequest(context.Background(), principal, botID, conversationID, "question_12345678", card.Revision(principal.UserID), "allow", ""); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("invalid question behavior error = %v", err)
	}
}

func TestOpenMausBotStopUsesOwnerScopedMordeMessageMapping(t *testing.T) {
	service, _, runtime, botID, conversationID := newOpenMausBotRequestServiceForTest(t)
	resourceCapabilities, err := NewOpenMausBotResourceCapabilityService(newOpenMausBotResourceCapabilityStoreStub())
	if err != nil {
		t.Fatal(err)
	}
	service.resourceCapabilities = resourceCapabilities
	principal := openMausBotTestPrincipal("u1234567")
	delivery, _, err := service.SendConversationMessage(context.Background(), principal, SendOpenMausBotMessageCommand{
		BotID: botID, ConversationID: conversationID, ClientMessageID: "client_12345678", IdempotencyKey: "stop-message-key-1", Text: "long task",
	})
	if err != nil {
		t.Fatal(err)
	}
	capabilities := service.modelCapabilities
	modelCapability := runtime.modelCapability
	if len(runtime.resourceCapabilities) != 1 {
		t.Fatalf("resource capabilities sent before stop = %d, want 1", len(runtime.resourceCapabilities))
	}
	resourceCapability := runtime.resourceCapabilities[0]
	runtime.stopReceipt = OpenMausBotStopRuntimeReceipt{Stopped: true}
	result, err := service.StopConversationMessage(context.Background(), principal, botID, conversationID, "client_12345678")
	if err != nil || result.State != "stop_requested" || len(runtime.stopCalls) != 1 {
		t.Fatalf("stop result=%+v calls=%+v err=%v", result, runtime.stopCalls, err)
	}
	call := runtime.stopCalls[0]
	if call.OwnerID != principal.UserID || call.BotID != botID || call.ThreadID == "" || call.SendID != delivery.SendID {
		t.Fatalf("stop runtime mapping = %+v delivery=%+v", call, delivery)
	}
	if _, err := capabilities.Verify(context.Background(), modelCapability); err == nil {
		t.Fatal("stopped turn capability remained valid")
	}
	if _, err := resourceCapabilities.Verify(context.Background(), resourceCapability); err == nil {
		t.Fatal("stopped turn resource capability remained valid")
	}
	if _, err := service.StopConversationMessage(context.Background(), openMausBotTestPrincipal("u7654321"), botID, conversationID, "client_12345678"); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("cross-owner stop error = %v", err)
	}
	if _, err := service.StopConversationMessage(context.Background(), principal, botID, conversationID, "missing_123456"); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("unmapped message stop error = %v", err)
	}
	if len(runtime.stopCalls) != 1 {
		t.Fatalf("foreign or unmapped stop reached runtime: calls=%d", len(runtime.stopCalls))
	}
}

func TestOpenMausBotStopUnknownOutcomeDoesNotClaimCompletion(t *testing.T) {
	service, _, runtime, botID, conversationID := newOpenMausBotRequestServiceForTest(t)
	principal := openMausBotTestPrincipal("u1234567")
	_, _, err := service.SendConversationMessage(context.Background(), principal, SendOpenMausBotMessageCommand{
		BotID: botID, ConversationID: conversationID, ClientMessageID: "client_87654321", IdempotencyKey: "stop-message-key-2", Text: "long task",
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime.stopUnknown = true
	result, err := service.StopConversationMessage(context.Background(), principal, botID, conversationID, "client_87654321")
	if err != nil || result.State != "unknown" {
		t.Fatalf("unknown stop = %+v err=%v", result, err)
	}
	if result.State == "stopped" || result.State == "completed" {
		t.Fatalf("unknown stop incorrectly reported completion: %+v", result)
	}
}
