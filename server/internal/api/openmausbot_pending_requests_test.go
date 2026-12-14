package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type openMausBotPendingRequestAPIServiceStub struct {
	page      app.OpenMausBotPendingRequestPage
	err       error
	principal identity.Principal
	limit     int
	cursor    string
	calls     int
}

func (s *openMausBotPendingRequestAPIServiceStub) ListPendingRequests(_ context.Context, principal identity.Principal,
	limit int, cursor string) (app.OpenMausBotPendingRequestPage, error) {
	s.principal, s.limit, s.cursor = principal, limit, cursor
	s.calls++
	return s.page, s.err
}

func newOpenMausBotPendingRequestAPITestRouter(t *testing.T, service OpenMausBotPendingRequestService,
	principal *identity.Principal) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if principal != nil {
		router.Use(func(c *gin.Context) {
			c.Set(principalKey, *principal)
			c.Next()
		})
	}
	registerOpenMausBotPendingRequestRoutes(router.Group("/api"), service)
	return router
}

func TestOpenMausBotPendingRequestRouteUsesStrictPaginationAndAllowlistedProjection(t *testing.T) {
	now := time.Date(2026, 12, 13, 1, 2, 3, 0, time.UTC)
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	service := &openMausBotPendingRequestAPIServiceStub{page: app.OpenMausBotPendingRequestPage{Items: []app.OpenMausBotPendingRequest{{
		BotID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", BotName: "Research", ConversationID: "c1234567", RequestID: "request_1234",
		MessageID: "message_1234", Kind: app.OpenMausBotRequestPermission, Title: "Read project?", Summary: "Inspect the project",
		Tool: "read_file", Options: []string{"Allow", "Deny"}, At: now,
	}}, PendingCount: 1, AsOf: now}}
	router := newOpenMausBotPendingRequestAPITestRouter(t, service, &principal)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/bot-requests?limit=8&cursor=signed.cursor", nil))
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "private, no-store" ||
		service.calls != 1 || service.principal.UserID != principal.UserID || service.limit != 8 || service.cursor != "signed.cursor" {
		t.Fatalf("pending request response = %d, call=%+v body=%s", response.Code, service, response.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	items, ok := body["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("pending request items = %#v", body["items"])
	}
	item, ok := items[0].(map[string]any)
	if !ok || item["bot_id"] != "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || item["bot_name"] != "Research" ||
		item["conversation_id"] != "c1234567" || item["request_id"] != "request_1234" || item["kind"] != "permission" ||
		item["tool"] != "read_file" || item["raw_card"] != nil || item["tool_arguments"] != nil || item["runtime_bot_id"] != nil ||
		item["runtime_thread_id"] != nil || body["pending_count"] != float64(1) || body["has_more"] != false {
		t.Fatalf("pending request response exposed wrong fields: %+v", body)
	}
}

func TestOpenMausBotPendingRequestRouteRejectsMalformedQueryAndMissingPrincipal(t *testing.T) {
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	service := &openMausBotPendingRequestAPIServiceStub{}
	router := newOpenMausBotPendingRequestAPITestRouter(t, service, &principal)
	for _, query := range []string{"?limit=0", "?limit=51", "?limit=1&limit=2", "?cursor=", "?cursor=" + strings.Repeat("a", 2049), "?extra=1"} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/bot-requests"+query, nil))
		if response.Code != http.StatusBadRequest {
			t.Errorf("invalid query %s returned %d: %s", query[:min(len(query), 40)], response.Code, response.Body.String())
		}
	}
	if service.calls != 0 {
		t.Fatalf("invalid query reached service %d times", service.calls)
	}
	noPrincipal := newOpenMausBotPendingRequestAPITestRouter(t, service, nil)
	response := httptest.NewRecorder()
	noPrincipal.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/bot-requests", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("missing principal response = %d, %s", response.Code, response.Body.String())
	}
}

func TestOpenMausBotPendingRequestRoutePropagatesRuntimeFailure(t *testing.T) {
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	service := &openMausBotPendingRequestAPIServiceStub{err: domain.NewError(domain.CodeHostNotReady, "runtime unavailable")}
	router := newOpenMausBotPendingRequestAPITestRouter(t, service, &principal)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/bot-requests", nil))
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("runtime failure response = %d, %s", response.Code, response.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["items"] != nil || body["pending_count"] != nil {
		t.Fatalf("runtime failure was represented as empty success: %+v", body)
	}
}
