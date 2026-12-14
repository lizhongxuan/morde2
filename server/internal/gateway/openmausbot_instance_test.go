package gateway

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOpenMausBotInstanceColdRecovery(t *testing.T) {
	for _, scenario := range []string{"journal", "one marker", "two markers", "other owner", "missing marker", "other port", "symlink"} {
		t.Run(scenario, func(t *testing.T) {
			dataRoot, err := ensurePrivateDirectory(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			manager := &OpenMausBotManager{dataRoot: dataRoot}
			key := openMausBotUserKey(openMausBotMessageTestOwner)
			state, _, err := manager.readOrCreateState(key)
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(manager.dataRoot, key)
			journal := filepath.Join(root, "instance.next")
			next := state
			next.Capability = strings.Repeat("x", 43)
			if scenario == "other port" {
				next.Port++
			}
			if err := writeOpenMausBotState(journal, next); err != nil {
				t.Fatal(err)
			}
			for _, role := range []string{"data", "home"} {
				dir := filepath.Join(root, role)
				path := filepath.Join(dir, openMausBotOwnerFile)
				digest := openMausBotOwnerDigest(dir, state)
				if scenario == "two markers" || (role == "data" && scenario == "one marker") {
					digest = openMausBotOwnerDigest(dir, next)
				}
				if role == "home" {
					switch scenario {
					case "other owner":
						digest = openMausBotOwnerDigest(filepath.Join(root, "data"), state)
					case "missing marker":
						path = filepath.Join(dir, "unowned")
					case "symlink":
						if err := os.Symlink(journal, path); err != nil {
							t.Fatal(err)
						}
						continue
					}
				}
				if err := os.WriteFile(path, []byte(digest), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			actual, err := manager.rotateColdCapability(key, state)
			switch scenario {
			case "journal", "one marker", "two markers":
				if err != nil || actual == state || actual == next {
					t.Fatalf("interrupted rotation did not recover with a fresh credential: %v", err)
				}
				if _, err := os.Lstat(journal); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("journal left after successful rotation")
				}
				for _, role := range []string{"data", "home"} {
					dir := filepath.Join(root, role)
					if marker, err := openMausBotOwnerMarker(dir); err != nil || marker != openMausBotOwnerDigest(dir, actual) {
						t.Fatalf("invalid marker for %s after recovery", role)
					}
				}
			default:
				if err == nil || manager.verifyInstance(key, state) != nil {
					t.Fatal("invalid ownership or journal did not preserve the original binding")
				}
			}
		})
	}
}

func TestOpenMausBotInstanceDiscardsRevokedResponse(t *testing.T) {
	const owner = openMausBotMessageTestOwner
	for _, caller := range []string{"client", "observer", "proxy"} {
		started, release := make(chan struct{}), make(chan struct{})
		manager, _ := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			select {
			case <-release:
				_, _ = w.Write([]byte("stale"))
			case <-r.Context().Done():
			}
		}))
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		done := make(chan bool, 1)
		go func() {
			if caller == "proxy" {
				handler := manager.instances[openMausBotUserKey(owner)].handler
				bridge := httptest.NewServer(handler)
				defer bridge.Close()
				response, err := bridge.Client().Get(bridge.URL + "/api/bots")
				if err != nil {
					done <- false
					return
				}
				defer func() { _ = response.Body.Close() }()
				body, err := io.ReadAll(response.Body)
				done <- err == nil && response.StatusCode == http.StatusServiceUnavailable && !strings.Contains(string(body), "stale")
				return
			}
			if caller == "observer" {
				body, _, _, err := manager.doForRunningUser(ctx, owner, http.MethodGet, "/api/bots")
				done <- err != nil && len(body) == 0
				return
			}
			body, _, err := manager.doForUser(ctx, owner, http.MethodGet, "/api/bots", nil)
			done <- err != nil && len(body) == 0
		}()
		select {
		case <-started:
		case <-ctx.Done():
			cancel()
			t.Fatal("request did not start")
		}
		key := openMausBotUserKey(owner)
		state := manager.instances[key].state
		state.Capability = strings.Repeat("x", 43)
		replaceSyntheticOpenMausBotState(t, manager, key, state)
		close(release)
		if !<-done || ctx.Err() != nil {
			t.Errorf("%s: response from revoked instance was delivered or timed out", caller)
		}
		cancel()
	}
}

