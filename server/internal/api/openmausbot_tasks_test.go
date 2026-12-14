package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain/identity"
)

type openMausBotTaskAPIServiceStub struct {
	page               app.OpenMausBotDelegatedTaskPage
	err                error
	lastPrincipal      identity.Principal
	lastBotID          string
	lastConversationID string
}

func (s *openMausBotTaskAPIServiceStub) ListDelegatedTasks(_ context.Context, principal identity.Principal,
	botID, conversationID string) (app.OpenMausBotDelegatedTaskPage, error) {
	s.lastPrincipal, s.lastBotID, s.lastConversationID = principal, botID, conversationID
	return s.page, s.err
}

func newOpenMausBotTaskAPITestRouter(t *testing.T, service OpenMausBotConversationTaskService, principal *identity.Principal) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if principal != nil {
		router.Use(func(c *gin.Context) {
			c.Set(principalKey, *principal)
			c.Next()
		})
	}
	registerOpenMausBotTaskRoutes(router.Group("/api"), service)
	return router
}

func TestOpenMausBotDelegatedTaskRouteReturnsBoundedReadProjection(t *testing.T) {
	service := &openMausBotTaskAPIServiceStub{page: app.OpenMausBotDelegatedTaskPage{
		MainBotID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ConversationID: "c1234567", Truncated: true,
		Items: []app.OpenMausBotDelegatedTask{{DelegationID: "handoff_12345678", ParentMessageID: "message_12345678",
			CollaboratorBotID: "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", CollaboratorName: "Reviewer", Title: "Review",
			State: app.OpenMausBotDelegationWorking, DetailsAvailable: true, StatusConsistent: true,
			ResultReport: "The files are updated.", ResultVerified: true,
			Evidence: []app.OpenMausBotTaskEvidence{{MessageID: "tool_message_1234", ToolName: "Bash", OK: true, TurnID: "turn_12345678"}},
			CanStop:  true, StopUnavailableWhy: "unsafe arbitrary value"}},
	}}
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	router := newOpenMausBotTaskAPITestRouter(t, service, &principal)
	request := httptest.NewRequest(http.MethodGet, "/api/bots/bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/conversations/c1234567/delegated-tasks", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("delegated task response = %d, %s, %s", response.Code, response.Header().Get("Cache-Control"), response.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	items, ok := body["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("delegated task items = %#v", body["items"])
	}
	item := items[0].(map[string]any)
	if item["result_verified"] != false || item["can_stop"] != false || item["stop_unavailable_reason"] != "no_guarded_active_turn_snapshot" {
		t.Fatalf("unsafe client flags were not enforced: %#v", item)
	}
	if service.lastPrincipal.UserID != principal.UserID || service.lastBotID != "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || service.lastConversationID != "c1234567" {
		t.Fatalf("route forwarded wrong owner mapping: %+v", service)
	}
}

func TestOpenMausBotDelegatedTaskRouteRejectsMissingPrincipalAndBadIDs(t *testing.T) {
	service := &openMausBotTaskAPIServiceStub{}
	router := newOpenMausBotTaskAPITestRouter(t, service, nil)
	request := httptest.NewRequest(http.MethodGet, "/api/bots/bad/conversations/c1234567/delegated-tasks", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("missing principal response = %d, %s", response.Code, response.Body.String())
	}
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	router = newOpenMausBotTaskAPITestRouter(t, service, &principal)
	request = httptest.NewRequest(http.MethodGet, "/api/bots/bad/conversations/c1234567/delegated-tasks", nil)
	response = httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("bad Bot id response = %d, %s", response.Code, response.Body.String())
	}
}
