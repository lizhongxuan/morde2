package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type openMausBotBusinessServiceStub struct {
	values         map[string]app.OpenMausBot
	conversations  map[string]app.OpenMausBotConversation
	messages       map[string]app.OpenMausBotMessageDelivery
	messageTexts   map[string]string
	listRequests   []app.PageRequest
	listNextCursor string
	sendCalls      int
	sendErr        error
}

func (s *openMausBotBusinessServiceStub) ListPage(_ context.Context, principal identity.Principal, request app.PageRequest) (app.OpenMausBotPage, error) {
	s.listRequests = append(s.listRequests, request)
	result := make([]app.OpenMausBot, 0)
	for _, value := range s.values {
		if value.OwnerID == principal.UserID && value.State == app.OpenMausBotActive {
			result = append(result, value)
		}
	}
	return app.OpenMausBotPage{Items: result, NextCursor: s.listNextCursor}, nil
}

func (s *openMausBotBusinessServiceStub) Create(_ context.Context, principal identity.Principal, command app.CreateOpenMausBotCommand) (app.OpenMausBot, bool, error) {
	if command.IdempotencyKey == "" {
		return app.OpenMausBot{}, false, domain.InvalidArgument("idempotency_key", "idempotency key is required")
	}
	value := app.OpenMausBot{ID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", OwnerID: principal.UserID,
		RuntimeID: "runtime-private", Name: command.Name, Description: command.Description, State: app.OpenMausBotActive}
	s.values[principal.UserID+"/"+value.ID] = value
	return value, false, nil
}

