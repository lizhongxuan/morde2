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

type openMausBotSettingsAPIServiceStub struct {
	value         app.OpenMausBotSettingsSummary
	err           error
	lastPrincipal identity.Principal
	lastBotID     string
}

func (s *openMausBotSettingsAPIServiceStub) GetSettingsSummary(_ context.Context, principal identity.Principal, botID string) (app.OpenMausBotSettingsSummary, error) {
	s.lastPrincipal, s.lastBotID = principal, botID
	return s.value, s.err
}

func newOpenMausBotSettingsAPITestRouter(t *testing.T, service OpenMausBotSettingsSummaryService, principal *identity.Principal) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	if principal != nil {
		router.Use(func(c *gin.Context) {
			c.Set(principalKey, *principal)
			c.Next()
		})
	}
	registerOpenMausBotSettingsRoutes(router.Group("/api"), service)
	return router
}

func TestOpenMausBotSettingsSummaryRouteReturnsSafeProjection(t *testing.T) {
	const botID = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	service := &openMausBotSettingsAPIServiceStub{value: app.OpenMausBotSettingsSummary{BotID: botID, DisplayName: "Synthetic Bot",
		ModelID: "claude-sonnet-5", Skills: []app.OpenMausBotSettingsSkill{{Name: "lookup", Enabled: true}}, SkillsComplete: true,
		MemoryIndexBytes: 128}}
	router := newOpenMausBotSettingsAPITestRouter(t, service, &principal)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/bots/"+botID+"/settings-summary", nil))
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("settings summary response = %d, %s, %s", response.Code, response.Header().Get("Cache-Control"), response.Body.String())
	}
	if service.lastPrincipal.UserID != principal.UserID || service.lastBotID != botID {
		t.Fatalf("route forwarded wrong owner or Bot: %+v", service)
	}
	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["bot_id"] != botID || body["display_name"] != "Synthetic Bot" || body["model_id"] != "claude-sonnet-5" ||
		body["memory_index_bytes"] != float64(128) || body["skills_complete"] != true || body["tools_available"] != false {
		t.Fatalf("settings summary body = %#v", body)
	}
	if !strings.Contains(response.Body.String(), `"skills":[{"name":"lookup","enabled":true}]`) ||
		!strings.Contains(response.Body.String(), `"tools":[]`) || !strings.Contains(response.Body.String(), `"tools_blocked_by":["T09","T10"]`) {
		t.Fatalf("settings summary omitted stable collections or dependency marker: %s", response.Body.String())
	}
	for _, forbidden := range []string{"secret", "api_key", "memory_text", "command", "arguments", "connector_credentials", "runtime_id"} {
		if strings.Contains(response.Body.String(), forbidden) {
			t.Fatalf("settings summary contains forbidden field %q: %s", forbidden, response.Body.String())
		}
	}

	service.value.Skills = nil
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/bots/"+botID+"/settings-summary", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"skills":[]`) {
		t.Fatalf("empty skills collection = %d %s", response.Code, response.Body.String())
	}
}

func TestOpenMausBotSettingsSummaryRouteRejectsMissingPrincipalAndBadBotID(t *testing.T) {
	service := &openMausBotSettingsAPIServiceStub{}
	router := newOpenMausBotSettingsAPITestRouter(t, service, nil)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/bots/bad/settings-summary", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("missing principal response = %d, %s", response.Code, response.Body.String())
	}
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	router = newOpenMausBotSettingsAPITestRouter(t, service, &principal)
	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/bots/bad/settings-summary", nil))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("bad Bot id response = %d, %s", response.Code, response.Body.String())
	}
}

var _ OpenMausBotSettingsSummaryService = (*openMausBotSettingsAPIServiceStub)(nil)

type modelSelectionAPIStub struct {
	openMausBotSettingsAPIServiceStub
	enabled bool
	calls   int
	model   string
}

func (s *modelSelectionAPIStub) OpenMausBotModelWriteEnabled() bool { return s.enabled }

