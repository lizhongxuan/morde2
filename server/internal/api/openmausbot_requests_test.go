package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type openMausBotRequestAPIServiceStub struct {
	*openMausBotBusinessServiceStub
	requestValue  app.OpenMausBotConversationRequest
	requestResult app.OpenMausBotRequestActionResult
	stopResult    app.OpenMausBotRequestActionResult
	requestErr    error
	stopErr       error
	getCalls      int
	respondCalls  int
	stopCalls     int
	lastOwner     string
	lastBot       string
	lastThread    string
	lastRequest   string
	lastRevision  string
	lastBehavior  string
	lastMessage   string
	lastClientID  string
}

func (s *openMausBotRequestAPIServiceStub) GetConversationRequest(_ context.Context, principal identity.Principal,
	botID, conversationID, requestID string) (app.OpenMausBotConversationRequest, error) {
	s.getCalls++
	s.lastOwner, s.lastBot, s.lastThread, s.lastRequest = principal.UserID, botID, conversationID, requestID
	return s.requestValue, s.requestErr
}

func (s *openMausBotRequestAPIServiceStub) RespondConversationRequest(_ context.Context, principal identity.Principal,
	botID, conversationID, requestID, revision, behavior, message string) (app.OpenMausBotRequestActionResult, error) {
	s.respondCalls++
	s.lastOwner, s.lastBot, s.lastThread, s.lastRequest = principal.UserID, botID, conversationID, requestID
	s.lastRevision, s.lastBehavior, s.lastMessage = revision, behavior, message
	return s.requestResult, s.requestErr
}

func (s *openMausBotRequestAPIServiceStub) StopConversationMessage(_ context.Context, principal identity.Principal,
	botID, conversationID, clientMessageID string) (app.OpenMausBotRequestActionResult, error) {
	s.stopCalls++
	s.lastOwner, s.lastBot, s.lastThread, s.lastClientID = principal.UserID, botID, conversationID, clientMessageID
	return s.stopResult, s.stopErr
}

func newOpenMausBotRequestAPITestRouter(t *testing.T, service *openMausBotRequestAPIServiceStub) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	service.values = map[string]app.OpenMausBot{
		"u1234567/bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa": {ID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", OwnerID: "u1234567", State: app.OpenMausBotActive},
	}
	service.conversations = map[string]app.OpenMausBotConversation{
		"u1234567/bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/c1234567": {ID: "c1234567", OwnerID: "u1234567", BotID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", State: app.OpenMausBotConversationActive},
	}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(principalKey, identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"})
		c.Next()
	})
	registerOpenMausBotRoutes(router.Group("/api"), service, nil)
	return router
}

