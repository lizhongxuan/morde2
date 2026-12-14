package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain/identity"
)

type openMausBotCapabilityVerifierStub struct {
	token   string
	value   app.OpenMausBotModelCapability
	revoked bool
}

func (s *openMausBotCapabilityVerifierStub) Verify(_ context.Context, token string) (app.OpenMausBotModelCapability, error) {
	if token != s.token || s.revoked {
		return app.OpenMausBotModelCapability{}, errors.New("unavailable")
	}
	return s.value, nil
}

func (s *openMausBotCapabilityVerifierStub) Bind(ctx context.Context, token, messageID, executionID string) (app.OpenMausBotModelCapability, error) {
	value, err := s.Verify(ctx, token)
	if err != nil {
		return value, err
	}
	value.RuntimeMessageID, value.RuntimeExecutionID = messageID, executionID
	return value, nil
}

type openMausBotExecutionVerifierStub struct{ active bool }

func (s *openMausBotExecutionVerifierStub) OpenMausBotModelExecution(context.Context, app.OpenMausBotModelCapability) (string, string, error) {
	if !s.active {
		return "", "", errors.New("not running")
	}
	return "message_12345678", "execution_12345678", nil
}

type endingOpenMausBotModelGateway struct {
	execution *openMausBotExecutionVerifierStub
}

func (s endingOpenMausBotModelGateway) Complete(_ context.Context, call app.ModelCall) (app.ModelResponse, error) {
	if call.Request.OnTextDelta != nil {
		return app.ModelResponse{}, errors.New("Bot response was not buffered")
	}
	s.execution.active = false
	return app.ModelResponse{Text: "must not be delivered"}, nil
}

func (endingOpenMausBotModelGateway) CheckModelCapability(context.Context, identity.Principal, string, string, string) (app.ModelCapabilities, error) {
	return app.ModelCapabilities{}, nil
}

func TestOpenMausBotModelCapabilityAuthorizesOnlyChatCompletions(t *testing.T) {
	service := &modelGatewayIdempotencyTestService{}
	token := app.OpenMausBotModelCapabilityPrefix + strings.Repeat("a", 43)
	capabilities := &openMausBotCapabilityVerifierStub{token: token, value: app.OpenMausBotModelCapability{
		TurnID: "e731686d-91bd-4fbe-83ad-e580e116ea00", OwnerID: "u1234567",
		BotID: "bot_0123456789abcdef0123456789abcdef", RuntimeBotID: "bot_0123456789abcdef0123456789abcdef",
		ConversationID: "c1234567", RuntimeConversationID: "thread_12345678", SendID: "morde_" + strings.Repeat("a", 64),
		Scope: app.OpenMausBotModelCapabilityScope, ExpiresAt: time.Now().Add(time.Minute),
	}}
	deps := newServices().deps()
	deps.ModelGateway = service
	deps.OpenMausBotModelCapabilities = capabilities
	execution := &openMausBotExecutionVerifierStub{active: true}
	deps.OpenMausBotModelExecutions = execution
	router, err := New(deps, validOptions())
	if err != nil {
		t.Fatal(err)
	}
	request := func(path, authorization string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"p1234567","messages":[{"role":"user","content":"synthetic"}]}`))
		req.Host = "portal.example.test"
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", authorization)
		req.Header.Set("Idempotency-Key", "morde-model-call-0001")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}

	response := request("/api/model/v1/chat/completions", "Bearer "+token)
	if response.Code != http.StatusOK || service.call.Source != app.ModelCallOpenMausBot || service.call.OpenMausBot == nil ||
		service.call.OpenMausBot.OwnerID != "u1234567" || service.call.Principal.UserID != "" || service.call.ModelID != "p1234567" ||
		service.call.Request.MaxOutputTokens != app.MaxModelInteractiveOutputTokens {
		t.Fatalf("authorized model call = %d %s call=%#v", response.Code, response.Body, service.call)
	}
	execution.active = false
	settled := request("/api/model/v1/chat/completions", "Bearer "+token)
	if settled.Code != http.StatusUnauthorized {
		t.Fatalf("inactive upstream execution was accepted: %d %s", settled.Code, settled.Body)
	}
	execution.active = true

	otherEndpoint := request("/api/model-connections", "Bearer "+token)
	if otherEndpoint.Code != http.StatusUnauthorized && otherEndpoint.Code != http.StatusForbidden {
		t.Fatalf("model capability authenticated another API route: %d %s", otherEndpoint.Code, otherEndpoint.Body)
	}
	if _, err := capabilities.Verify(context.Background(), token); err != nil {
		t.Fatalf("other API route unexpectedly consumed capability: %v", err)
	}

	bad := request("/api/model/v1/chat/completions", "Bearer "+token+"x")
	if bad.Code != http.StatusUnauthorized {
		t.Fatalf("invalid capability was accepted: %d %s", bad.Code, bad.Body)
	}

	capabilities.revoked = true
	revoked := request("/api/model/v1/chat/completions", "Bearer "+token)
	if revoked.Code != http.StatusUnauthorized {
		t.Fatalf("revoked capability response = %d %s", revoked.Code, revoked.Body)
	}
}

func TestOpenMausBotModelResultIsWithheldWhenExecutionEndsDuringCall(t *testing.T) {
	token := app.OpenMausBotModelCapabilityPrefix + strings.Repeat("a", 43)
	capabilities := &openMausBotCapabilityVerifierStub{token: token, value: app.OpenMausBotModelCapability{
		TurnID: "e731686d-91bd-4fbe-83ad-e580e116ea00", OwnerID: "u1234567",
		BotID: "bot_0123456789abcdef0123456789abcdef", RuntimeBotID: "bot_0123456789abcdef0123456789abcdef",
		ConversationID: "c1234567", RuntimeConversationID: "thread_12345678", SendID: "morde_" + strings.Repeat("a", 64),
		Scope: app.OpenMausBotModelCapabilityScope, ExpiresAt: time.Now().Add(time.Minute),
	}}
	execution := &openMausBotExecutionVerifierStub{active: true}
	deps := newServices().deps()
	deps.ModelGateway = endingOpenMausBotModelGateway{execution: execution}
	deps.OpenMausBotModelCapabilities = capabilities
	deps.OpenMausBotModelExecutions = execution
	router, err := New(deps, validOptions())
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/model/v1/chat/completions", strings.NewReader(`{"model":"p1234567","messages":[{"role":"user","content":"synthetic"}],"stream":true}`))
	req.Host = "portal.example.test"
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Idempotency-Key", "morde-model-call-0002")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	if response.Code != http.StatusUnauthorized || strings.Contains(response.Body.String(), "must not be delivered") {
		t.Fatalf("ended turn received buffered response: %d %s", response.Code, response.Body)
	}
}