func (s *modelSelectionAPIStub) SetBotModel(_ context.Context, principal identity.Principal, botID, modelID string) error {
	s.calls++
	s.lastPrincipal, s.lastBotID, s.model = principal, botID, modelID
	if modelID == "p7654321" {
		return domain.NewError(domain.CodeForbidden, "not available")
	}
	return nil
}

func TestOpenMausBotSetModelOnlyAcceptsManagedSelection(t *testing.T) {
	const botID = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const path = "/api/bots/" + botID + "/model"
	const body = `{"instanceId":"morde","model":"p1234567"}`
	principal := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	if !clientCredentialRoute(http.MethodPatch, "/api/bots/:id/model") || !clientCredentialRoute(http.MethodGet, "/api/bots/:id/settings-summary") ||
		clientCredentialRoute(http.MethodPut, "/api/bots/:id/model") {
		t.Fatal("wrong desktop model routes")
	}
	for _, tc := range []struct {
		name          string
		user          *identity.Principal
		enabled       bool
		body          string
		status, calls int
	}{
		{"auth", nil, true, body, 401, 0},
		{"disabled", &principal, false, body, 503, 0},
		{"provider", &principal, true, `{"instanceId":"other","model":"p1234567"}`, 400, 0},
		{"unknown field", &principal, true, `{"instanceId":"morde","model":"p1234567","key":"secret"}`, 400, 0},
		{"bad model", &principal, true, `{"instanceId":"morde","model":"raw"}`, 400, 0},
		{"unavailable", &principal, true, `{"instanceId":"morde","model":"p7654321"}`, 403, 1},
		{"ok", &principal, true, body, 200, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &modelSelectionAPIStub{enabled: tc.enabled}
			router := newOpenMausBotSettingsAPITestRouter(t, service, tc.user)
			response := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPatch, path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(response, req)
			if response.Code != tc.status || service.calls != tc.calls || response.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatalf("status %d calls %d body %s", response.Code, service.calls, response.Body)
			}
			if tc.status == 200 && (service.lastPrincipal.UserID != principal.UserID || service.lastBotID != botID || service.model != "p1234567" ||
				response.Body.String() != `{"bot":{"id":"`+botID+`","modelSelection":`+body+`}}`) {
				t.Fatalf("unexpected target or projection: %s", response.Body)
			}
		})
	}
}

type writableSettings struct {
	*openMausBotSettingsAPIServiceStub
	writes int
}

func (s *writableSettings) SetBotMemory(_ context.Context, principal identity.Principal, id string, enabled bool) error {
	s.writes++
	s.lastPrincipal = principal
	s.lastBotID = id
	s.value.MemoryEnabled = &enabled
	return nil
}

func TestOpenMausBotSettingsMemoryRejectsInvalidChanges(t *testing.T) {
	const id = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const path = "/api/bots/" + id + "/memory-mode"
	actor := identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	service := &writableSettings{openMausBotSettingsAPIServiceStub: &openMausBotSettingsAPIServiceStub{}}
	router := newOpenMausBotSettingsAPITestRouter(t, service, &actor)
	for _, test := range []struct {
		suffix, body string
		want         int
	}{
		{"", `{}`, 400}, {"", `{"enabled":null}`, 400}, {"", `{"enabled":true,"host":"h1234567"}`, 400},
		{"?force=true", `{"enabled":true}`, 400}, {"", `{"enabled":false}`, 204},
	} {
		req := httptest.NewRequest(http.MethodPatch, path+test.suffix, strings.NewReader(test.body))
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		if out.Code != test.want {
			t.Errorf("memory update status=%d want=%d", out.Code, test.want)
		}
	}
	if service.writes != 1 || service.lastBotID != id || service.lastPrincipal.UserID != actor.UserID || service.value.MemoryEnabled == nil || *service.value.MemoryEnabled {
		t.Fatal("wrong memory update")
	}
}
