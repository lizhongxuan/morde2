package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"morde/server/internal/domain/identity"
)

type openMausRevocationVerifier struct{ revoked atomic.Bool }

func (v *openMausRevocationVerifier) VerifySession(context.Context, string) (identity.Principal, error) {
	if v.revoked.Load() {
		return identity.Principal{}, identity.ErrInvalidCredential
	}
	return identity.Principal{UserID: "owner", ClientInstallationID: "i1234567"}, nil
}

func (v *openMausRevocationVerifier) VerifyClient(ctx context.Context, credential string) (identity.Principal, error) {
	return v.VerifySession(ctx, credential)
}

func TestOpenMausBotPublicCatchAllRouteIsAbsent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	options := validOptions()
	options.OpenMausBotMode = true
	router, err := New(newServices().deps(), options)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range router.Routes() {
		if route.Path == "/api/bot-engine/*path" {
			t.Fatalf("public OpenMausBot catch-all route remains registered for %s", route.Method)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(method, "/api/bot-engine/bots/example", nil))
		if response.Code != http.StatusNotFound {
			t.Errorf("%s /api/bot-engine/bots/example = %d, want 404", method, response.Code)
		}
	}
}

func TestOpenMausBotLegacyMessagesAreNotDispatched(t *testing.T) {
	for _, route := range []string{"/api/conversations/:id/messages", "/api/projects/:id/conversations/:conversation_id/messages",
		"/api/conversations/:id/messages/:message_id/retry-processing", "/api/projects/:id/conversations/:conversation_id/messages/:message_id/retry-processing",
		"/api/conversations/:id/messages/:message_id/variants", "/api/projects/:id/conversations/:conversation_id/messages/:message_id/variants"} {
		if !legacyBotMutationRoute(http.MethodPost, route) || legacyBotMutationRoute(http.MethodGet, route) {
			t.Fatalf("incorrect legacy route protection: %s", route)
		}
	}
	if legacyBotMutationRoute(http.MethodPost, "/api/tasks") {
		t.Fatal("non-Bot task submission must remain available")
	}
	if legacyBotMutationRoute(http.MethodPost, "/api/projects") {
		t.Fatal("project management should remain available")
	}
}

func TestOpenMausBotBusinessEventContextCancelsOnCredentialRevocation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, kind := range []identity.Kind{identity.KindSession, identity.KindClient} {
		t.Run(string(kind), func(t *testing.T) {
			verifier := &openMausRevocationVerifier{}
			bot := &openMausBotProxy{verifier: verifier, revalidateEvery: 10 * time.Millisecond}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/api/bots/bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/conversations/c1234567/events", nil)
			if kind == identity.KindSession {
				c.Request.AddCookie(&http.Cookie{Name: portalCookieName, Value: "test-session"})
			} else {
				c.Request.Header.Set("Authorization", "Bearer test-client")
			}
			principal := identity.Principal{UserID: "owner", Kind: kind, ClientInstallationID: "i1234567"}
			ctx, cancel, ok := bot.requestContext(c, principal)
			if !ok {
				t.Fatal("valid fixture credential was rejected")
			}
			defer cancel()
			verifier.revoked.Store(true)
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
				t.Fatal("revoked credential kept a business event stream open")
			}
		})
	}
}