func TestOpenMausBotInstanceDoesNotProbeUnmarkedListener(t *testing.T) {
	const owner = openMausBotMessageTestOwner
	contacted := make(chan struct{}, 1)
	manager, server := newOpenMausBotMessageTestManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case contacted <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	manager.client = server.Client()
	manager.instances = make(map[string]*openMausBotManagedInstance)
	if _, err := manager.HandlerForUser(owner); err == nil {
		t.Error("attached a listener with no directory ownership proof")
	}
	select {
	case <-contacted:
		t.Error("sent a health probe to an unmarked listener")
	default:
	}
}

func TestOpenMausBotInstanceRotatesOnColdRestart(t *testing.T) {
	if os.Getenv("MORDE_OPENMAUSBOT_MANAGER_E2E") != "1" {
		t.Skip("set MORDE_OPENMAUSBOT_MANAGER_E2E=1 to start a synthetic local instance")
	}
	extraPath := t.TempDir()
	t.Setenv("PATH", extraPath+string(os.PathListSeparator)+os.Getenv("PATH"))
	project, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	options := OpenMausBotManagerOptions{
		ProjectRoot: project, DataRoot: t.TempDir(), StartupTimeout: 45 * time.Second,
		ModelGatewayURL: "http://127.0.0.1:8080/api/model/v1",
		ModelIDsForUser: func(string) ([]string, error) { return []string{"p1234567"}, nil },
	}
	newManager := func() *OpenMausBotManager {
		manager, err := NewOpenMausBotManager(options)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { stopTestManagerChildren(manager) })
		return manager
	}
	const owner = openMausBotMessageTestOwner
	key := openMausBotUserKey(owner)
	manager, observer, concurrent := newManager(), newManager(), newManager()
	if strings.Contains(manager.path, extraPath) {
		t.Error("the runtime inherited the Portal's search path")
	}
	if _, err := manager.HandlerForUser(owner); err != nil {
		t.Fatal(err)
	}
	first := manager.instances[key].state
	oldProxy, err := observer.HandlerForUser(owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.EnsureOpenMausBot(context.Background(), owner, openMausBotMessageTestBot, "Rotation", "synthetic"); err != nil {
		t.Fatal(err)
	}
	stopTestManagerChildren(manager)
	var callers sync.WaitGroup
	for _, portal := range []*OpenMausBotManager{manager, concurrent, manager, concurrent} {
		callers.Go(func() {
			handler, err := portal.HandlerForUser(owner)
			if err != nil {
				t.Errorf("restart: %v", err)
				return
			}
			if status, body := getSyntheticBotList(handler); status != http.StatusOK || !strings.Contains(body, openMausBotMessageTestBot) {
				t.Errorf("Bot did not survive rotation, HTTP %d", status)
			}
		})
	}
	callers.Wait()
	second := manager.instances[key].state
	if second == first || first.Port != second.Port || first.WebhookPort != second.WebhookPort || concurrent.instances[key].state != second {
		t.Fatal("concurrent restart did not produce a single new binding on the reserved ports")
	}
	if (manager.instances[key].process == nil) == (concurrent.instances[key].process == nil) {
		t.Fatal("expected exactly one Portal to own the new process")
	}
	if status, _ := getSyntheticBotList(oldProxy); status != http.StatusServiceUnavailable {
		t.Errorf("reattached stale proxy returned HTTP %d", status)
	}
	request, err := http.NewRequest(http.MethodGet, openMausBotAddress(first.Port)+"/api/bots", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set(OpenMausBotCapabilityHeader, first.Capability)
	if response, err := manager.client.Do(request); !errors.Is(err, errUnverifiedBotPeer) {
		if response != nil {
			_ = response.Body.Close()
		}
		t.Fatalf("manager did not reject a stale generation during authentication: %v", err)
	}
	// Exercise the runtime's own rejection independently of the manager.
	direct := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: rejectOpenMausBotRedirects}
	defer direct.CloseIdleConnections()
	response, err := direct.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Errorf("expired bridge capability returned HTTP %d", response.StatusCode)
	}
}
