package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain/identity"
)

func TestOpenMausBotTaskFeedDelegationLinkRequiresCompleteIdentity(t *testing.T) {
	row := app.OpenMausBotTaskFeedItem{
		ID: "opaque", BotID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", BotName: "Child", Title: "Review",
		Source: app.OpenMausBotTaskFeedHandoff, Status: "ended", StatusDetail: "done", ThreadID: "child_thread_01",
		MainBotID: "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", MainConversationID: "c1234567", DelegationID: "check_001",
	}
	stub := &openMausBotTaskFeedAPIServiceStub{page: app.OpenMausBotTaskFeedPage{
		Items: []app.OpenMausBotTaskFeedItem{row}, AsOf: time.Now().UTC(),
	}}
	router := newOpenMausBotTaskFeedAPITestRouter(t, stub, &identity.Principal{UserID: "u1234567"})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/bot-tasks", nil))
	var body struct {
		Items []map[string]any `json:"items"`
	}
	if recorder.Code != http.StatusOK || json.Unmarshal(recorder.Body.Bytes(), &body) != nil || len(body.Items) != 1 ||
		body.Items[0]["main_bot_id"] != row.MainBotID || body.Items[0]["main_conversation_id"] != row.MainConversationID ||
		body.Items[0]["delegation_id"] != row.DelegationID || body.Items[0]["conversation_id"] != nil {
		t.Fatalf("link: %s", recorder.Body.String())
	}
	for _, mutate := range []func(*app.OpenMausBotTaskFeedItem){
		func(v *app.OpenMausBotTaskFeedItem) { v.MainBotID = "" },
		func(v *app.OpenMausBotTaskFeedItem) { v.MainConversationID = v.ThreadID },
		func(v *app.OpenMausBotTaskFeedItem) { v.DelegationID = "invalid/assignment" },
		func(v *app.OpenMausBotTaskFeedItem) { v.Source = app.OpenMausBotTaskFeedWireTask },
	} {
		input := row
		mutate(&input)
		if validOpenMausBotTaskFeedResponseItem(input) {
			t.Fatalf("invalid link accepted: %+v", input)
		}
	}
}