func serveOpenMausBotRequestJSON(router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestOpenMausBotRequestRoutesReturnSanitizedProjectionAndUnknownState(t *testing.T) {
	service := &openMausBotRequestAPIServiceStub{openMausBotBusinessServiceStub: &openMausBotBusinessServiceStub{},
		requestValue: app.OpenMausBotConversationRequest{BotID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ConversationID: "c1234567",
			RequestID: "request_12345678", MessageID: "message_12345678", Kind: app.OpenMausBotRequestPermission,
			State: app.OpenMausBotRequestPending, Title: "Run?", Summary: "git status", Options: []string{"Allow", "Deny"}, Tool: "Bash"},
		requestResult: app.OpenMausBotRequestActionResult{RequestID: "request_12345678", State: "unknown"},
		stopResult:    app.OpenMausBotRequestActionResult{ClientMessageID: "client_12345678", State: "unknown"}}
	router := newOpenMausBotRequestAPITestRouter(t, service)
	requestPath := "/api/bots/bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/conversations/c1234567/requests/request_12345678"
	get := httptest.NewRecorder()
	router.ServeHTTP(get, httptest.NewRequest(http.MethodGet, requestPath, nil))
	if get.Code != http.StatusOK || get.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(get.Body.String(), `"state":"pending"`) ||
		strings.Contains(get.Body.String(), `"runtime_id"`) || strings.Contains(get.Body.String(), `"payload"`) {
		t.Fatalf("request projection = %d headers=%v body=%s", get.Code, get.Header(), get.Body.String())
	}
	if service.lastOwner != "u1234567" || service.lastBot != "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || service.lastThread != "c1234567" || service.lastRequest != "request_12345678" {
		t.Fatalf("request route scope = owner %q bot %q conversation %q request %q", service.lastOwner, service.lastBot, service.lastThread, service.lastRequest)
	}
	var detail openMausBotConversationRequestResponse
	if err := json.Unmarshal(get.Body.Bytes(), &detail); err != nil || detail.Revision != service.requestValue.Revision(service.lastOwner) {
		t.Fatalf("missing request revision: %v", err)
	}
	for _, invalid := range []string{`{"behavior":"allow"}`, `{"behavior":"allow","revision":"not-a-revision"}`} {
		denied := serveOpenMausBotRequestJSON(router, http.MethodPost, requestPath+"/responses", invalid)
		if denied.Code != http.StatusBadRequest || service.respondCalls != 0 {
			t.Fatalf("invalid precondition: status=%d calls=%d", denied.Code, service.respondCalls)
		}
	}
	respond := serveOpenMausBotRequestJSON(router, http.MethodPost, requestPath+"/responses", `{"behavior":"allow","revision":"`+detail.Revision+`"}`)
	if respond.Code != http.StatusAccepted || !strings.Contains(respond.Body.String(), `"state":"unknown"`) || strings.Contains(respond.Body.String(), "completed") {
		t.Fatalf("unknown response outcome = %d %s", respond.Code, respond.Body.String())
	}
	if service.lastRevision != detail.Revision || service.lastBehavior != "allow" || service.lastMessage != "" || service.respondCalls != 1 {
		t.Fatalf("response command = behavior %q message %q calls %d", service.lastBehavior, service.lastMessage, service.respondCalls)
	}
	stopPath := "/api/bots/bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/conversations/c1234567/stop"
	stop := serveOpenMausBotRequestJSON(router, http.MethodPost, stopPath, `{"client_message_id":"client_12345678"}`)
	if stop.Code != http.StatusAccepted || !strings.Contains(stop.Body.String(), `"client_message_id":"client_12345678"`) || !strings.Contains(stop.Body.String(), `"state":"unknown"`) {
		t.Fatalf("unknown stop outcome = %d %s", stop.Code, stop.Body.String())
	}
	if service.lastClientID != "client_12345678" || service.stopCalls != 1 {
		t.Fatalf("stop command = client id %q calls %d", service.lastClientID, service.stopCalls)
	}
}

func TestOpenMausBotRequestRoutesValidateInputAndAllowlistClientCredentials(t *testing.T) {
	service := &openMausBotRequestAPIServiceStub{openMausBotBusinessServiceStub: &openMausBotBusinessServiceStub{},
		requestErr: domain.NewError(domain.CodeConflict, "request type is read-only")}
	router := newOpenMausBotRequestAPITestRouter(t, service)
	base := "/api/bots/bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/conversations/c1234567/requests/request_12345678"
	unknownProperty := serveOpenMausBotRequestJSON(router, http.MethodPost, base+"/responses", `{"behavior":"allow","remember":true}`)
	if unknownProperty.Code != http.StatusBadRequest || service.respondCalls != 0 {
		t.Fatalf("strict response body = %d calls=%d %s", unknownProperty.Code, service.respondCalls, unknownProperty.Body.String())
	}
	readOnly := serveOpenMausBotRequestJSON(router, http.MethodPost, base+"/responses", `{"behavior":"allow","revision":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)
	if readOnly.Code != http.StatusConflict || service.respondCalls != 1 {
		t.Fatalf("read-only response = %d calls=%d %s", readOnly.Code, service.respondCalls, readOnly.Body.String())
	}
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, "/api/bots/:id/conversations/:conversation_id/requests/:request_id"},
		{http.MethodPost, "/api/bots/:id/conversations/:conversation_id/requests/:request_id/responses"},
		{http.MethodPost, "/api/bots/:id/conversations/:conversation_id/stop"},
	} {
		if !clientCredentialRoute(route.method, route.path) {
			t.Errorf("client credential route missing: %s %s", route.method, route.path)
		}
	}
	if clientCredentialRoute(http.MethodDelete, "/api/bots/:id/conversations/:conversation_id/requests/:request_id") {
		t.Fatal("client credential route unexpectedly allows request deletion")
	}
}

func TestOpenMausBotRequestProjectionAlwaysReturnsOptionsArray(t *testing.T) {
	value := toOpenMausBotConversationRequestResponse(app.OpenMausBotConversationRequest{
		BotID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ConversationID: "c1234567", RequestID: "request_12345678",
		MessageID: "message_12345678", Kind: app.OpenMausBotRequestUnknown, State: app.OpenMausBotRequestReadOnly,
	})
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"options":[]`) {
		t.Fatalf("empty options must be []: %s", encoded)
	}
}
