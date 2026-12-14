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
	"morde/server/internal/domain/identity"
)

type openMausBotRoutineAPIServiceStub struct {
	page          app.OpenMausBotRoutinePage
	err           error
	lastPrincipal identity.Principal
	lastBotID     string
	setResult     app.OpenMausBotRoutineEnabledResult
	setErr        error
	setRoutineID  string
	setEnabled    bool
	setExpectedAt int64
	setCalls      int
	createResult  app.OpenMausBotRoutine
	createErr     error
	createCommand app.CreateOpenMausBotRoutineCommand
	createCalls   int
	runResult     app.OpenMausBotRoutineRunNowResult
	runErr        error
	runRoutineID  string
	runRequestID  string
	runExpectedAt int64
	runCalls      int
}

func (s *openMausBotRoutineAPIServiceStub) CreateRoutine(_ context.Context, principal identity.Principal, botID string,
	command app.CreateOpenMausBotRoutineCommand) (app.OpenMausBotRoutine, error) {
	s.lastPrincipal, s.lastBotID, s.createCommand = principal, botID, command
	s.createCalls++
	return s.createResult, s.createErr
}

func (s *openMausBotRoutineAPIServiceStub) RunRoutineNow(_ context.Context, principal identity.Principal, botID, routineID, requestID string,
	expectedUpdatedAt int64) (app.OpenMausBotRoutineRunNowResult, error) {
	s.lastPrincipal, s.lastBotID = principal, botID
	s.runRoutineID, s.runRequestID, s.runExpectedAt = routineID, requestID, expectedUpdatedAt
	s.runCalls++
	return s.runResult, s.runErr
}

func (s *openMausBotRoutineAPIServiceStub) ListRoutines(_ context.Context, principal identity.Principal, botID string) (app.OpenMausBotRoutinePage, error) {
	s.lastPrincipal, s.lastBotID = principal, botID
	return s.page, s.err
}

func (s *openMausBotRoutineAPIServiceStub) SetRoutineEnabled(_ context.Context, principal identity.Principal, botID, routineID string,
	enabled bool, expectedUpdatedAt int64) (app.OpenMausBotRoutineEnabledResult, error) {
	s.lastPrincipal, s.lastBotID = principal, botID
	s.setRoutineID, s.setEnabled, s.setExpectedAt = routineID, enabled, expectedUpdatedAt
	s.setCalls++
	return s.setResult, s.setErr
}

func newOpenMausBotRoutineAPITestRouter(t *testing.T, service OpenMausBotRoutineService, principal *identity.Principal) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if principal != nil {
		router.Use(func(c *gin.Context) {
			c.Set(principalKey, *principal)
			c.Next()
		})
	}
	registerOpenMausBotRoutineRoutes(router.Group("/api"), service)
	return router
}

func TestOpenMausBotRoutineRouteReturnsSummaryOnlyAndEmptyArray(t *testing.T) {
	now := time.Date(2026, 12, 13, 1, 2, 3, 0, time.UTC)
	next := now.Add(time.Hour)
	service := &openMausBotRoutineAPIServiceStub{page: app.OpenMausBotRoutinePage{BotID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", AsOf: now,
		Items: []app.OpenMausBotRoutine{{ID: "routine-1234", Name: "Morning check", Enabled: true, ScheduleType: "daily",
			NextRunAt: &next, UpdatedAt: now, LastRuns: []app.OpenMausBotRoutineRun{{ID: "run-12345678", Status: "completed",
				ScheduledAt: now.Add(-time.Hour), StartedAt: &now, FinishedAt: &next}}}}}}
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	router := newOpenMausBotRoutineAPITestRouter(t, service, &principal)
	request := httptest.NewRequest(http.MethodGet, "/api/bots/bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/routines", nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("routine response = %d, %s, %s", response.Code, response.Header().Get("Cache-Control"), response.Body.String())
	}
	if service.lastPrincipal.UserID != principal.UserID || service.lastBotID != "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("route forwarded wrong scope: %+v", service)
	}
	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	items, ok := body["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("routine items = %#v", body["items"])
	}
	item := items[0].(map[string]any)
	if item["schedule_type"] != "daily" || item["prompt"] != nil || item["output"] != nil || item["attachments"] != nil {
		t.Fatalf("routine response contains wrong fields: %#v", item)
	}

	service.page.Items = nil
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/bots/bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/routines", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"items":[]`) {
		t.Fatalf("empty routine collection is not an array: %d %s", response.Code, response.Body.String())
	}
}

