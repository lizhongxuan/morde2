package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"morde/server/internal/app"
	"morde/server/internal/domain/identity"
)

type conversationActionFixture struct {
	*openMausBotBusinessServiceStub
	forks   int
	pref    app.PatchOpenMausBotPreferencesCommand
	preview app.OpenMausBotWorkspaceFilesQuery
}

func (f *conversationActionFixture) ListConversationPreferences(_ context.Context, p identity.Principal, id string) ([]app.OpenMausBotConversation, error) {
	return []app.OpenMausBotConversation{
		{ID: "c1234567", OwnerID: p.UserID, BotID: id, State: app.OpenMausBotConversationActive, Mark: app.OpenMausBotConversationPinned},
		{ID: "c7654321", OwnerID: p.UserID, BotID: id, RuntimeID: "private-thread"},
	}, nil
}

func (f *conversationActionFixture) PatchConversationPreferences(_ context.Context, _ identity.Principal, cmd app.PatchOpenMausBotPreferencesCommand) (app.OpenMausBotConversation, error) {
	f.pref = cmd
	return app.OpenMausBotConversation{ID: cmd.ConversationID, BotID: cmd.BotID, Mark: app.OpenMausBotConversationPinned}, nil
}

func (f *conversationActionFixture) ForkConversation(_ context.Context, _ identity.Principal, cmd app.ForkOpenMausBotConversationCommand) (app.OpenMausBotConversation, bool, error) {
	f.forks++
	return app.OpenMausBotConversation{ID: "c7654321", BotID: cmd.BotID, RuntimeID: "private-thread"}, f.forks > 1, nil
}

func (f *conversationActionFixture) ReadConversationWorkspaceFiles(_ context.Context, _ identity.Principal, q app.OpenMausBotWorkspaceFilesQuery) (app.OpenMausBotWorkspaceFilePage, error) {
	f.preview = q
	return app.OpenMausBotWorkspaceFilePage{Items: []app.OpenMausBotWorkspaceFileReference{}, Revision: 7}, nil
}

func TestOpenMausBotConversationActionsHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service := &conversationActionFixture{openMausBotBusinessServiceStub: &openMausBotBusinessServiceStub{}}
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(principalKey, identity.Principal{UserID: "u1234567", Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"})
		c.Next()
	})
	registerOpenMausBotRoutes(router.Group("/api"), service, nil)
	const botID = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const root = "/api/bots/" + botID
	const path = root + "/conversations/c1234567"
	request := func(method, target, body string, status int, keys ...string) string {
		t.Helper()
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		for _, key := range keys {
			r.Header.Add("Idempotency-Key", key)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != status || strings.Contains(w.Body.String(), "private-thread") || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("%s %s: %d %s", method, target, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	items := request(http.MethodGet, root+"/conversation-preferences", "", http.StatusOK)
	if strings.Contains(items, "c7654321") || !strings.Contains(items, `"participant_bot_ids":[]`) {
		t.Fatalf("unexpected preferences: %s", items)
	}
	request(http.MethodPatch, path+"/preferences", `{"mark":"pinned"}`, http.StatusOK)
	if service.pref.ParticipantBotIDs != nil || service.pref.Mark == nil || *service.pref.Mark != app.OpenMausBotConversationPinned {
		t.Fatal("mark changed roster")
	}
	request(http.MethodPatch, path+"/preferences", `{"participant_bot_ids":[]}`, http.StatusOK)
	if service.pref.ParticipantBotIDs == nil || service.pref.Mark != nil {
		t.Fatal("explicit empty roster omitted")
	}
	const key = "fork-message-0001"
	request(http.MethodPost, path+"/forks", "", http.StatusBadRequest)
	request(http.MethodPost, path+"/forks", "", http.StatusBadRequest, key, key)
	request(http.MethodPost, path+"/forks", "{}", http.StatusBadRequest, key)
	request(http.MethodPost, path+"/forks?latest=true", "", http.StatusBadRequest, key)
	request(http.MethodPost, path+"/forks", "", http.StatusCreated, key)
	request(http.MethodPost, path+"/forks", "", http.StatusOK, key)
	request(http.MethodPost, path+"/workspace-files", `{"path":"private.txt"}`, http.StatusBadRequest)
	if service.preview.BotID != "" {
		t.Fatal("unexpected direct path read")
	}
	request(http.MethodPost, path+"/workspace-files", `{"host_id":"h1234567","workspace_id":"w1234567","revision":7}`, http.StatusOK)
	if q := service.preview; q.BotID != botID || q.ConversationID != "c1234567" || q.Revision == nil || *q.Revision != 7 {
		t.Fatal("lost workspace file scope")
	}
}
