package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"morde/server/internal/app"
	"morde/server/internal/domain/identity"
)

type modelGatewayIdempotencyTestService struct {
	callCount int
	call      app.ModelCall
}

func (s *modelGatewayIdempotencyTestService) Complete(_ context.Context, call app.ModelCall) (app.ModelResponse, error) {
	s.callCount++
	s.call = call
	return app.ModelResponse{Text: "ok"}, nil
}

func (*modelGatewayIdempotencyTestService) CheckModelCapability(context.Context, identity.Principal, string, string, string) (app.ModelCapabilities, error) {
	return app.ModelCapabilities{}, nil
}

func TestModelGatewayIdempotencyKeyRequiredExactlyOnce(t *testing.T) {
	service := &modelGatewayIdempotencyTestService{}
	deps := newServices().deps()
	deps.ModelGateway = service
	router, err := New(deps, validOptions())
	if err != nil {
		t.Fatal(err)
	}
	client, _, err := identity.NewCredential(identity.KindClient, testTokenID)
	if err != nil {
		t.Fatal(err)
	}

	requestBody := `{"model":"p1234567","messages":[{"role":"user","content":"hi"}]}`
	invalidHeaders := []struct {
		name   string
		values []string
	}{
		{name: "missing"},
		{name: "duplicate", values: []string{"model-call-0001", "model-call-0001"}},
		{name: "comma joined", values: []string{"model-call-0001, model-call-0002"}},
		{name: "too short", values: []string{"short"}},
		{name: "invalid character", values: []string{"model,call-0001"}},
		{name: "too long", values: []string{strings.Repeat("a", 129)}},
	}
	for _, test := range invalidHeaders {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/model/v1/chat/completions", strings.NewReader(requestBody))
			req.Host = "portal.example.test"
			req.RemoteAddr = "192.0.2.1:12345"
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+client)
			for _, value := range test.values {
				req.Header.Add("Idempotency-Key", value)
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("invalid idempotency key = %d %s", response.Code, response.Body)
			}
			if service.callCount != 0 {
				t.Fatalf("invalid idempotency key dispatched %d model calls", service.callCount)
			}
		})
	}

	req := httptest.NewRequest(http.MethodPost, "/api/model/v1/chat/completions", strings.NewReader(requestBody))
	req.Host = "portal.example.test"
	req.RemoteAddr = "192.0.2.1:12345"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+client)
	req.Header.Set("Idempotency-Key", "model-call-0001")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	if response.Code != http.StatusOK || service.callCount != 1 || service.call.CallID != "model-call-0001" ||
		service.call.Principal.Kind != identity.KindClient {
		t.Fatalf("valid request = %d %s, call count=%d, call=%#v", response.Code, response.Body, service.callCount, service.call)
	}
}
