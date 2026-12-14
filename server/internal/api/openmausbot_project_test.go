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
	"morde/server/internal/domain/project"
)

type openMausBotProjectHTTPFixture struct {
	calls    int
	mismatch bool
}

func (f *openMausBotProjectHTTPFixture) RequireAccess(_ context.Context, p identity.Principal, id string, minimum project.Role) (project.Member, error) {
	if p.UserID != "u1234567" || id != "j1234567" || minimum != project.RoleViewer {
		return project.Member{}, domain.NewError(domain.CodeNotFound, "project not found")
	}
	return project.Member{UserID: p.UserID, ProjectID: id, Role: project.RoleMember, Version: 1}, nil
}
func (f *openMausBotProjectHTTPFixture) GetOpenMausBotProjectSpace(_ context.Context, actor, id string) (app.OpenMausBotProjectSpace, error) {
	f.calls++
	if f.mismatch {
		actor = "u7654321"
	}
	return app.OpenMausBotProjectSpace{ProjectID: id, ActorID: actor, Role: project.RoleMember, SpaceID: "00000000-0000-4000-b000-000000000001", BudgetConfigured: true}, nil
}

func TestOpenMausBotProjectSpaceHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	p := identity.Principal{UserID: "u1234567", Kind: identity.KindClient, Role: identity.RoleUser, TokenID: "t1234567", ClientInstallationID: "i1234567"}
	router.Use(func(c *gin.Context) { c.Set(principalKey, p); c.Next() })
	fixture := &openMausBotProjectHTTPFixture{}
	RegisterOpenMausBotProjectRoutes(router.Group("/api"), app.NewOpenMausBotProjectService(fixture, fixture))
	const path = "/api/projects/j1234567/openmausbot/space"
	request := func(method, url, body string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, url, strings.NewReader(body)))
		if w.Code != status || (method == http.MethodGet && !strings.Contains(w.Header().Get("Cache-Control"), "no-store")) {
			t.Fatalf("%s %s = %d, %s", method, url, w.Code, w.Body.String())
		}
		if status != http.StatusOK && strings.Contains(w.Body.String(), "budget_configured") {
			t.Fatal("disclosed project data on failure")
		}
		return w.Body.String()
	}
	body := request(http.MethodGet, path, "", http.StatusOK)
	var response map[string]any
	if err := json.Unmarshal([]byte(body), &response); err != nil || len(response) != 6 || response["space_id"] != "00000000-0000-4000-b000-000000000001" ||
		response["actor_id"] != p.UserID || response["project_id"] != "j1234567" || response["role"] != "member" ||
		response["budget_configured"] != true || response["conversation_enabled"] != false {
		t.Fatalf("unexpected response: %s", body)
	}
	request(http.MethodPost, path, "", http.StatusNotFound)
	request(http.MethodGet, path+"?actor_id=u7654321", "", http.StatusBadRequest)
	request(http.MethodGet, path, `{"project_id":"j9999999"}`, http.StatusBadRequest)
	request(http.MethodGet, strings.Replace(path, "j1234567", "j9999999", 1), "", http.StatusNotFound)
	p.Kind = identity.KindAPIKey
	request(http.MethodGet, path, "", http.StatusForbidden)
	p.Kind = identity.KindClient
	if fixture.calls != 1 {
		t.Fatal("invalid requests reached project storage")
	}
	fixture.mismatch = true
	request(http.MethodGet, path, "", http.StatusNotFound)
}
