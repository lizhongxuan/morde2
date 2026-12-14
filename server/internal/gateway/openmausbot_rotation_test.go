package gateway

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOpenMausBotRotationRejectsLegacyRuntime(t *testing.T) {
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeOpenMausBotJSON(w, http.StatusOK, `{"catalog_version":2}`)
	}))
	const owner = openMausBotMessageTestOwner
	key := openMausBotUserKey(owner)
	current := manager.instances[key].state
	for _, role := range []string{"data", "home"} {
		dir := filepath.Join(manager.dataRoot, key, role)
		if err := os.WriteFile(filepath.Join(dir, openMausBotOwnerFile), []byte(openMausBotOwnerDigest(dir, current)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := manager.RotateBridgeCapability(owner); err == nil || manager.verifyInstance(key, current) != nil {
		t.Fatal("unsupported runtime did not retain its original binding")
	}
	if err := manager.RotateBridgeCapability("u7654321"); err == nil {
		t.Fatal("rotation started an unattached instance")
	}
}

func TestOpenMausBotRotationLive(t *testing.T) {
	if os.Getenv("MORDE_OPENMAUSBOT_MANAGER_E2E") != "1" {
		t.Skip("set MORDE_OPENMAUSBOT_MANAGER_E2E=1 to exercise an isolated process")
	}
	const owner = openMausBotMessageTestOwner
	project, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	options := OpenMausBotManagerOptions{ProjectRoot: project, DataRoot: t.TempDir(), StartupTimeout: 45 * time.Second,
		ModelGatewayURL: "http://127.0.0.1:8080/api/model/v1", ModelIDsForUser: func(string) ([]string, error) { return []string{"p1234567"}, nil }}
	newManager := func() *OpenMausBotManager {
		manager, err := NewOpenMausBotManager(options)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { stopTestManagerChildren(manager) })
		return manager
	}
	manager, observer := newManager(), newManager()
	if _, err := manager.EnsureOpenMausBot(context.Background(), owner, openMausBotMessageTestBot, "Rotation", "synthetic"); err != nil {
		t.Fatal(err)
	}
	oldProxy, err := observer.HandlerForUser(owner)
	if err != nil {
		t.Fatal(err)
	}
	key := openMausBotUserKey(owner)
	instance := manager.instances[key]
	before, process := instance.state, instance.process
	if process == nil {
		t.Fatal("manager did not start a new child")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	request := func(path string, state openMausBotInstanceState) *http.Request {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, openMausBotAddress(state.Port)+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(OpenMausBotCapabilityHeader, state.Capability)
		return req
	}
	// Read directly from the child so the proxy's local revocation checks
	// cannot mask a leaked upstream event feed.
	client := &http.Client{Transport: &http.Transport{Proxy: nil}, CheckRedirect: rejectOpenMausBotRedirects}
	defer client.CloseIdleConnections()
	stream, err := client.Do(request("/api/events?frames=thread&screens=off", before))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Body.Close() }()
	if stream.StatusCode != http.StatusOK || !strings.HasPrefix(stream.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream failed: HTTP %d", stream.StatusCode)
	}
	closed := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, stream.Body)
		close(closed)
	}()
	if err := observer.RotateBridgeCapability(owner); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
		if ctx.Err() != nil {
			t.Fatal("event stream remained open until deadline")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the runtime retained an old event stream")
	}
	after := observer.instances[key].state
	if after.Port != before.Port || after.WebhookPort != before.WebhookPort || after.Capability == before.Capability {
		t.Fatal("rotation did not preserve ports and replace the credential")
	}
	if status, _ := getSyntheticBotList(oldProxy); status != http.StatusServiceUnavailable {
		t.Fatalf("old proxy accepted requests: HTTP %d", status)
	}
	response, err := client.Do(request("/api/bots", before))
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("old credential: HTTP %d", response.StatusCode)
	}
	for _, portal := range []*OpenMausBotManager{observer, manager, newManager()} {
		proxy, err := portal.HandlerForUser(owner)
		if err != nil {
			t.Fatal(err)
		}
		if status, body := getSyntheticBotList(proxy); status != http.StatusOK || !strings.Contains(body, openMausBotMessageTestBot) {
			t.Fatalf("rotated proxy did not retain the Bot: HTTP %d", status)
		}
	}
	if instance.process != process || instance.state != after {
		t.Fatal("process ownership changed during live rotation")
	}
	t.Log("same child and ports, old direct credential 403, stale proxy 503, original event stream disconnected, three managers read the original Bot")
}