func (s *openMausBotBusinessServiceStub) Get(_ context.Context, principal identity.Principal, id string) (app.OpenMausBot, error) {
	value, found := s.values[principal.UserID+"/"+id]
	if !found {
		return app.OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	return value, nil
}

func (s *openMausBotBusinessServiceStub) Patch(_ context.Context, principal identity.Principal, command app.PatchOpenMausBotCommand) (app.OpenMausBot, error) {
	value, found := s.values[principal.UserID+"/"+command.ID]
	if !found {
		return app.OpenMausBot{}, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	if command.Name != nil {
		value.Name = *command.Name
	}
	if command.Description != nil {
		value.Description = *command.Description
	}
	s.values[principal.UserID+"/"+command.ID] = value
	return value, nil
}

func (s *openMausBotBusinessServiceStub) Delete(_ context.Context, principal identity.Principal, id, confirmation string) error {
	if confirmation != id {
		return domain.InvalidArgument("confirmation", "confirmation must match Bot ID")
	}
	key := principal.UserID + "/" + id
	if _, found := s.values[key]; !found {
		return domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	delete(s.values, key)
	return nil
}

func (s *openMausBotBusinessServiceStub) CreateConversation(_ context.Context, principal identity.Principal, command app.CreateOpenMausBotConversationCommand) (app.OpenMausBotConversation, bool, error) {
	if _, found := s.values[principal.UserID+"/"+command.BotID]; !found || command.IdempotencyKey == "" {
		return app.OpenMausBotConversation{}, false, domain.NewError(domain.CodeNotFound, "Bot not found")
	}
	if s.conversations == nil {
		s.conversations = make(map[string]app.OpenMausBotConversation)
	}
	value := app.OpenMausBotConversation{ID: "c1234567", OwnerID: principal.UserID, BotID: command.BotID,
		Title: command.Title, State: app.OpenMausBotConversationActive, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	s.conversations[principal.UserID+"/"+command.BotID+"/"+value.ID] = value
	return value, false, nil
}

func (s *openMausBotBusinessServiceStub) ListConversations(_ context.Context, principal identity.Principal, botID string) ([]app.OpenMausBotConversation, error) {
	values := make([]app.OpenMausBotConversation, 0)
	for _, value := range s.conversations {
		if value.OwnerID == principal.UserID && value.BotID == botID {
			values = append(values, value)
		}
	}
	return values, nil
}

func (s *openMausBotBusinessServiceStub) GetConversation(_ context.Context, principal identity.Principal, botID, id string) (app.OpenMausBotConversation, error) {
	value, found := s.conversations[principal.UserID+"/"+botID+"/"+id]
	if !found {
		return app.OpenMausBotConversation{}, domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	return value, nil
}

func (s *openMausBotBusinessServiceStub) PatchConversation(_ context.Context, principal identity.Principal, command app.PatchOpenMausBotConversationCommand) (app.OpenMausBotConversation, error) {
	key := principal.UserID + "/" + command.BotID + "/" + command.ConversationID
	value, found := s.conversations[key]
	if !found {
		return app.OpenMausBotConversation{}, domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	value.Title = command.Title
	s.conversations[key] = value
	return value, nil
}

func (s *openMausBotBusinessServiceStub) DeleteConversation(_ context.Context, principal identity.Principal, botID, id, confirmation string) error {
	if confirmation != id {
		return domain.InvalidArgument("confirmation", "confirmation must match conversation ID")
	}
	key := principal.UserID + "/" + botID + "/" + id
	if _, found := s.conversations[key]; !found {
		return domain.NewError(domain.CodeNotFound, "conversation not found")
	}
	delete(s.conversations, key)
	return nil
}

func (s *openMausBotBusinessServiceStub) ListConversationMessages(_ context.Context, principal identity.Principal, botID, conversationID, _ string, _ int) (app.OpenMausBotConversationMessagePage, error) {
	if _, err := s.GetConversation(context.Background(), principal, botID, conversationID); err != nil {
		return app.OpenMausBotConversationMessagePage{}, err
	}
	items := make([]json.RawMessage, 0)
	for _, delivery := range s.messages {
		if delivery.OwnerID == principal.UserID && delivery.BotID == botID && delivery.ConversationID == conversationID {
			payload, _ := json.Marshal(map[string]any{"id": "upstream-message-1", "role": "user", "kind": "text", "text": s.messageTexts[delivery.ClientMessageID], "client_message_id": delivery.ClientMessageID})
			items = append(items, payload)
		}
	}
	deliveries := make([]app.OpenMausBotMessageDelivery, 0, len(items))
	for _, delivery := range s.messages {
		if delivery.OwnerID == principal.UserID && delivery.BotID == botID && delivery.ConversationID == conversationID {
			deliveries = append(deliveries, delivery)
		}
	}
	leaf := "upstream-message-1"
	activeClientMessageID := "mabc1234"
	return app.OpenMausBotConversationMessagePage{Items: items, Deliveries: deliveries, HasMore: false, ActiveLeafID: &leaf,
		ActiveClientMessageID: &activeClientMessageID}, nil
}

func (s *openMausBotBusinessServiceStub) SendConversationMessage(_ context.Context, principal identity.Principal, command app.SendOpenMausBotMessageCommand) (app.OpenMausBotMessageDelivery, bool, error) {
	if _, err := s.GetConversation(context.Background(), principal, command.BotID, command.ConversationID); err != nil {
		return app.OpenMausBotMessageDelivery{}, false, err
	}
	if s.sendErr != nil {
		return app.OpenMausBotMessageDelivery{}, false, s.sendErr
	}
	key := principal.UserID + "/" + command.BotID + "/" + command.ConversationID + "/" + command.IdempotencyKey
	if existing, found := s.messages[key]; found {
		if s.messageTexts[command.ClientMessageID] != command.Text {
			return app.OpenMausBotMessageDelivery{}, true, domain.NewError(domain.CodeIdempotencyConflict, "message ID conflicts with prior content")
		}
		return existing, true, nil
	}
	delivery := app.OpenMausBotMessageDelivery{OwnerID: principal.UserID, BotID: command.BotID, ConversationID: command.ConversationID,
		ClientMessageID: command.ClientMessageID, IdempotencyKey: command.IdempotencyKey, SendID: "morde_test_send_id",
		State: app.OpenMausBotMessageAccepted, UpdatedAt: time.Now()}
	if s.messages == nil {
		s.messages = make(map[string]app.OpenMausBotMessageDelivery)
		s.messageTexts = make(map[string]string)
	}
	s.messages[key] = delivery
	s.messageTexts[command.ClientMessageID] = command.Text
	s.sendCalls++
	return delivery, false, nil
}

func (s *openMausBotBusinessServiceStub) StreamConversationEvents(_ context.Context, _ identity.Principal, _, _ string, _ string,
	emit func(app.OpenMausBotRuntimeEvent) error) error {
	for _, event := range []app.OpenMausBotRuntimeEvent{{Kind: "ready", Cursor: "stream:1", Resync: true}, {Kind: "changed", Cursor: "stream:2"}, {Kind: "ping"}} {
		if err := emit(event); err != nil {
			return err
		}
	}
	return nil
}

func TestOpenMausBotBusinessRoutesScopeAndConfirmDestructiveAction(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &openMausBotBusinessServiceStub{values: make(map[string]app.OpenMausBot), conversations: make(map[string]app.OpenMausBotConversation)}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(principalKey, identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"})
		c.Next()
	})
	registerOpenMausBotRoutes(router.Group("/api"), service, nil)
	request := func(method, path, body string, idempotencyKey string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if idempotencyKey != "" {
			req.Header.Set("Idempotency-Key", idempotencyKey)
		}
		router.ServeHTTP(w, req)
		return w
	}
	if w := request(http.MethodGet, "/api/bots", "", ""); w.Code != http.StatusOK || w.Body.String() != `{"items":[],"next_cursor":null}` {
		t.Fatalf("empty Bot list = %d %q", w.Code, w.Body.String())
	}
	if got := service.listRequests[0]; got.Limit != app.OpenMausBotDefaultPageSize || got.Cursor != "" {
		t.Fatalf("default Bot list request = %+v", got)
	}
	for _, path := range []string{
		"/api/bots?limit=0", "/api/bots?limit=101", "/api/bots?limit=1&limit=2",
		"/api/bots?cursor=", "/api/bots?unknown=value",
		"/api/bots?cursor=" + url.QueryEscape(strings.Repeat("x", openMausBotListMaxCursorBytes+1)),
	} {
		if w := request(http.MethodGet, path, "", ""); w.Code != http.StatusBadRequest {
			t.Errorf("invalid Bot list query %q = %d %q", path, w.Code, w.Body.String())
		}
	}
	service.listNextCursor = "opaque-next-page"
	if w := request(http.MethodGet, "/api/bots?limit=7&cursor=opaque-current-page", "", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"next_cursor":"opaque-next-page"`) {
		t.Fatalf("paged Bot list = %d %q", w.Code, w.Body.String())
	}
	if got := service.listRequests[len(service.listRequests)-1]; got.Limit != 7 || got.Cursor != "opaque-current-page" {
		t.Fatalf("parsed Bot list request = %+v", got)
	}
	service.listNextCursor = ""
	created := request(http.MethodPost, "/api/bots", `{"name":"Synthetic","description":"local"}`, "request-bot-001")
	if created.Code != http.StatusCreated {
		t.Fatalf("create Bot = %d %q", created.Code, created.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(created.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if _, found := response["runtime_id"]; found {
		t.Fatal("upstream runtime id leaked through the Morde API")
	}
	if _, found := response["owner_id"]; found {
		t.Fatal("internal owner id leaked through the Morde API")
	}
	const id = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	patch := request(http.MethodPatch, "/api/bots/"+id, `{"name":"Renamed"}`, "")
	if patch.Code != http.StatusOK || !strings.Contains(patch.Body.String(), `"name":"Renamed"`) {
		t.Fatalf("patch Bot = %d %q", patch.Code, patch.Body.String())
	}
	if deleted := request(http.MethodDelete, "/api/bots/"+id, `{"confirm_bot_id":"wrong"}`, ""); deleted.Code != http.StatusBadRequest {
		t.Fatalf("delete without matching confirmation = %d %q", deleted.Code, deleted.Body.String())
	}
	if deleted := request(http.MethodDelete, "/api/bots/"+id, `{"confirm_bot_id":"`+id+`"}`, ""); deleted.Code != http.StatusNoContent {
		t.Fatalf("confirmed delete = %d %q", deleted.Code, deleted.Body.String())
	}

	const activeBotID = "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	service.values["u1234567/"+activeBotID] = app.OpenMausBot{ID: activeBotID, OwnerID: "u1234567", State: app.OpenMausBotActive}
	createdConversation := request(http.MethodPost, "/api/bots/"+activeBotID+"/conversations", `{"title":"First thread"}`, "thread-create-01")
	if createdConversation.Code != http.StatusCreated || !strings.Contains(createdConversation.Body.String(), `"title":"First thread"`) {
		t.Fatalf("create conversation = %d %q", createdConversation.Code, createdConversation.Body.String())
	}
	listedConversations := request(http.MethodGet, "/api/bots/"+activeBotID+"/conversations", "", "")
	if listedConversations.Code != http.StatusOK || !strings.Contains(listedConversations.Body.String(), `"items":[`) {
		t.Fatalf("list conversations = %d %q", listedConversations.Code, listedConversations.Body.String())
	}
	const conversationID = "c1234567"
	wrongBot := request(http.MethodGet, "/api/bots/"+id+"/conversations/"+conversationID, "", "")
	if wrongBot.Code != http.StatusNotFound {
		t.Fatalf("wrong Bot/conversation pair = %d %q", wrongBot.Code, wrongBot.Body.String())
	}
	updatedConversation := request(http.MethodPatch, "/api/bots/"+activeBotID+"/conversations/"+conversationID, `{"title":"Second title"}`, "")
	if updatedConversation.Code != http.StatusOK || !strings.Contains(updatedConversation.Body.String(), `"title":"Second title"`) {
		t.Fatalf("update conversation = %d %q", updatedConversation.Code, updatedConversation.Body.String())
	}
	messagePath := "/api/bots/" + activeBotID + "/conversations/" + conversationID + "/messages"
	messageBody := `{"client_message_id":"mabc1234","text":"hello from Morde"}`
	sent := request(http.MethodPost, messagePath, messageBody, "send-message-0001")
	if sent.Code != http.StatusAccepted || !strings.Contains(sent.Body.String(), `"state":"accepted"`) ||
		!strings.Contains(sent.Body.String(), `"client_message_id":"mabc1234"`) {
		t.Fatalf("send Morde message = %d %q", sent.Code, sent.Body.String())
	}
	if replayed := request(http.MethodPost, messagePath, messageBody, "send-message-0001"); replayed.Code != http.StatusAccepted || service.sendCalls != 1 {
		t.Fatalf("same message retry = %d calls=%d %q", replayed.Code, service.sendCalls, replayed.Body.String())
	}
	if conflict := request(http.MethodPost, messagePath, `{"client_message_id":"mabc1234","text":"different"}`, "send-message-0001"); conflict.Code != http.StatusConflict || !strings.Contains(conflict.Body.String(), `"code":"idempotency_conflict"`) {
		t.Fatalf("same idempotency key with different content = %d %q", conflict.Code, conflict.Body.String())
	}
	queueFullBody := `{"client_message_id":"mqueue01","text":"synthetic queued message"}`
	service.sendErr = domain.NewError(domain.CodeQueueFull, "private storage detail must not be returned")
	queueFull := request(http.MethodPost, messagePath, queueFullBody, "queue-key-0001")
	if queueFull.Code != http.StatusConflict || !strings.Contains(queueFull.Body.String(), `"code":"queue_full"`) ||
		!strings.Contains(queueFull.Body.String(), `"message":"message queue is full; try again later"`) ||
		strings.Contains(queueFull.Body.String(), "private storage detail") {
		t.Fatalf("queue-full response = %d %q", queueFull.Code, queueFull.Body.String())
	}
	service.sendErr = nil
	queueRetry := request(http.MethodPost, messagePath, queueFullBody, "queue-key-0001")
	if queueRetry.Code != http.StatusAccepted || !strings.Contains(queueRetry.Body.String(), `"client_message_id":"mqueue01"`) {
		t.Fatalf("same-identity queue retry = %d %q", queueRetry.Code, queueRetry.Body.String())
	}
	if missingKey := request(http.MethodPost, messagePath, messageBody, ""); missingKey.Code != http.StatusBadRequest {
		t.Fatalf("missing Idempotency-Key = %d %q", missingKey.Code, missingKey.Body.String())
	}
	duplicateKeyRequest := httptest.NewRequest(http.MethodPost, messagePath, strings.NewReader(messageBody))
	duplicateKeyRequest.Header.Set("Content-Type", "application/json")
	duplicateKeyRequest.Header.Add("Idempotency-Key", "send-message-0002")
	duplicateKeyRequest.Header.Add("Idempotency-Key", "send-message-0003")
	duplicateKeyResponse := httptest.NewRecorder()
	router.ServeHTTP(duplicateKeyResponse, duplicateKeyRequest)
	if duplicateKeyResponse.Code != http.StatusBadRequest {
		t.Fatalf("duplicate Idempotency-Key = %d %q", duplicateKeyResponse.Code, duplicateKeyResponse.Body.String())
	}
	page := request(http.MethodGet, messagePath+"?limit=20", "", "")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `"items":[`) ||
		!strings.Contains(page.Body.String(), `"client_message_id":"mabc1234"`) || !strings.Contains(page.Body.String(), `"active_leaf_id":"upstream-message-1"`) ||
		!strings.Contains(page.Body.String(), `"active_client_message_id":"mabc1234"`) {
		t.Fatalf("list Morde messages = %d %q", page.Code, page.Body.String())
	}
	eventsPath := "/api/bots/" + activeBotID + "/conversations/" + conversationID + "/events?since=stream%3A0"
	events := request(http.MethodGet, eventsPath, "", "")
	if events.Code != http.StatusOK || !strings.Contains(events.Header().Get("Content-Type"), "text/event-stream") ||
		!strings.Contains(events.Body.String(), "event: ready") || !strings.Contains(events.Body.String(), "event: changed") || !strings.Contains(events.Body.String(), "event: ping") ||
		!strings.Contains(events.Body.String(), `"conversation_id":"`+conversationID+`"`) || strings.Contains(events.Body.String(), `"bot":`) {
		t.Fatalf("stream scoped message events = %d headers=%v %q", events.Code, events.Header(), events.Body.String())
	}
	if deletedConversation := request(http.MethodDelete, "/api/bots/"+activeBotID+"/conversations/"+conversationID, `{"confirm_conversation_id":"wrong"}`, ""); deletedConversation.Code != http.StatusBadRequest {
		t.Fatalf("delete without matching confirmation = %d %q", deletedConversation.Code, deletedConversation.Body.String())
	}
	if deletedConversation := request(http.MethodDelete, "/api/bots/"+activeBotID+"/conversations/"+conversationID, `{"confirm_conversation_id":"`+conversationID+`"}`, ""); deletedConversation.Code != http.StatusNoContent {
		t.Fatalf("confirmed conversation delete = %d %q", deletedConversation.Code, deletedConversation.Body.String())
	}
	for method, path := range map[string]string{
		http.MethodGet: "/api/bots/:id", http.MethodPost: "/api/bots",
		http.MethodPatch: "/api/bots/:id", http.MethodDelete: "/api/bots/:id",
	} {
		if !clientCredentialRoute(method, path) {
			t.Errorf("client route missing from credential allowlist: %s %s", method, path)
		}
	}
	if !clientCredentialRoute(http.MethodGet, "/api/bot-tasks") {
		t.Error("task feed route missing from credential allowlist")
	}
	for method, path := range map[string]string{
		http.MethodGet:    "/api/bots/:id/conversations/:conversation_id",
		http.MethodPost:   "/api/bots/:id/conversations",
		http.MethodPatch:  "/api/bots/:id/conversations/:conversation_id",
		http.MethodDelete: "/api/bots/:id/conversations/:conversation_id",
	} {
		if !clientCredentialRoute(method, path) {
			t.Errorf("client route missing from credential allowlist: %s %s", method, path)
		}
	}
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/bots/:id/conversations/:conversation_id/messages"},
		{http.MethodPost, "/api/bots/:id/conversations/:conversation_id/messages"},
		{http.MethodGet, "/api/bots/:id/conversations/:conversation_id/events"},
	} {
		if !clientCredentialRoute(route.method, route.path) {
			t.Errorf("client route missing from credential allowlist: %s %s", route.method, route.path)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		if clientCredentialRoute(method, "/api/bot-engine/*path") {
			t.Errorf("client credentials must not access arbitrary OpenMausBot paths: %s", method)
		}
	}
}

func TestOpenMausBotCreationModelRefusalExposesOnlySafeReason(t *testing.T) {
	response := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(response)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/bots", nil)
	err := domain.NewError(domain.CodeConflict, "synthetic internal details")
	err.Details["reason"] = "bot_text_model_required"
	err.Details["other"] = "private"
	writeError(c, err)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"reason":"bot_text_model_required"`) ||
		strings.Contains(response.Body.String(), "private") || strings.Contains(response.Body.String(), "synthetic internal") {
		t.Fatalf("unexpected refusal: %d %s", response.Code, response.Body)
	}
}
