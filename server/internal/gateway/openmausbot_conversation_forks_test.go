package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOpenMausBotConversationActionsAllowlist(t *testing.T) {
	const prefix = "/api/bots/bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/tasks/"
	const path = prefix + "thread_1234/forks"
	if !validOpenMausBotClientPath(path) || !validOpenMausBotClientMethod(http.MethodPost, path) {
		t.Fatal("fork path unavailable")
	}
	for _, verb := range []string{http.MethodGet, http.MethodPatch, http.MethodDelete} {
		if validOpenMausBotClientMethod(verb, path) {
			t.Errorf("allowed %s on fork", verb)
		}
	}
	for _, candidate := range []string{path + "?", path + "?latest=true", prefix + "../forks", prefix + "x/forks", path + "/other"} {
		if validOpenMausBotClientPath(candidate) {
			t.Errorf("allowed invalid fork path %q", candidate)
		}
	}
}

func TestOpenMausBotConversationActionsForkRuntimeIdentity(t *testing.T) {
	const ownerID = "u1234567"
	const botID = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const source = "thread_source_001"
	const branch = "thread_fork_002"
	for _, tc := range []struct {
		name, bot, thread string
		accept            bool
	}{
		{"accepted", botID, branch, true},
		{"same thread", botID, source, false},
		{"wrong Bot", "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", branch, false},
		{"missing thread", botID, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil || r.Method != http.MethodPost || r.URL.RequestURI() != "/api/bots/"+botID+"/tasks/"+source+"/forks" || string(body) != `{"latest":true}` {
					t.Error("unexpected fork request")
				}
				w.WriteHeader(http.StatusCreated)
				_, _ = io.WriteString(w, `{"bot":{"id":"`+tc.bot+`"},"task":{"threadId":"`+tc.thread+`","title":"synthetic branch"}}`)
			}))
			defer server.Close()
			manager := openMausBotGETTestManager(t, ownerID, server)
			got, err := manager.ForkOpenMausBotConversation(context.Background(), ownerID, botID, source)
			if tc.accept && (err != nil || got.ID != branch || got.Title != "synthetic branch") {
				t.Fatalf("fork receipt: %v", err)
			}
			if !tc.accept && (err == nil || got.ID != "") {
				t.Fatal("accepted a mismatched fork receipt")
			}
		})
	}
}
