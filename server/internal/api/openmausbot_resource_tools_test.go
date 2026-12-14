package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"morde/server/internal/app"
)

type openMausBotResourceToolCatalogStub struct {
	token string
	items []app.OpenMausBotResourceToolDefinition
	calls int
}

type openMausBotResourceToolExecutorStub struct {
	token     string
	toolCall  string
	name      string
	arguments json.RawMessage
	content   string
	calls     int
}

func (s *openMausBotResourceToolExecutorStub) Execute(_ context.Context, token, toolCallID, name string, arguments json.RawMessage) (string, error) {
	s.calls++
	s.token, s.toolCall, s.name = token, toolCallID, name
	s.arguments = append(json.RawMessage(nil), arguments...)
	return s.content, nil
}

func (s *openMausBotResourceToolCatalogStub) ListToolsForCapability(_ context.Context, token string) ([]app.OpenMausBotResourceToolDefinition, error) {
	s.calls++
	s.token = token
	return append([]app.OpenMausBotResourceToolDefinition(nil), s.items...), nil
}

func TestOpenMausBotResourceToolCatalogRequiresLocalCapabilityAndReturnsOpenAITools(t *testing.T) {
	service := &openMausBotResourceToolCatalogStub{items: []app.OpenMausBotResourceToolDefinition{{
		Name: "morde__file_read__h1234567__w1234567", Description: "Read an authorized file",
		Parameters: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`),
	}}}
	deps := newServices().deps()
	deps.OpenMausBotResourceTools = service
	router, err := New(deps, validOptions())
	if err != nil {
		t.Fatal(err)
	}
	token := "morde-resource-cap-v1." + strings.Repeat("a", 43)
	request := func(remote string, edit func(*http.Request)) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/model/v1/resource-tools", nil)
		req.Host = "portal.example.test"
		req.RemoteAddr = remote
		req.Header.Set(openMausBotResourceCapabilityHeaderName, token)
		if edit != nil {
			edit(req)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}

	response := request("127.0.0.1:12345", nil)
	if response.Code != http.StatusOK || service.calls != 1 || service.token != token {
		t.Fatalf("tool catalog = %d %s calls=%d", response.Code, response.Body, service.calls)
	}
	var body struct {
		Tools []struct {
			Type     string `json:"type"`
			Function struct {
				Name       string          `json:"name"`
				Parameters json.RawMessage `json:"parameters"`
			} `json:"function"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || len(body.Tools) != 1 ||
		body.Tools[0].Type != "function" || body.Tools[0].Function.Name != service.items[0].Name ||
		!json.Valid(body.Tools[0].Function.Parameters) || strings.Contains(response.Body.String(), token) {
		t.Fatalf("invalid OpenAI tool catalog response: %#v err=%v body=%s", body, err, response.Body)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("tool catalog cache policy = %q", response.Header().Get("Cache-Control"))
	}

	for name, edit := range map[string]func(*http.Request){
		"remote":        nil,
		"forwarded":     func(req *http.Request) { req.Header.Set("X-Forwarded-For", "127.0.0.1") },
		"authorization": func(req *http.Request) { req.Header.Set("Authorization", "Bearer anything") },
		"cookie":        func(req *http.Request) { req.Header.Set("Cookie", "morde_session=anything") },
		"origin":        func(req *http.Request) { req.Header.Set("Origin", "https://portal.example.test") },
		"query":         func(req *http.Request) { req.URL.RawQuery = "extra=1" },
		"chunked body": func(req *http.Request) {
			req.ContentLength = -1
			req.TransferEncoding = []string{"chunked"}
		},
		"duplicate capability": func(req *http.Request) {
			req.Header.Add(openMausBotResourceCapabilityHeaderName, token)
		},
	} {
		remote := "127.0.0.1:12345"
		if name == "remote" {
			remote = "192.0.2.5:12345"
		}
		blocked := request(remote, edit)
		if blocked.Code != http.StatusUnauthorized || service.calls != 1 {
			t.Errorf("%s request = %d %s calls=%d", name, blocked.Code, blocked.Body, service.calls)
		}
	}
}

func TestOpenMausBotResourceToolCatalogRejectsInvalidProviderSchema(t *testing.T) {
	service := &openMausBotResourceToolCatalogStub{items: []app.OpenMausBotResourceToolDefinition{{
		Name: "morde__file_read__h1234567__w1234567", Description: "Read", Parameters: json.RawMessage(`{`),
	}}}
	deps := newServices().deps()
	deps.OpenMausBotResourceTools = service
	router, err := New(deps, validOptions())
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/model/v1/resource-tools", nil)
	req.Host = "portal.example.test"
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set(openMausBotResourceCapabilityHeaderName, "morde-resource-cap-v1."+strings.Repeat("a", 43))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	if response.Code != http.StatusBadGateway {
		t.Fatalf("invalid provider schema = %d %s", response.Code, response.Body)
	}
}

func TestOpenMausBotResourceToolExecuteRequiresLocalCapabilityAndReturnsBoundedContent(t *testing.T) {
	service := &openMausBotResourceToolExecutorStub{content: "file text"}
	deps := newServices().deps()
	deps.OpenMausBotResourceExecutor = service
	router, err := New(deps, validOptions())
	if err != nil {
		t.Fatal(err)
	}
	token := "morde-resource-cap-v1." + strings.Repeat("a", 43)
	body := `{"tool_call_id":"call_12345678","name":"morde__file_read__h1234567__w1234567","arguments":{"path":"README.md"}}`
	request := func(remote string, edit func(*http.Request)) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/model/v1/resource-tools/execute", strings.NewReader(body))
		req.Host = "portal.example.test"
		req.RemoteAddr = remote
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(openMausBotResourceCapabilityHeaderName, token)
		if edit != nil {
			edit(req)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}

	response := request("127.0.0.1:12345", nil)
	var decoded struct {
		OK      bool   `json:"ok"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil || response.Code != http.StatusOK || !decoded.OK || decoded.Content != "file text" ||
		service.calls != 1 || service.token != token || service.toolCall != "call_12345678" || service.name != "morde__file_read__h1234567__w1234567" ||
		string(service.arguments) != `{"path":"README.md"}` || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("execute response=%d %#v calls=%d args=%s err=%v", response.Code, decoded, service.calls, service.arguments, err)
	}

	for name, edit := range map[string]func(*http.Request){
		"remote":        nil,
		"forwarded":     func(req *http.Request) { req.Header.Set("Forwarded", "for=127.0.0.1") },
		"authorization": func(req *http.Request) { req.Header.Set("Authorization", "Bearer anything") },
		"cookie":        func(req *http.Request) { req.Header.Set("Cookie", "morde_session=anything") },
		"origin":        func(req *http.Request) { req.Header.Set("Origin", "https://portal.example.test") },
		"query":         func(req *http.Request) { req.URL.RawQuery = "extra=1" },
		"chunked body": func(req *http.Request) {
			req.ContentLength = -1
			req.TransferEncoding = []string{"chunked"}
		},
		"duplicate capability": func(req *http.Request) { req.Header.Add(openMausBotResourceCapabilityHeaderName, token) },
		"wrong content type":   func(req *http.Request) { req.Header.Set("Content-Type", "text/plain") },
	} {
		remote := "127.0.0.1:12345"
		if name == "remote" {
			remote = "192.0.2.5:12345"
		}
		blocked := request(remote, edit)
		if blocked.Code < 400 || blocked.Code >= 500 || service.calls != 1 {
			t.Errorf("%s request = %d %s calls=%d", name, blocked.Code, blocked.Body, service.calls)
		}
	}
}

func TestOpenMausBotResourceToolExecuteRejectsUnknownRequestFields(t *testing.T) {
	service := &openMausBotResourceToolExecutorStub{}
	deps := newServices().deps()
	deps.OpenMausBotResourceExecutor = service
	router, err := New(deps, validOptions())
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/model/v1/resource-tools/execute",
		strings.NewReader(`{"tool_call_id":"call_12345678","name":"morde__file_read__h1234567__w1234567","arguments":{"path":"README.md"},"host_id":"h9999999"}`))
	req.Host = "portal.example.test"
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(openMausBotResourceCapabilityHeaderName, "morde-resource-cap-v1."+strings.Repeat("a", 43))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	if response.Code != http.StatusBadRequest || service.calls != 0 {
		t.Fatalf("unknown field request = %d %s calls=%d", response.Code, response.Body, service.calls)
	}
}
