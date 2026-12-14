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

const (
	openMausBotResourceAPIBotID       = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	openMausBotResourceAPIHostID      = "h1234567"
	openMausBotResourceAPIWorkspaceID = "w1234567"
)

type openMausBotResourceGrantServiceStub struct {
	items       []app.OpenMausBotResourceGrant
	listedBotID string
	putCommand  app.PutOpenMausBotResourceGrantCommand
	revokeCmd   app.RevokeOpenMausBotResourceGrantCommand
	listCalls   int
	putCalls    int
	revokeCalls int
	err         error
}

func (s *openMausBotResourceGrantServiceStub) List(_ context.Context, _ identity.Principal, botID string) ([]app.OpenMausBotResourceGrant, error) {
	s.listCalls++
	s.listedBotID = botID
	return append([]app.OpenMausBotResourceGrant(nil), s.items...), s.err
}

func (s *openMausBotResourceGrantServiceStub) Put(_ context.Context, _ identity.Principal, command app.PutOpenMausBotResourceGrantCommand) (app.OpenMausBotResourceGrant, error) {
	s.putCalls++
	s.putCommand = command
	return resourceGrantFromCommand(command, 1, nil), s.err
}

func (s *openMausBotResourceGrantServiceStub) Revoke(_ context.Context, _ identity.Principal, command app.RevokeOpenMausBotResourceGrantCommand) (app.OpenMausBotResourceGrant, error) {
	s.revokeCalls++
	s.revokeCmd = command
	return resourceGrantFromCommand(app.PutOpenMausBotResourceGrantCommand{
		BotID: command.BotID, HostID: command.HostID, WorkspaceID: command.WorkspaceID,
		ExpectedVersion: command.ExpectedVersion,
	}, command.ExpectedVersion+1, timePointer(time.Now().UTC())), s.err
}

func resourceGrantFromCommand(command app.PutOpenMausBotResourceGrantCommand, version int64, revokedAt *time.Time) app.OpenMausBotResourceGrant {
	now := time.Now().UTC()
	return app.OpenMausBotResourceGrant{
		OwnerID: "u1234567", BotID: command.BotID, HostID: command.HostID, WorkspaceID: command.WorkspaceID,
		Permissions: append([]app.OpenMausBotResourcePermission(nil), command.Permissions...), Version: version,
		CreatedAt: now, UpdatedAt: now, RevokedAt: revokedAt,
	}
}

func timePointer(value time.Time) *time.Time { return &value }

func openMausBotResourceGrantTestRouter(service OpenMausBotResourceGrantService) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(principalKey, identity.Principal{UserID: "u1234567", Kind: identity.KindSession})
		c.Next()
	})
	registerOpenMausBotResourceGrantRoutes(router.Group("/api"), service)
	return router
}

