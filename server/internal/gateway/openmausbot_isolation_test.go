package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"morde/server/internal/app"
)

func syntheticOpenMausBotManager(t *testing.T, ownerID string, server *httptest.Server, capability string) *OpenMausBotManager {
	t.Helper()
	port, err := listenerPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	root, err := ensurePrivateDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager := &OpenMausBotManager{dataRoot: root, instances: make(map[string]*openMausBotManagedInstance),
		client: &http.Client{Transport: server.Client().Transport, Timeout: openMausBotHealthTimeout, CheckRedirect: rejectOpenMausBotRedirects},
	}
	key := openMausBotUserKey(ownerID)
	state, _, err := manager.readOrCreateState(key)
	if err != nil {
		t.Fatal(err)
	}
	manager.releasePortReservation(state.Port, key)
	state.Port, state.Capability = port, capability
	if err := manager.claimPortReservation(port, key); err != nil {
		t.Fatal(err)
	}
	replaceSyntheticOpenMausBotState(t, manager, key, state)
	proxy, err := NewOpenMausBotProxy(server.URL, state.Capability)
	if err != nil {
		t.Fatal(err)
	}
	manager.instances[key] = &openMausBotManagedInstance{handler: manager.boundProxy(proxy, key, state, nil), state: state, checked: time.Now()}
	return manager
}

func replaceSyntheticOpenMausBotState(t *testing.T, manager *OpenMausBotManager, key string, state openMausBotInstanceState) {
	t.Helper()
	path := filepath.Join(manager.dataRoot, key, "instance.json")
	if err := writeOpenMausBotState(path+".next", state); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".next", path); err != nil {
		t.Fatal(err)
	}
}

func TestOpenMausBotIsolationRejectsChangedBinding(t *testing.T) {
	for _, name := range []string{"changed capability", "missing reservation", "swapped directory", "shared state", "oversized state"} {
		t.Run(name, func(t *testing.T) {
			manager, _ := newOpenMausBotMessageTestManager(t, http.NotFoundHandler())
			key := openMausBotUserKey(openMausBotMessageTestOwner)
			proxy, err := manager.HandlerForUser(openMausBotMessageTestOwner)
			if err != nil {
				t.Fatal(err)
			}
			state := manager.instances[key].state
			path := filepath.Join(manager.dataRoot, key, "instance.json")
			switch name {
			case "changed capability":
				state.Capability = strings.Repeat("x", 43)
				replaceSyntheticOpenMausBotState(t, manager, key, state)
			case "missing reservation":
				manager.releasePortReservation(state.WebhookPort, key)
			case "swapped directory":
				other := openMausBotUserKey("u7654321")
				if _, _, err := manager.readOrCreateState(other); err != nil {
					t.Fatal(err)
				}
				dir := filepath.Join(manager.dataRoot, key, "data")
				if err := os.Remove(dir); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(manager.dataRoot, other, "data"), dir); err != nil {
					t.Fatal(err)
				}
			case "shared state":
				if err := os.Chmod(path, 0o644); err != nil {
					t.Fatal(err)
				}
			case "oversized state":
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, append(data, strings.Repeat(" ", 4096)...), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if status, _ := getSyntheticBotList(proxy); status != http.StatusServiceUnavailable {
				t.Errorf("previously issued proxy returned HTTP %d", status)
			}
			if _, err := manager.HandlerForUser(openMausBotMessageTestOwner); err == nil {
				t.Error("cached proxy still available")
			}
			if _, running, _ := manager.runningStateForUser(openMausBotMessageTestOwner); running {
				t.Error("background observer still attached")
			}
		})
	}
}

func TestOpenMausBotIsolationRevokesQuietStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/bots/"+openMausBotMessageTestBot {
			writeOpenMausBotJSON(w, http.StatusOK, openMausBotMessageBotEnvelope())
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"kind\":\"hello\",\"cursor\":\"a1b2c3d4:1\"}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	key := openMausBotUserKey(openMausBotMessageTestOwner)
	calls := 0
	err := manager.StreamOpenMausBotEvents(ctx, openMausBotMessageTestOwner, openMausBotMessageTestBot, openMausBotMessageTestThread, "", func(app.OpenMausBotRuntimeEvent) error {
		calls++
		state := manager.instances[key].state
		state.Capability = strings.Repeat("x", 43)
		replaceSyntheticOpenMausBotState(t, manager, key, state)
		return nil
	})
	if err == nil || ctx.Err() != nil || calls != 1 {
		t.Fatalf("quiet stream not revoked: err=%v parent=%v events=%d", err, ctx.Err(), calls)
	}
}

func TestOpenMausBotIsolationStopsBufferedFrames(t *testing.T) {
	for _, reject := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		frames := "data: {\"kind\":\"hello\",\"cursor\":\"a1b2c3d4:1\"}\n\ndata: {\"kind\":\"ping\"}\n\n"
		calls := 0
		err := consumeOpenMausBotSSE(ctx, strings.NewReader(frames), "", "", "", func(app.OpenMausBotRuntimeEvent) error {
			calls++
			if reject {
				return context.Canceled
			}
			cancel()
			return nil
		})
		cancel()
		if !errors.Is(err, context.Canceled) || calls != 1 {
			t.Errorf("reject=%t: err=%v events=%d", reject, err, calls)
		}
	}
}

func TestOpenMausBotIsolationConcurrentOwnersAndCopiedState(t *testing.T) {
	root, err := ensurePrivateDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager := &OpenMausBotManager{dataRoot: root}
	keys := []string{openMausBotUserKey("u1234567"), openMausBotUserKey("u7654321")}
	states := make([]openMausBotInstanceState, len(keys))
	results := make(chan error, len(keys))
	for i, key := range keys {
		go func() {
			state, _, err := manager.readOrCreateState(key)
			states[i] = state
			results <- err
		}()
	}
	for range keys {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if t.Failed() {
		return
	}
	if states[0].Capability == states[1].Capability || states[0].Port == states[1].Port {
		t.Fatal("concurrent owners shared runtime state")
	}
	replaceSyntheticOpenMausBotState(t, manager, keys[0], states[1])
	if _, _, err := manager.readOrCreateState(keys[0]); err == nil {
		t.Fatal("adopted another owner's state")
	}
	if err := manager.verifyInstance(keys[1], states[1]); err != nil {
		t.Fatalf("original owner's reservations changed: %v", err)
	}
	manager.releasePortReservation(states[1].Port, keys[1])
	if _, _, err := manager.readOrCreateState(keys[0]); err == nil {
		t.Fatal("reclaimed another owner's missing reservation")
	}
	if _, err := os.Stat(filepath.Join(root, "ports", fmt.Sprintf("%d.lock", states[1].Port))); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("reading copied state created a port reservation")
	}
}

func TestOpenMausBotIsolationRejectsReplacedRootBeforeWriting(t *testing.T) {
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "instances")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	manager := &OpenMausBotManager{dataRoot: link}
	if _, _, err := manager.readOrCreateState(openMausBotUserKey("u1234567")); err == nil {
		t.Fatal("followed a replaced instance root")
	}
	if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
		t.Fatal("wrote outside the instance root")
	}
}
