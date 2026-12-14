package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"morde/server/internal/app"
)

type routineAuthorityStub struct {
	token     string
	execution *openMausBotExecutionVerifierStub
}

func (s routineAuthorityStub) Authorize(_ context.Context, scope app.OpenMausBotRoutineScope, bridge string) (string, error) {
	if bridge != "synthetic-bridge" || scope.OwnerID != "u1234567" || scope.RunID != "run-1" {
		return "", errors.New("invalid scope")
	}
	return s.token, nil
}

func (s routineAuthorityStub) BindActive(_ context.Context, token string) (app.OpenMausBotRoutineModelCapability, error) {
	if token != s.token || !s.execution.active {
		return app.OpenMausBotRoutineModelCapability{}, errors.New("unavailable")
	}
	return app.OpenMausBotRoutineModelCapability{OwnerID: "u1234567", TurnID: "synthetic-turn", RuntimeExecutionID: "execution-id"}, nil
}

func TestOpenMausBotRoutineAuthorizationIsLoopbackOnlyAndWithholdsExpiredResult(t *testing.T) {
	execution := &openMausBotExecutionVerifierStub{active: true}
	authority := routineAuthorityStub{token: app.OpenMausBotRoutineModelCapabilityPrefix + strings.Repeat("a", 43), execution: execution}
	deps := newServices().deps()
	deps.RoutineAuthority = authority
	deps.ModelGateway = endingOpenMausBotModelGateway{execution: execution}
	router, err := New(deps, validOptions())
	if err != nil {
		t.Fatal(err)
	}
	const bridge = "X-Morde-OpenMausBot-Capability"
	request := func(path, body string, prepare func(*http.Request)) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Content-Type", "application/json")
		if path == "/api"+routineAuthorizationPath {
			req.Header.Set(bridge, "synthetic-bridge")
		} else {
			req.Header.Set("Authorization", "Bearer "+authority.token)
			req.Header.Set("Idempotency-Key", "routine-model-test")
		}
		if prepare != nil {
			prepare(req)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}
	const scope = `{"ownerId":"u1234567","botId":"synthetic","routineId":"plan","runId":"run-1","threadId":"thread-01"}`
	const path = "/api" + routineAuthorizationPath
	ok := request(path, scope, nil)
	if ok.Code != http.StatusOK || ok.Header().Get("Cache-Control") != "no-store" || !strings.Contains(ok.Body.String(), authority.token) {
		t.Fatalf("issue status %d", ok.Code)
	}
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.RemoteAddr = "192.0.2.1:2345" },
		func(r *http.Request) { r.Header.Add("X-Forwarded-For", "127.0.0.1") },
		func(r *http.Request) { r.Header.Add(bridge, "duplicate") },
		func(r *http.Request) { r.Header.Del(bridge) },
		func(r *http.Request) { r.Header.Add("Cookie", "unexpected=1") },
		func(r *http.Request) { r.Header.Set(bridge, "wrong") },
	} {
		if response := request(path, scope, change); response.Code != http.StatusUnauthorized {
			t.Fatalf("invalid admission status %d", response.Code)
		}
	}
	if response := request(path, `{"ownerId":"u1234567","runId":"bad","runId":"run-1"}`, nil); response.Code != http.StatusBadRequest {
		t.Fatalf("duplicate key status %d", response.Code)
	}
	if response := request("/api/model-connections", "{}", nil); response.Code != http.StatusUnauthorized && response.Code != http.StatusForbidden {
		t.Fatalf("used routine token outside model route: %d", response.Code)
	}
	const model = `{"model":"p1234567","messages":[{"role":"user","content":"synthetic"}],"stream":true}`
	response := request("/api/model/v1/chat/completions", model, nil)
	if execution.active || response.Code != http.StatusUnauthorized || strings.Contains(response.Body.String(), "must not be delivered") {
		t.Fatalf("result leaked after routine stopped, status %d", response.Code)
	}
}