func TestOpenMausBotResourceGrantRoutesListPutAndRevokeExactScope(t *testing.T) {
	service := &openMausBotResourceGrantServiceStub{
		items: []app.OpenMausBotResourceGrant{resourceGrantFromCommand(app.PutOpenMausBotResourceGrantCommand{
			BotID: openMausBotResourceAPIBotID, HostID: openMausBotResourceAPIHostID,
			WorkspaceID: openMausBotResourceAPIWorkspaceID, Permissions: []app.OpenMausBotResourcePermission{app.OpenMausBotResourceRead},
		}, 2, nil)},
	}
	router := openMausBotResourceGrantTestRouter(service)
	path := "/api/bots/" + openMausBotResourceAPIBotID + "/resource-grants"

	listed := httptest.NewRecorder()
	router.ServeHTTP(listed, httptest.NewRequest(http.MethodGet, path, nil))
	if listed.Code != http.StatusOK || service.listCalls != 1 || service.listedBotID != openMausBotResourceAPIBotID {
		t.Fatalf("list resource grants = %d %s service=%#v", listed.Code, listed.Body, service)
	}
	var listBody openMausBotResourceGrantPageResponse
	if err := json.Unmarshal(listed.Body.Bytes(), &listBody); err != nil || listBody.BotID != openMausBotResourceAPIBotID || len(listBody.Items) != 1 ||
		listBody.Items[0].HostID != openMausBotResourceAPIHostID || listBody.Items[0].WorkspaceID != openMausBotResourceAPIWorkspaceID {
		t.Fatalf("resource grant list body = %#v, err=%v", listBody, err)
	}
	if strings.Contains(listed.Body.String(), "owner_id") {
		t.Fatalf("resource grant response exposed owner ID: %s", listed.Body)
	}

	putPath := path + "/" + openMausBotResourceAPIHostID + "/" + openMausBotResourceAPIWorkspaceID
	putRequest := httptest.NewRequest(http.MethodPut, putPath, strings.NewReader(`{"permissions":["read"],"expected_version":2}`))
	putRequest.Header.Set("Content-Type", "application/json")
	put := httptest.NewRecorder()
	router.ServeHTTP(put, putRequest)
	if put.Code != http.StatusOK || service.putCalls != 1 || service.putCommand.BotID != openMausBotResourceAPIBotID ||
		service.putCommand.HostID != openMausBotResourceAPIHostID || service.putCommand.WorkspaceID != openMausBotResourceAPIWorkspaceID ||
		service.putCommand.ExpectedVersion != 2 || len(service.putCommand.Permissions) != 1 || service.putCommand.Permissions[0] != app.OpenMausBotResourceRead {
		t.Fatalf("put resource grant = %d %s command=%#v", put.Code, put.Body, service.putCommand)
	}

	revokeRequest := httptest.NewRequest(http.MethodDelete, putPath+"?expected_version=3", nil)
	revoked := httptest.NewRecorder()
	router.ServeHTTP(revoked, revokeRequest)
	if revoked.Code != http.StatusOK || service.revokeCalls != 1 || service.revokeCmd.ExpectedVersion != 3 ||
		service.revokeCmd.BotID != openMausBotResourceAPIBotID || service.revokeCmd.HostID != openMausBotResourceAPIHostID ||
		service.revokeCmd.WorkspaceID != openMausBotResourceAPIWorkspaceID {
		t.Fatalf("revoke resource grant = %d %s command=%#v", revoked.Code, revoked.Body, service.revokeCmd)
	}
}

func TestOpenMausBotResourceGrantRoutesRejectUnavailablePermissions(t *testing.T) {
	service := &openMausBotResourceGrantServiceStub{}
	router := openMausBotResourceGrantTestRouter(service)
	path := "/api/bots/" + openMausBotResourceAPIBotID + "/resource-grants/" + openMausBotResourceAPIHostID + "/" + openMausBotResourceAPIWorkspaceID
	for _, permissions := range []string{`["write"]`, `["terminal"]`, `["ui"]`, `["read","terminal"]`} {
		req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(`{"permissions":`+permissions+`,"expected_version":0}`))
		req.Header.Set("Content-Type", "application/json")
		result := httptest.NewRecorder()
		router.ServeHTTP(result, req)
		if result.Code != http.StatusForbidden || service.putCalls != 0 || !strings.Contains(result.Body.String(), "forbidden") {
			t.Fatalf("unsupported grant %s: status=%d body=%s calls=%d", permissions, result.Code, result.Body, service.putCalls)
		}
	}
}

func TestOpenMausBotResourceGrantRoutesRejectUnknownFieldsAndMalformedVersions(t *testing.T) {
	service := &openMausBotResourceGrantServiceStub{}
	router := openMausBotResourceGrantTestRouter(service)
	base := "/api/bots/" + openMausBotResourceAPIBotID + "/resource-grants/" + openMausBotResourceAPIHostID + "/" + openMausBotResourceAPIWorkspaceID

	request := httptest.NewRequest(http.MethodPut, base, strings.NewReader(`{"permissions":["read"],"expected_version":0,"extra":true}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || service.putCalls != 0 {
		t.Fatalf("unknown field response = %d %s; put calls=%d", response.Code, response.Body, service.putCalls)
	}

	request = httptest.NewRequest(http.MethodPut, base, strings.NewReader(`{"permissions":["read"]}`))
	request.Header.Set("Content-Type", "application/json")
	response = httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || service.putCalls != 0 {
		t.Fatalf("missing version response = %d %s; put calls=%d", response.Code, response.Body, service.putCalls)
	}

	response = httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, base+"?expected_version=1&expected_version=2", nil))
	if response.Code != http.StatusBadRequest || service.revokeCalls != 0 {
		t.Fatalf("duplicate version response = %d %s; revoke calls=%d", response.Code, response.Body, service.revokeCalls)
	}
}
