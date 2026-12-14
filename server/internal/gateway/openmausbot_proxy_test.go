package gateway

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testOpenMausBotCapability = "morde_test_capability_0123456789abcdef"

func TestOpenMausBotProxyRejectsInvalidTargetsAndCapabilities(t *testing.T) {
	tests := []struct {
		name       string
		address    string
		capability string
	}{
		{name: "empty address", capability: testOpenMausBotCapability},
		{name: "empty capability", address: "http://127.0.0.1:48899"},
		{name: "short capability", address: "http://127.0.0.1:48899", capability: "short"},
		{name: "unsafe capability", address: "http://127.0.0.1:48899", capability: strings.Repeat("a", 31) + "\r\n"},
		{name: "https", address: "https://127.0.0.1:48899", capability: testOpenMausBotCapability},
		{name: "host name", address: "http://localhost:48899", capability: testOpenMausBotCapability},
		{name: "remote address", address: "http://192.0.2.1:48899", capability: testOpenMausBotCapability},
		{name: "missing port", address: "http://127.0.0.1", capability: testOpenMausBotCapability},
		{name: "invalid port", address: "http://127.0.0.1:70000", capability: testOpenMausBotCapability},
		{name: "userinfo", address: "http://user:pass@127.0.0.1:48899", capability: testOpenMausBotCapability},
		{name: "path", address: "http://127.0.0.1:48899/api", capability: testOpenMausBotCapability},
		{name: "query", address: "http://127.0.0.1:48899?x=1", capability: testOpenMausBotCapability},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NewOpenMausBotProxy(test.address, test.capability); err == nil {
				t.Fatal("NewOpenMausBotProxy accepted invalid address or capability")
			}
		})
	}
}

func TestOpenMausBotProxySanitizesClientHeadersAndResponse(t *testing.T) {
	receivedHeaders := make(chan http.Header, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeaders <- r.Header.Clone()
		w.Header().Set("Set-Cookie", "upstream_session=secret; Path=/")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	}))
	defer upstream.Close()

	handler, err := NewOpenMausBotProxy(upstream.URL, testOpenMausBotCapability)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	request, err := http.NewRequest(http.MethodGet, server.URL+"/api/bots", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer browser-session")
	request.Header.Set("Cookie", "ch_portal=browser-session")
	request.Header.Set("Referer", "https://portal.example/assistant")
	request.Header.Set("Forwarded", "for=203.0.113.8")
	request.Header.Set("X-Real-IP", "203.0.113.8")
	request.Header.Set("X-Forwarded-For", "203.0.113.8")
	request.Header.Set("X-Forwarded-Host", "portal.example")
	request.Header.Set("Sec-Fetch-Site", "cross-site")
	request.Header.Set(OpenMausBotCapabilityHeader, "attacker-supplied-capability")
	request.Header.Set("Origin", "https://portal.example")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Fatalf("proxy response = %d %q", response.StatusCode, body)
	}
	if got := response.Header.Values("Set-Cookie"); len(got) != 0 {
		t.Fatalf("upstream Set-Cookie escaped to caller: %#v", got)
	}
	if got := response.Header.Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("Cache-Control = %q", got)
	}
	var received http.Header
	select {
	case received = <-receivedHeaders:
	case <-time.After(time.Second):
		t.Fatal("upstream did not receive the proxied request")
	}
	if got := received.Get(OpenMausBotCapabilityHeader); got != testOpenMausBotCapability {
		t.Fatalf("upstream capability = %q", got)
	}
	for _, name := range []string{"Authorization", "Cookie", "Referer", "Forwarded", "X-Real-Ip", "X-Forwarded-For", "X-Forwarded-Host", "Sec-Fetch-Site"} {
		if got := received.Get(name); got != "" {
			t.Errorf("client header %s leaked upstream: %q", name, got)
		}
	}
	if got, want := received.Get("Origin"), upstream.URL; got != want {
		t.Errorf("upstream Origin = %q, want %q", got, want)
	}
}

func TestOpenMausBotProxyRemovesBrowserOriginForWebSocketUpgrade(t *testing.T) {
	receivedHeaders := make(chan http.Header, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeaders <- r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	handler, err := NewOpenMausBotProxy(upstream.URL, testOpenMausBotCapability)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	request, err := http.NewRequest(http.MethodGet, server.URL+"/api/bots/b1234567/browser/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", "websocket")
	request.Header.Set("Origin", "https://portal.example")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	var received http.Header
	select {
	case received = <-receivedHeaders:
	case <-time.After(time.Second):
		t.Fatal("upstream did not receive the websocket request")
	}
	if received.Get("Upgrade") != "websocket" {
		t.Fatalf("upstream did not receive websocket upgrade header: %#v", received)
	}
	if received.Get("Origin") != "" {
		t.Fatalf("browser Origin escaped to websocket upstream: %q", received.Get("Origin"))
	}
	if received.Get(OpenMausBotCapabilityHeader) != testOpenMausBotCapability {
		t.Fatal("upstream did not receive the bridge capability")
	}
}

func TestOpenMausBotProxyFlushesServerSentEvents(t *testing.T) {
	releaseSecondEvent := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseSecondEvent) }) }
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Error("upstream writer does not support flushing")
			return
		}
		_, _ = io.WriteString(w, "event: first\ndata: one\n\n")
		flusher.Flush()
		select {
		case <-releaseSecondEvent:
			_, _ = io.WriteString(w, "event: second\ndata: two\n\n")
			flusher.Flush()
		case <-r.Context().Done():
		}
	}))
	defer upstream.Close()
	defer release()

	handler, err := NewOpenMausBotProxy(upstream.URL, testOpenMausBotCapability)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE response = %d %q", response.StatusCode, response.Header.Get("Content-Type"))
	}
	reader := bufio.NewReader(response.Body)
	first := make(chan string, 1)
	readErr := make(chan error, 1)
	go func() {
		line, readErrValue := reader.ReadString('\n')
		first <- line
		readErr <- readErrValue
	}()
	select {
	case line := <-first:
		if err := <-readErr; err != nil || line != "event: first\n" {
			t.Fatalf("first SSE event line = %q, %v", line, err)
		}
	case <-time.After(time.Second):
		t.Fatal("first SSE event was buffered until the stream completed")
	}
	release()
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "event: second\ndata: two") {
		t.Fatalf("second SSE event was not delivered: %q", body)
	}
}

func TestOpenMausBotProxyReturnsSafeUnavailableResponse(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	address := upstream.URL
	upstream.Close()
	handler, err := NewOpenMausBotProxy(address, testOpenMausBotCapability)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	response, err := http.Get(server.URL + "/api/bots")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusBadGateway || !strings.Contains(string(body), `"code":"bot_engine_unavailable"`) || strings.Contains(string(body), "connect:") {
		t.Fatalf("unexpected unavailable response: %d %q", response.StatusCode, body)
	}
	if got := response.Header.Get("Cache-Control"); got != "private, no-store" {
		t.Fatalf("unavailable Cache-Control = %q", got)
	}
}