func TestOpenMausBotRoutineRouteRejectsMissingPrincipalAndBadBotID(t *testing.T) {
	service := &openMausBotRoutineAPIServiceStub{}
	router := newOpenMausBotRoutineAPITestRouter(t, service, nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/bots/bad/routines", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("missing principal response = %d, %s", response.Code, response.Body.String())
	}
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	router = newOpenMausBotRoutineAPITestRouter(t, service, &principal)
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/bots/bad/routines", nil))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("bad Bot id response = %d, %s", response.Code, response.Body.String())
	}
}

func TestOpenMausBotRoutineEnabledRouteUsesStrictRevisionContract(t *testing.T) {
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	updatedAt := int64(1765590000123)
	nextRun := updatedAt + 60_000
	service := &openMausBotRoutineAPIServiceStub{setResult: app.OpenMausBotRoutineEnabledResult{BotID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ID: "routine-main-01", Enabled: false, UpdatedAt: updatedAt + 1, NextRunAt: &nextRun}}
	router := newOpenMausBotRoutineAPITestRouter(t, service, &principal)
	path := "/api/bots/bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/routines/routine-main-01/enabled"
	request := httptest.NewRequest(http.MethodPatch, path, strings.NewReader(`{"enabled":false,"expected_updated_at":1765590000123}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("enabled route = %d %s %s", response.Code, response.Header().Get("Cache-Control"), response.Body.String())
	}
	if service.setCalls != 1 || service.lastPrincipal.UserID != principal.UserID || service.lastBotID != "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" ||
		service.setRoutineID != "routine-main-01" || service.setEnabled || service.setExpectedAt != updatedAt {
		t.Fatalf("enabled route forwarded wrong input: %+v", service)
	}
	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["enabled"] != false || body["updated_at"] != float64(updatedAt+1) || body["id"] != "routine-main-01" ||
		body["bot_id"] != "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("enabled response = %#v", body)
	}

	for _, invalid := range []string{
		`{"expected_updated_at":1765590000123}`,
		`{"enabled":false,"expected_updated_at":0}`,
		`{"enabled":false,"expected_updated_at":1765590000123,"prompt":"secret"}`,
		`{"enabled":false,"expected_updated_at":253402300800000}`,
	} {
		request := httptest.NewRequest(http.MethodPatch, path, strings.NewReader(invalid))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("invalid enabled body %s => %d %s", invalid, response.Code, response.Body.String())
		}
	}
	if service.setCalls != 1 {
		t.Fatalf("invalid requests reached app service: calls=%d", service.setCalls)
	}
}

func TestOpenMausBotRoutineCreateRouteForwardsStrictBodyAndReturnsOnlySummary(t *testing.T) {
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	now := time.Date(2026, 12, 13, 1, 2, 3, 0, time.UTC)
	next := now.Add(time.Hour)
	service := &openMausBotRoutineAPIServiceStub{createResult: app.OpenMausBotRoutine{ID: "routine-created-01", Name: "Morning",
		Enabled: true, ScheduleType: "daily", NextRunAt: &next, UpdatedAt: now, LastRuns: []app.OpenMausBotRoutineRun{}}}
	router := newOpenMausBotRoutineAPITestRouter(t, service, &principal)
	path := "/api/bots/bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/routines"
	body := `{"request_id":"123e4567-e89b-42d3-a456-426614174000","name":"Morning","prompt":"PRIVATE_PROMPT","schedule":{"type":"daily","time":"09:00"}}`
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusCreated || response.Header().Get("Cache-Control") != "private, no-store" || service.createCalls != 1 {
		t.Fatalf("routine create route = %d %s %s calls=%d", response.Code, response.Header().Get("Cache-Control"), response.Body.String(), service.createCalls)
	}
	if service.lastPrincipal.UserID != principal.UserID || service.lastBotID != "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" ||
		service.createCommand.RequestID != "123e4567-e89b-42d3-a456-426614174000" || string(service.createCommand.Schedule) != `{"type":"daily","time":"09:00"}` {
		t.Fatalf("routine create route forwarded wrong input: %+v", service)
	}
	for _, private := range []string{"PRIVATE_PROMPT", "prompt", "attachments", "output", "error"} {
		if strings.Contains(response.Body.String(), private) {
			t.Fatalf("routine create response leaked %q: %s", private, response.Body.String())
		}
	}
	var result map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result["id"] != "routine-created-01" || result["name"] != "Morning" || result["schedule_type"] != "daily" || result["last_runs"].([]any) == nil {
		t.Fatalf("routine create summary = %#v", result)
	}
	for _, invalid := range []string{
		`{"request_id":"123e4567-e89b-42d3-a456-426614174000","name":"Morning","prompt":"p","schedule":{"type":"once","at":4102444800000},"attachments":[]}`,
		`{"request_id":"123e4567-e89b-42d3-a456-426614174000","name":"Morning","prompt":"p","schedule":{"type":"once","at":4102444800000},"botIds":["x"]}`,
		`{"request_id":"123e4567-e89b-42d3-a456-426614174000","request_id":"123e4567-e89b-42d3-a456-426614174001","name":"Morning","prompt":"p","schedule":{"type":"daily","time":"09:00"}}`,
	} {
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(invalid))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("extra create fields accepted: %d %s", response.Code, response.Body.String())
		}
	}
	oversized := httptest.NewRequest(http.MethodPost, path, strings.NewReader(strings.Repeat(" ", openMausBotRoutineCreateBodyLimit+1)))
	oversized.Header.Set("Content-Type", "application/json")
	oversizedResponse := httptest.NewRecorder()
	router.ServeHTTP(oversizedResponse, oversized)
	if oversizedResponse.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized routine create body response = %d %s", oversizedResponse.Code, oversizedResponse.Body.String())
	}
	if service.createCalls != 1 {
		t.Fatalf("invalid create request reached service: calls=%d", service.createCalls)
	}
}

func TestOpenMausBotRoutineRunNowRouteUsesExpectedRevisionAndSafeProjection(t *testing.T) {
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	started := time.Date(2026, 12, 13, 1, 2, 3, 0, time.UTC)
	scheduled := started.Add(-time.Second)
	service := &openMausBotRoutineAPIServiceStub{runResult: app.OpenMausBotRoutineRunNowResult{
		BotID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", RoutineID: "routine-main-01",
		Run: app.OpenMausBotRoutineRun{ID: "run-main-01", Status: "running", ScheduledAt: scheduled, StartedAt: &started},
	}}
	router := newOpenMausBotRoutineAPITestRouter(t, service, &principal)
	path := "/api/bots/bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/routines/routine-main-01/runs"
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"request_id":"123e4567-e89b-42d3-a456-426614174000","expected_updated_at":1765590000123}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusCreated || response.Header().Get("Cache-Control") != "private, no-store" || service.runCalls != 1 {
		t.Fatalf("routine run route = %d %s %s calls=%d", response.Code, response.Header().Get("Cache-Control"), response.Body.String(), service.runCalls)
	}
	if service.lastPrincipal.UserID != principal.UserID || service.lastBotID != "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" ||
		service.runRoutineID != "routine-main-01" || service.runRequestID != "123e4567-e89b-42d3-a456-426614174000" || service.runExpectedAt != 1765590000123 {
		t.Fatalf("routine run route forwarded wrong input: %+v", service)
	}
	for _, private := range []string{"prompt", "attachments", "output", "error"} {
		if strings.Contains(response.Body.String(), private) {
			t.Fatalf("routine run response leaked %q: %s", private, response.Body.String())
		}
	}
	var result map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	run, ok := result["run"].(map[string]any)
	if !ok || result["bot_id"] != service.runResult.BotID || result["routine_id"] != service.runResult.RoutineID ||
		run["id"] != "run-main-01" || run["status"] != "running" || run["started_at"] == nil || run["finished_at"] != nil {
		t.Fatalf("routine manual run projection = %#v", result)
	}

	for _, invalid := range []string{
		`{"request_id":"123e4567-e89b-42d3-a456-426614174000","expected_updated_at":0}`,
		`{"request_id":"123e4567-e89b-42d3-a456-426614174000","expected_updated_at":1765590000123,"enabled":true}`,
	} {
		request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(invalid))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("invalid run body accepted: %d %s", response.Code, response.Body.String())
		}
	}
	if service.runCalls != 1 {
		t.Fatalf("invalid run request reached service: calls=%d", service.runCalls)
	}
}

func TestOpenMausBotRoutineRunNowRouteRejectsMalformedServiceProjection(t *testing.T) {
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	service := &openMausBotRoutineAPIServiceStub{runResult: app.OpenMausBotRoutineRunNowResult{
		BotID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", RoutineID: "routine-main-01",
		Run: app.OpenMausBotRoutineRun{ID: "run-main-01", Status: "future-status", ScheduledAt: time.Now().UTC()},
	}}
	router := newOpenMausBotRoutineAPITestRouter(t, service, &principal)
	path := "/api/bots/bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/routines/routine-main-01/runs"
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, path,
		strings.NewReader(`{"request_id":"123e4567-e89b-42d3-a456-426614174000","expected_updated_at":1765590000123}`))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("malformed runtime projection was reported as success: %d %s", response.Code, response.Body.String())
	}
}

var _ OpenMausBotRoutineService = (*openMausBotRoutineAPIServiceStub)(nil)
