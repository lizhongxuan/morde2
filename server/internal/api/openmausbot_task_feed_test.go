package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain/identity"
)

type openMausBotTaskFeedAPIServiceStub struct {
	page          app.OpenMausBotTaskFeedPage
	lastPrincipal identity.Principal
	lastBotID     string
}

func (s *openMausBotTaskFeedAPIServiceStub) ListTaskFeed(_ context.Context, principal identity.Principal, botID string) (app.OpenMausBotTaskFeedPage, error) {
	s.lastPrincipal, s.lastBotID = principal, botID
	return s.page, nil
}

func newOpenMausBotTaskFeedAPITestRouter(t *testing.T, service OpenMausBotTaskFeedService, principal *identity.Principal) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if principal != nil {
		router.Use(func(c *gin.Context) {
			c.Set(principalKey, *principal)
			c.Next()
		})
	}
	registerOpenMausBotTaskFeedRoutes(router.Group("/api"), service)
	return router
}

func TestOpenMausBotTaskFeedRoutePagesStableStatusGroupsAndProjectsOnlyAllowlistedFields(t *testing.T) {
	botID := "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	now := time.Date(2026, 12, 13, 1, 2, 3, 0, time.UTC)
	newer, older := now.Add(-time.Minute), now.Add(-2*time.Minute)
	service := &openMausBotTaskFeedAPIServiceStub{page: app.OpenMausBotTaskFeedPage{AsOf: now, Items: []app.OpenMausBotTaskFeedItem{
		{ID: botID + ":wire_task:thread_running_2", Source: app.OpenMausBotTaskFeedWireTask, BotID: botID, BotName: "Main", Title: "Running newer",
			Status: "running", StatusDetail: "working", UpdatedAt: &newer, ThreadID: "thread_running_2", ConversationID: "c1234567"},
		{ID: botID + ":handoff:handoff_12345678", Source: app.OpenMausBotTaskFeedHandoff, BotID: botID, BotName: "Main", Title: "Running older",
			Status: "running", StatusDetail: "waiting", UpdatedAt: &older, ThreadID: "thread_running_1", WaitingOn: &app.OpenMausBotTaskWaitingOn{Kind: "person", Name: "Owner"}, Why: "Need a decision"},
		{ID: botID + ":routine_run:run_12345678", Source: app.OpenMausBotTaskFeedRoutineRun, BotID: botID, BotName: "Main", Title: "Finished",
			Status: "ended", StatusDetail: "completed", UpdatedAt: &newer, RoutineID: "routine_12345678", RoutineRunID: "run_12345678"},
		{ID: botID + ":wire_task:thread_unknown_1", Source: app.OpenMausBotTaskFeedWireTask, BotID: botID, BotName: "Main", Title: "Unknown",
			Status: "unknown", StatusDetail: "archived", UpdatedAt: &older, ThreadID: "thread_unknown_1"},
	}}}
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	router := newOpenMausBotTaskFeedAPITestRouter(t, service, &principal)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/bot-tasks?limit=2", nil))
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("task feed response = %d, %s, %s", response.Code, response.Header().Get("Cache-Control"), response.Body.String())
	}
	if service.lastPrincipal.UserID != principal.UserID || service.lastBotID != "" {
		t.Fatalf("task feed route forwarded wrong owner/filter: %+v", service)
	}
	var first struct {
		Items             []map[string]any `json:"items"`
		NextCursor        string           `json:"next_cursor"`
		HasMore           bool             `json:"has_more"`
		Truncated         bool             `json:"truncated"`
		HistoryWindowDays int              `json:"history_window_days"`
		AsOf              time.Time        `json:"as_of"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 2 || !first.HasMore || first.NextCursor == "" || first.Truncated || first.HistoryWindowDays != 7 || !first.AsOf.Equal(now) {
		t.Fatalf("first task feed page = %+v", first)
	}
	if first.Items[0]["title"] != "Running newer" || first.Items[1]["title"] != "Running older" {
		t.Fatalf("status/time ordering was not preserved: %+v", first.Items)
	}
	if first.Items[1]["status"] != "running" || first.Items[1]["status_detail"] != "waiting" || first.Items[1]["waiting_on"].(map[string]any)["kind"] != "person" {
		t.Fatalf("waiting handoff schema = %+v", first.Items[1])
	}
	if first.Items[0]["conversation_id"] != "c1234567" || first.Items[0]["report"] != nil || first.Items[0]["evidence"] != nil || first.Items[0]["output"] != nil {
		t.Fatalf("task feed exposed unsupported fields or lost mapped conversation: %+v", first.Items[0])
	}

	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/bot-tasks?limit=2&cursor="+first.NextCursor, nil))
	if response.Code != http.StatusOK {
		t.Fatalf("second task feed page = %d, %s", response.Code, response.Body.String())
	}
	var second struct {
		Items      []map[string]any `json:"items"`
		HasMore    bool             `json:"has_more"`
		NextCursor string           `json:"next_cursor"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &second); err != nil {
		t.Fatal(err)
	}
	if len(second.Items) != 2 || second.HasMore || second.NextCursor != "" || second.Items[0]["status"] != "ended" || second.Items[1]["status"] != "unknown" {
		t.Fatalf("second task feed page = %+v", second)
	}
}

func TestOpenMausBotTaskFeedRouteValidatesOwnerFilterAndStrictCursorQuery(t *testing.T) {
	botID := "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	service := &openMausBotTaskFeedAPIServiceStub{}
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	router := newOpenMausBotTaskFeedAPITestRouter(t, service, &principal)
	for _, query := range []string{"?bot_id=bad", "?limit=0", "?limit=101", "?limit=2&limit=3", "?unexpected=1", "?cursor=bad"} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/bot-tasks"+query, nil))
		if response.Code != http.StatusBadRequest {
			t.Errorf("invalid task feed query %s returned %d: %s", query, response.Code, response.Body.String())
		}
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/bot-tasks?bot_id="+botID, nil))
	if response.Code != http.StatusOK || service.lastBotID != botID {
		t.Fatalf("owner-scoped Bot filter was not forwarded: %d %s, filter=%s", response.Code, response.Body.String(), service.lastBotID)
	}

	noPrincipalRouter := newOpenMausBotTaskFeedAPITestRouter(t, service, nil)
	response = httptest.NewRecorder()
	noPrincipalRouter.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/bot-tasks", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("missing principal response = %d, %s", response.Code, response.Body.String())
	}
}
