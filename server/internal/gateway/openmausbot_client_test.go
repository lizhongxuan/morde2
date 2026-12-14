package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"morde/server/internal/domain"
)

func TestOpenMausBotGetMapsOnlyHTTPNotFoundToDomainCode(t *testing.T) {
	ownerID := "u1234567"
	botID := "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	tests := []struct {
		name         string
		status       int
		body         string
		wantNotFound bool
	}{
		{name: "authoritative 404", status: http.StatusNotFound, body: `{"error":"missing"}`, wantNotFound: true},
		{name: "server error", status: http.StatusInternalServerError, body: `{"error":"unavailable"}`},
		{name: "malformed success response", status: http.StatusOK, body: `{`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/bots/"+botID || r.URL.Query().Get("messages") != "0" {
					t.Errorf("unexpected runtime request: %s %s", r.Method, r.URL.String())
				}
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			manager := openMausBotGETTestManager(t, ownerID, server)
			_, err := manager.GetOpenMausBot(context.Background(), ownerID, botID)
			if err == nil {
				t.Fatal("GetOpenMausBot returned no error")
			}
			if got := domain.CodeOf(err) == domain.CodeNotFound; got != test.wantNotFound {
				t.Fatalf("domain not_found=%t, want %t; error=%v", got, test.wantNotFound, err)
			}
			if test.wantNotFound && !errors.Is(err, errOpenMausBotNotFound) {
				t.Fatalf("typed not-found error lost compatibility sentinel: %v", err)
			}
		})
	}
}

func TestOpenMausBotGetTimeoutIsNotNotFound(t *testing.T) {
	ownerID := "u1234567"
	botID := "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()
	manager := openMausBotGETTestManager(t, ownerID, server)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	if _, err := manager.GetOpenMausBot(ctx, ownerID, botID); domain.CodeOf(err) == domain.CodeNotFound {
		t.Fatalf("timeout was classified as Bot absence: %v", err)
	}
}

func openMausBotGETTestManager(t *testing.T, ownerID string, server *httptest.Server) *OpenMausBotManager {
	t.Helper()
	port, err := listenerPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	key := openMausBotUserKey(ownerID)
	return &OpenMausBotManager{instances: map[string]*openMausBotManagedInstance{
		key: {
			handler: http.NotFoundHandler(),
			state:   openMausBotInstanceState{Port: port, Capability: testOpenMausBotManagerCapability},
			checked: time.Now(),
		},
	}}
}
