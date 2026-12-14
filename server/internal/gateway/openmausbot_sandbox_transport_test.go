package gateway

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOpenMausBotSandboxRejectsImpostorBeforeSendingCredentials(t *testing.T) {
	challenges := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" || r.Method != http.MethodGet || r.ContentLength != 0 ||
			r.Header.Get(OpenMausBotCapabilityHeader) != "" || r.Header.Get(openMausBotModelCapabilityHeader) != "" {
			t.Error("unverified listener received protected request data")
		}
		select {
		case challenges <- r.Header.Get("X-Morde-Bridge-Challenge"):
		default:
			t.Error("unexpected request to unverified listener")
		}
		w.Header().Set("X-Morde-Bridge-Proof", strings.Repeat("0", 64))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client := &http.Client{Transport: openMausBotPeerTransport{headerTimeout: time.Second}}
	for range 2 {
		req, err := http.NewRequest(http.MethodPost, server.URL+"/api/bots", strings.NewReader("synthetic"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(OpenMausBotCapabilityHeader, testOpenMausBotManagerCapability)
		req.Header.Set(openMausBotModelCapabilityHeader, "synthetic")
		resp, err := client.Do(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		if !errors.Is(err, errUnverifiedBotPeer) {
			t.Fatalf("unverified server accepted: %v", err)
		}
	}
	if len(challenges) != 2 {
		t.Fatal("missing authentication challenges")
	}
	first, second := <-challenges, <-challenges
	if len(first) != 64 || len(second) != 64 || first == second {
		t.Fatal("expected fresh challenge per connection")
	}
}
