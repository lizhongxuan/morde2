package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

const testOpenMausBotManagerCapability = "morde_test_manager_capability_0123456789"

func TestOpenMausBotManagerSeparatesUsersAndPersistsState(t *testing.T) {
	root, err := ensurePrivateDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager := &OpenMausBotManager{dataRoot: root}
	firstKey := openMausBotUserKey("u1234567")
	secondKey := openMausBotUserKey("u7654321")
	if firstKey == secondKey || firstKey == "u1234567" || len(firstKey) != 64 {
		t.Fatalf("user instance key is not a stable opaque SHA-256 value: %q", firstKey)
	}

	first, found, err := manager.readOrCreateState(firstKey)
	if err != nil || found {
		t.Fatalf("create first instance state: found=%t err=%v", found, err)
	}
	second, found, err := manager.readOrCreateState(secondKey)
	if err != nil || found {
		t.Fatalf("create second instance state: found=%t err=%v", found, err)
	}
	if first.Capability == second.Capability || first.Port == second.Port || first.WebhookPort == second.WebhookPort {
		t.Fatal("different Morde users must have distinct capabilities and ports")
	}

	for _, userKey := range []string{firstKey, secondKey} {
		for _, name := range []string{userKey, filepath.Join(userKey, "data"), filepath.Join(userKey, "home")} {
			info, err := os.Stat(filepath.Join(root, name))
			if err != nil {
				t.Fatalf("stat private instance path %q: %v", name, err)
			}
			if got := info.Mode().Perm(); got != 0o700 {
				t.Errorf("directory %q mode = %04o, want 0700", name, got)
			}
		}
		statePath := filepath.Join(root, userKey, "instance.json")
		info, err := os.Stat(statePath)
		if err != nil {
			t.Fatalf("stat instance state: %v", err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("instance state mode = %04o, want 0600", got)
		}
	}

	reloaded, found, err := manager.readOrCreateState(firstKey)
	if err != nil || !found || reloaded != first {
		t.Fatalf("reuse persisted instance state: found=%t same=%t err=%v", found, reloaded == first, err)
	}
}

func TestOpenMausBotManagerRefusesDataWithoutState(t *testing.T) {
	root, err := ensurePrivateDirectory(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := openMausBotUserKey("u1234567")
	data := filepath.Join(root, key, "data")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "bots.json"), []byte("synthetic existing state"), 0o600); err != nil {
		t.Fatal(err)
	}
	manager := &OpenMausBotManager{dataRoot: root}
	if _, _, err := manager.readOrCreateState(key); err == nil || !strings.Contains(err.Error(), "without instance state") {
		t.Fatalf("existing untracked data should fail closed, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, key, "instance.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("untracked data unexpectedly received a new state file: %v", err)
	}
}

func TestOpenMausBotInstanceStateIsPrivateAtomicAndStrict(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "instance.json")
	state := openMausBotInstanceState{
		Version: openMausBotInstanceStateVersion, Port: 51001, WebhookPort: 51002,
		Capability: testOpenMausBotManagerCapability,
	}
	if err := writeOpenMausBotState(path, state); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("instance state permissions = %v, %v", info, err)
	}
	loaded, found, err := readOpenMausBotState(path)
	if err != nil || !found || loaded != state {
		t.Fatalf("read state: found=%t equal=%t err=%v", found, loaded == state, err)
	}
	if err := writeOpenMausBotState(path, state); err == nil {
		t.Fatal("state writer overwrote an existing capability")
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".openmausbot-state-") {
			t.Fatalf("temporary state file unexpectedly remains: %q", entry.Name())
		}
	}

	malformed := filepath.Join(root, "malformed.json")
	if err := os.WriteFile(malformed, []byte(`{"version":1,"port":51001,"webhook_port":51002,"capability":"`+testOpenMausBotManagerCapability+`"} {}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, found, err := readOpenMausBotState(malformed); err == nil || found {
		t.Fatalf("trailing state content was accepted: found=%t err=%v", found, err)
	}
}

func TestOpenMausBotInstanceStateRejectsSymlinks(t *testing.T) {
	if runtimeWindows() {
		t.Skip("symlink creation requires platform privileges on Windows")
	}
	root := t.TempDir()
	target := filepath.Join(root, "target.json")
	if err := os.WriteFile(target, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "instance.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	if _, found, err := readOpenMausBotState(link); err == nil || found {
		t.Fatalf("symlink state was accepted: found=%t err=%v", found, err)
	}
}

func TestOpenMausBotManagerPassesOnlyRuntimeAllowlist(t *testing.T) {
	manager := &OpenMausBotManager{path: "/usr/bin:/bin", lang: "C.UTF-8", tz: "UTC", modelGatewayURL: "http://127.0.0.1:8080/api/model/v1"}
	state := openMausBotInstanceState{Port: 51001, WebhookPort: 51002, Capability: testOpenMausBotManagerCapability}
	env := manager.commandEnvironment(state, strings.Repeat("a", 64), []string{"p1234567", "p7654321"})
	allowed := map[string]bool{
		"PATH": true, "LANG": true, "TZ": true,
		"MORDE_OPENMAUSBOT_DATA_DIR": true, "MORDE_OPENMAUSBOT_HOME": true,
		"MORDE_OPENMAUSBOT_PORT": true, "MORDE_OPENMAUSBOT_WEBHOOK_PORT": true,
		"MORDE_OPENMAUSBOT_BRIDGE_TOKEN": true,
		"OMB_MORDE_MODEL_GATEWAY_URL":    true, "OMB_MORDE_MODEL_IDS": true,
	}
	seen := make(map[string]bool)
	for _, variable := range env {
		name, _, ok := strings.Cut(variable, "=")
		if !ok || !allowed[name] {
			t.Errorf("runtime environment contains an unapproved variable: %q", name)
		}
		seen[name] = true
	}
	for name := range allowed {
		if !seen[name] {
			t.Errorf("runtime environment missing %q", name)
		}
	}
	values := make(map[string]string)
	for _, variable := range env {
		name, value, _ := strings.Cut(variable, "=")
		values[name] = value
	}
	if values["OMB_MORDE_MODEL_GATEWAY_URL"] != "http://127.0.0.1:8080/api/model/v1" || values["OMB_MORDE_MODEL_IDS"] != "p1234567,p7654321" {
		t.Fatalf("Morde model gateway settings = URL %q IDs %q", values["OMB_MORDE_MODEL_GATEWAY_URL"], values["OMB_MORDE_MODEL_IDS"])
	}
}

func TestOpenMausBotModelGatewayURLMustBeLoopback(t *testing.T) {
	for _, value := range []string{"https://portal.test/api/model/v1", "http://10.0.0.2:8080/api/model/v1", "http://127.0.0.1:0/api/model/v1", "http://127.0.0.1:8080/api/model/v1?x=1"} {
		if err := validateOpenMausBotModelGatewayURL(value); err == nil {
			t.Errorf("accepted unsafe Morde model gateway URL %q", value)
		}
	}
	if err := validateOpenMausBotModelGatewayURL("http://127.0.0.1:8080/api/model/v1"); err != nil {
		t.Fatalf("rejected loopback Morde model gateway URL: %v", err)
	}
}

func TestOpenMausBotManagerRefreshesPerUserModelCatalogWithBridgeCapability(t *testing.T) {
	var requests int
	var latest []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if r.Header.Get(OpenMausBotCapabilityHeader) != testOpenMausBotManagerCapability {
				t.Error("version probe omitted capability")
			}
			_, _ = w.Write([]byte(`{"catalog_version":2}`))
			return
		}
		requests++
		if r.Method != http.MethodPut || r.URL.Path != "/api/morde/model-catalog" || r.Header.Get(OpenMausBotCapabilityHeader) != testOpenMausBotManagerCapability {
			t.Errorf("catalog refresh request = %s %s capability=%q", r.Method, r.URL.Path, r.Header.Get(OpenMausBotCapabilityHeader))
		}
		var body struct {
			ModelIDs []string `json:"model_ids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode catalog refresh: %v", err)
		}
		latest = body.ModelIDs
		_, _ = w.Write([]byte(`{"catalog_version":2}`))
	}))
	defer server.Close()
	port, err := listenerPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	manager := &OpenMausBotManager{
		modelGatewayURL: "http://127.0.0.1:8080/api/model/v1",
		modelIDsForUser: func(string) ([]string, error) { return []string{"p1234567"}, nil },
		client:          server.Client(),
	}
	state := openMausBotInstanceState{Port: port, Capability: testOpenMausBotManagerCapability}
	instance := &openMausBotManagedInstance{}
	first := openMausBotModelCatalog{ModelIDs: []string{"p1234567"}, ToolIDs: []string{}, VisionIDs: []string{}}
	if err := manager.syncModelCatalog(state, first, instance); err != nil {
		t.Fatal(err)
	}
	if requests != 1 || !equalOpenMausBotStrings(latest, []string{"p1234567"}) || !instance.modelCatalogReady {
		t.Fatalf("initial catalog sync = calls %d IDs %v ready %t", requests, latest, instance.modelCatalogReady)
	}
	if err := manager.syncModelCatalog(state, first, instance); err != nil || requests != 1 {
		t.Fatalf("unchanged catalog caused another update: calls=%d err=%v", requests, err)
	}
	first.ToolIDs = []string{"p1234567"}
	if err := manager.syncModelCatalog(state, first, instance); err != nil || requests != 2 {
		t.Fatalf("capability-only change failed to refresh: calls=%d err=%v", requests, err)
	}
	if err := manager.syncModelCatalog(state, openMausBotModelCatalog{ModelIDs: []string{"p7654321"}}, instance); err != nil || requests != 3 || !equalOpenMausBotStrings(latest, []string{"p7654321"}) {
		t.Fatalf("changed catalog sync = calls %d IDs %v err %v", requests, latest, err)
	}
}

func TestOpenMausBotManagerRejectsLegacyRuntimeBeforeCatalogMutation(t *testing.T) {
	puts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			puts++
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
	defer server.Close()
	port, err := listenerPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	manager := &OpenMausBotManager{modelGatewayURL: "http://127.0.0.1:8080/api/model/v1", modelIDsForUser: func(string) ([]string, error) { return nil, nil }, client: server.Client()}
	instance := &openMausBotManagedInstance{}
	err = manager.syncModelCatalog(openMausBotInstanceState{Port: port, Capability: testOpenMausBotManagerCapability}, openMausBotModelCatalog{ModelIDs: []string{"p1234567"}}, instance)
	if err == nil || puts != 0 || instance.modelCatalogReady {
		t.Fatalf("legacy runtime accepted or mutated: err=%v puts=%d ready=%t", err, puts, instance.modelCatalogReady)
	}
}

func TestOpenMausBotManagerRechecksVersionWhenRuntimeIsReplaced(t *testing.T) {
	legacy, puts := false, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if legacy {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Method == http.MethodPut {
			puts++
		}
		_, _ = w.Write([]byte(`{"catalog_version":2}`))
	}))
	defer server.Close()
	port, err := listenerPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	manager := &OpenMausBotManager{modelGatewayURL: "http://127.0.0.1:8080/api/model/v1", modelIDsForUser: func(string) ([]string, error) { return nil, nil }, client: server.Client()}
	instance := &openMausBotManagedInstance{}
	state := openMausBotInstanceState{Port: port, Capability: testOpenMausBotManagerCapability}
	catalog := openMausBotModelCatalog{ModelIDs: []string{"p1234567"}}
	if err := manager.syncModelCatalog(state, catalog, instance); err != nil {
		t.Fatal(err)
	}
	legacy = true
	if err := manager.syncModelCatalog(state, catalog, instance); err == nil || puts != 1 || instance.modelCatalogReady {
		t.Fatalf("replaced legacy runtime accepted or mutated: err=%v puts=%d ready=%t", err, puts, instance.modelCatalogReady)
	}
}

func TestOpenMausBotManagerStartsLegacyRuntimeWithoutModelIDs(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is unavailable")
	}
	if err := checkNodeVersion(node); err != nil {
		t.Skipf("Node.js 24 or newer unavailable: %v", err)
	}
	root := t.TempDir()
	projectRoot := filepath.Join(root, "project")
	if err := os.MkdirAll(filepath.Join(projectRoot, "scripts"), 0o700); err != nil {
		t.Fatal(err)
	}
	// The fixture behaves like an old runtime: it ignores catalog metadata,
	// records its startup environment and has no version-discovery endpoint.
	launcher := `import { createServer } from "node:http";
import { writeFileSync } from "node:fs";
import { join } from "node:path";
writeFileSync(join(process.env.MORDE_OPENMAUSBOT_DATA_DIR, "bootstrap-model-ids"), process.env.OMB_MORDE_MODEL_IDS ?? "(missing)");
createServer((req, res) => {
  if (req.url === "/api/health") { res.writeHead(200, {"content-type":"application/json"}); res.end('{"app":"openmausbot"}'); return; }
  res.writeHead(405); res.end();
}).listen(Number(process.env.MORDE_OPENMAUSBOT_PORT), "127.0.0.1");`
	if err := os.WriteFile(filepath.Join(projectRoot, "scripts", "start-openmausbot.mjs"), []byte(launcher), 0o600); err != nil {
		t.Fatal(err)
	}
	manager, err := NewOpenMausBotManager(OpenMausBotManagerOptions{ProjectRoot: projectRoot, DataRoot: filepath.Join(root, "instances"), NodeBinary: node,
		StartupTimeout: 10 * time.Second, ModelGatewayURL: "http://127.0.0.1:8080/api/model/v1", ModelIDsForUser: func(string) ([]string, error) { return []string{"p1234567"}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer stopTestManagerChildren(manager)
	if _, err := manager.HandlerForUser("u1234567"); err == nil {
		t.Fatal("legacy runtime was accepted")
	}
	ids, err := os.ReadFile(filepath.Join(manager.dataRoot, openMausBotUserKey("u1234567"), "data", "bootstrap-model-ids"))
	if err != nil {
		t.Fatal(err)
	}
	if string(ids) != "" {
		t.Fatalf("legacy runtime received startup model IDs: %q", ids)
	}
}

func TestOpenMausBotManagerHealthCheckUsesCapability(t *testing.T) {
	const capability = "morde_test_health_capability_0123456789"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(OpenMausBotCapabilityHeader) != capability {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"app": "openmausbot"})
	}))
	defer server.Close()

	port, err := listenerPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	manager := &OpenMausBotManager{client: server.Client()}
	state := openMausBotInstanceState{Port: port, Capability: capability}
	healthy, err := manager.instanceHealthy(state)
	if err != nil || !healthy {
		t.Fatalf("authenticated health check: healthy=%t err=%v", healthy, err)
	}
	state.Capability = "morde_test_wrong_capability_0123456789"
	healthy, err = manager.instanceHealthy(state)
	if err != nil || healthy {
		t.Fatalf("invalid capability health check: healthy=%t err=%v", healthy, err)
	}
}

func TestOpenMausBotManagerHealthCheckDoesNotForwardCapabilityOnRedirect(t *testing.T) {
	if runtimeWindows() {
		t.Skip("OpenMausBot manager requires POSIX directory permissions")
	}
	root := t.TempDir()
	projectRoot := filepath.Join(root, "project")
	if err := os.MkdirAll(filepath.Join(projectRoot, "scripts"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectRoot, "scripts", "start-openmausbot.mjs"), []byte("// synthetic launcher\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(root, "node")
	if err := os.WriteFile(node, []byte("#!/bin/sh\nprintf 'v24.0.0\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	manager, err := NewOpenMausBotManager(OpenMausBotManagerOptions{
		ProjectRoot: projectRoot, DataRoot: filepath.Join(root, "data"), NodeBinary: node,
	})
	if err != nil {
		t.Fatal(err)
	}
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirected.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"app":"openmausbot"}`))
	}))
	defer target.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	port, err := listenerPort(redirect.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	healthy, err := manager.instanceHealthy(openMausBotInstanceState{Port: port, Capability: testOpenMausBotManagerCapability})
	if err != nil || healthy || redirected.Load() != 0 {
		t.Fatalf("redirected health check: healthy=%t redirects=%d err=%v", healthy, redirected.Load(), err)
	}
}

func TestOpenMausBotManagerRejectsMissingRuntimeBeforeCreatingData(t *testing.T) {
	root := t.TempDir()
	projectRoot := filepath.Join(root, "project")
	if err := os.MkdirAll(projectRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	dataRoot := filepath.Join(root, "data")
	if _, err := NewOpenMausBotManager(OpenMausBotManagerOptions{ProjectRoot: projectRoot, DataRoot: dataRoot, NodeBinary: filepath.Join(root, "missing-node")}); err == nil {
		t.Fatal("manager accepted a missing OpenMausBot launcher or Node runtime")
	}
	if _, err := os.Stat(dataRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed runtime configuration created its data root: %v", err)
	}
	if _, err := NewOpenMausBotManager(OpenMausBotManagerOptions{ProjectRoot: "relative", DataRoot: dataRoot}); err == nil {
		t.Fatal("manager accepted a relative project root")
	}
}

func TestOpenMausBotManagerRejectsInvalidUserBeforeFilesystemAccess(t *testing.T) {
	manager := &OpenMausBotManager{dataRoot: filepath.Join(t.TempDir(), "data")}
	if _, err := manager.HandlerForUser("../../someone"); err == nil {
		t.Fatal("manager accepted an invalid Morde user id")
	}
	if _, err := os.Stat(manager.dataRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid user id touched the instance root: %v", err)
	}
}

func TestOpenMausBotManagerStartsTwoIsolatedRuntimes(t *testing.T) {
	if os.Getenv("MORDE_OPENMAUSBOT_MANAGER_E2E") != "1" {
		t.Skip("set MORDE_OPENMAUSBOT_MANAGER_E2E=1 to start local synthetic OpenMausBot processes")
	}
	nodeBinary, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is not installed")
	}
	projectRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(projectRoot, "runtime", "openmausbot", "node_modules")); err != nil {
		t.Skip("vendored OpenMausBot dependencies are not installed")
	}
	managerOptions := OpenMausBotManagerOptions{
		ProjectRoot:     projectRoot,
		DataRoot:        t.TempDir(),
		NodeBinary:      nodeBinary,
		StartupTimeout:  45 * time.Second,
		ModelGatewayURL: "http://127.0.0.1:8080/api/model/v1",
		ModelIDsForUser: func(userID string) ([]string, error) {
			switch userID {
			case "u1234567":
				return []string{"p1234567", "p2222222"}, nil
			case "u7654321":
				return []string{"p7654321", "p3333333"}, nil
			default:
				return nil, nil
			}
		},
	}
	manager, err := NewOpenMausBotManager(managerOptions)
	if err != nil {
		t.Skipf("local OpenMausBot runtime is unavailable: %v", err)
	}
	defer stopTestManagerChildren(manager)

	users := []string{"u1234567", "u7654321"}
	botIDs := []string{"bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
	modelIDs := []string{"p1234567", "p7654321"}
	selected := []string{"p2222222", "p3333333"}
	states := make([]openMausBotInstanceState, 0, len(users))
	for _, userID := range users {
		handler, err := manager.HandlerForUser(userID)
		if err != nil {
			t.Fatalf("start runtime for synthetic user %q: %v", userID, err)
		}
		status, body := getSyntheticBotList(handler)
		if status != http.StatusOK || strings.TrimSpace(body) == "" {
			t.Fatalf("user %q Bot list = %d %q", userID, status, body)
		}
		index := len(states)
		botID := botIDs[index]
		modelID := modelIDs[index]
		otherModelID := modelIDs[1-index]
		if _, err := manager.EnsureOpenMausBot(context.Background(), userID, botID, "Catalog isolation", "synthetic"); err != nil {
			t.Fatalf("create Bot with the user's Morde model: %v", err)
		}
		if status := patchSyntheticBotModel(handler, botID, modelID); status != http.StatusOK {
			t.Fatalf("user %q could not select their own model %q: HTTP %d", userID, modelID, status)
		}
		if status := patchSyntheticBotModel(handler, botID, otherModelID); status != http.StatusBadRequest {
			t.Fatalf("user %q selected another user's model %q: HTTP %d", userID, otherModelID, status)
		}
		if err := manager.SetOpenMausBotModel(context.Background(), userID, botID, selected[index]); err != nil {
			t.Fatalf("set and verify a new model: %v", err)
		}
		if err := manager.SetOpenMausBotModel(context.Background(), userID, botID, otherModelID); domain.CodeOf(err) != domain.CodeForbidden {
			t.Fatalf("other user's model was not refused: %v", err)
		}
		key := openMausBotUserKey(userID)
		manager.mu.Lock()
		instance := manager.instances[key]
		manager.mu.Unlock()
		instance.mu.Lock()
		states = append(states, instance.state)
		instance.mu.Unlock()
	}
	if states[0].Port == states[1].Port || states[0].Capability == states[1].Capability {
		t.Fatal("two Morde users shared an OpenMausBot port or capability")
	}
	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	for i, state := range states {
		for _, test := range []struct {
			name       string
			capability string
			wantStatus int
		}{
			{name: "missing capability", wantStatus: http.StatusForbidden},
			{name: "other instance capability", capability: states[1-i].Capability, wantStatus: http.StatusForbidden},
			{name: "own capability", capability: state.Capability, wantStatus: http.StatusOK},
		} {
			request, err := http.NewRequest(http.MethodGet, openMausBotAddress(state.Port)+"/api/bots", nil)
			if err != nil {
				t.Fatal(err)
			}
			if test.capability != "" {
				request.Header.Set(OpenMausBotCapabilityHeader, test.capability)
			}
			response, err := client.Do(request)
			if err != nil {
				t.Fatalf("direct local request (%s): %v", test.name, err)
			}
			_ = response.Body.Close()
			if response.StatusCode != test.wantStatus {
				t.Errorf("user %d %s status = %d, want %d", i, test.name, response.StatusCode, test.wantStatus)
			}
		}
	}

	restartedManager, err := NewOpenMausBotManager(managerOptions)
	if err != nil {
		t.Fatal(err)
	}
	for i, userID := range users {
		handler, err := restartedManager.HandlerForUser(userID)
		if err != nil {
			t.Fatalf("reuse runtime after Portal restart for %q: %v", userID, err)
		}
		status, body := getSyntheticBotList(handler)
		if status != http.StatusOK || !syntheticBotHasModelSelection(body, botIDs[i], selected[i]) {
			t.Fatalf("reused runtime for %q = %d %q, want Bot %q using Morde model %q", userID, status, body, botIDs[i], selected[i])
		}
		key := openMausBotUserKey(userID)
		restartedManager.mu.Lock()
		restarted := restartedManager.instances[key]
		restartedManager.mu.Unlock()
		restarted.mu.Lock()
		restartedState := restarted.state
		restarted.mu.Unlock()
		if restartedState.Port != states[i].Port || restartedState.Capability != states[i].Capability {
			t.Fatalf("restarted manager did not reattach to the original isolated process for %q", userID)
		}
	}
}

func syntheticBotHasModelSelection(body, botID, modelID string) bool {
	var response struct {
		Bots []struct {
			ID             string `json:"id"`
			ModelSelection struct {
				InstanceID string `json:"instanceId"`
				Model      string `json:"model"`
			} `json:"modelSelection"`
		} `json:"bots"`
	}
	if err := json.Unmarshal([]byte(body), &response); err != nil {
		return false
	}
	for _, bot := range response.Bots {
		if bot.ID == botID {
			return bot.ModelSelection.InstanceID == "morde" && bot.ModelSelection.Model == modelID
		}
	}
	return false
}

func patchSyntheticBotModel(handler http.Handler, botID, modelID string) int {
	body := `{"instanceId":"morde","model":"` + modelID + `"}`
	request := httptest.NewRequest(http.MethodPatch, "http://morde.test/api/bots/"+botID+"/model", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response.Code
}

func TestOpenMausBotManagerCreatesUserScopedBots(t *testing.T) {
	if os.Getenv("MORDE_OPENMAUSBOT_MANAGER_E2E") != "1" {
		t.Skip("set MORDE_OPENMAUSBOT_MANAGER_E2E=1 to start local synthetic OpenMausBot processes")
	}
	nodeBinary, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is not installed")
	}
	projectRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(projectRoot, "runtime", "openmausbot", "node_modules")); err != nil {
		t.Skip("vendored OpenMausBot dependencies are not installed")
	}
	manager, err := NewOpenMausBotManager(OpenMausBotManagerOptions{
		ProjectRoot: projectRoot, DataRoot: t.TempDir(), NodeBinary: nodeBinary, StartupTimeout: 45 * time.Second,
		ModelGatewayURL: "http://127.0.0.1:8080/api/model/v1",
		ModelIDsForUser: func(id string) ([]string, error) {
			if id == "u1234567" {
				return []string{"p1234567"}, nil
			}
			if id == "u7654321" {
				return []string{"p7654321"}, nil
			}
			return nil, nil
		},
	})
	if err != nil {
		t.Skipf("local OpenMausBot runtime is unavailable: %v", err)
	}
	defer stopTestManagerChildren(manager)
	ctx := context.Background()
	const alice = "u1234567"
	const bob = "u7654321"
	if ready, err := manager.HasOpenMausBotCreationModel("u8888888"); err != nil || ready {
		t.Fatalf("empty model catalog was not detected: ready=%t err=%v", ready, err)
	}
	aliceFirst, err := manager.EnsureOpenMausBot(ctx, alice, "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "Alice synthetic one", "Local test")
	if err != nil || aliceFirst.Name != "Alice synthetic one" {
		t.Fatalf("create Alice Bot: value=%+v err=%v", aliceFirst, err)
	}
	aliceSecond, err := manager.EnsureOpenMausBot(ctx, alice, "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "Alice synthetic two", "Local test")
	if err != nil || aliceSecond.ID == aliceFirst.ID {
		t.Fatalf("create second Alice Bot: value=%+v err=%v", aliceSecond, err)
	}
	bobBot, err := manager.EnsureOpenMausBot(ctx, bob, "bot_cccccccccccccccccccccccccccccccc", "Bob synthetic", "Local test")
	if err != nil {
		t.Fatalf("create Bob Bot: %v", err)
	}
	if _, err := manager.GetOpenMausBot(ctx, bob, aliceFirst.ID); !errors.Is(err, errOpenMausBotNotFound) {
		t.Fatalf("Bob could read Alice Bot: %v", err)
	}
	if _, err := manager.GetOpenMausBot(ctx, alice, bobBot.ID); !errors.Is(err, errOpenMausBotNotFound) {
		t.Fatalf("Alice could read Bob Bot: %v", err)
	}
	updated, err := manager.UpdateOpenMausBot(ctx, alice, aliceFirst.ID, "Alice renamed", "Updated locally")
	if err != nil || updated.Name != "Alice renamed" {
		t.Fatalf("update Alice Bot: value=%+v err=%v", updated, err)
	}
	aliceThreadOne, err := manager.CreateOpenMausBotConversation(ctx, alice, aliceFirst.ID, "Alice first thread", "alice-conversation-create-0001")
	if err != nil || !validOpenMausBotThreadID(aliceThreadOne.ID) || aliceThreadOne.Title != "Alice first thread" {
		t.Fatalf("create Alice first thread: value=%+v err=%v", aliceThreadOne, err)
	}
	aliceThreadTwo, err := manager.CreateOpenMausBotConversation(ctx, alice, aliceFirst.ID, "Alice second thread", "alice-conversation-create-0002")
	if err != nil || aliceThreadTwo.ID == aliceThreadOne.ID {
		t.Fatalf("create Alice second thread: value=%+v err=%v", aliceThreadTwo, err)
	}
	aliceOtherBotThread, err := manager.CreateOpenMausBotConversation(ctx, alice, aliceSecond.ID, "Alice other Bot thread", "alice-conversation-create-0003")
	if err != nil || aliceOtherBotThread.ID == aliceThreadOne.ID {
		t.Fatalf("create thread under second Alice Bot: value=%+v err=%v", aliceOtherBotThread, err)
	}
	bobThread, err := manager.CreateOpenMausBotConversation(ctx, bob, bobBot.ID, "Bob thread", "bob-conversation-create-0001")
	if err != nil {
		t.Fatalf("create Bob thread: %v", err)
	}
	aliceThreads, err := manager.ListOpenMausBotConversations(ctx, alice, aliceFirst.ID)
	if err != nil || !containsOpenMausBotThread(aliceThreads, aliceThreadOne.ID) || !containsOpenMausBotThread(aliceThreads, aliceThreadTwo.ID) {
		t.Fatalf("list Alice first Bot threads: values=%+v err=%v", aliceThreads, err)
	}
	bobThreads, err := manager.ListOpenMausBotConversations(ctx, bob, bobBot.ID)
	if err != nil || !containsOpenMausBotThread(bobThreads, bobThread.ID) || containsOpenMausBotThread(bobThreads, aliceThreadOne.ID) {
		t.Fatalf("list Bob threads: values=%+v err=%v", bobThreads, err)
	}
	if _, err := manager.UpdateOpenMausBotConversation(ctx, bob, bobBot.ID, aliceThreadOne.ID, "cross-owner rename"); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("Bob could rename Alice thread: %v", err)
	}
	updatedThread, err := manager.UpdateOpenMausBotConversation(ctx, alice, aliceFirst.ID, aliceThreadOne.ID, "Alice renamed thread")
	if err != nil || updatedThread.Title != "Alice renamed thread" {
		t.Fatalf("rename Alice thread: value=%+v err=%v", updatedThread, err)
	}
	if err := manager.DeleteOpenMausBotConversation(ctx, alice, aliceFirst.ID, aliceThreadOne.ID); err != nil {
		t.Fatalf("delete only Alice first thread: %v", err)
	}
	aliceThreads, err = manager.ListOpenMausBotConversations(ctx, alice, aliceFirst.ID)
	if err != nil || containsOpenMausBotThread(aliceThreads, aliceThreadOne.ID) || !containsOpenMausBotThread(aliceThreads, aliceThreadTwo.ID) {
		t.Fatalf("Alice sibling thread changed after deletion: values=%+v err=%v", aliceThreads, err)
	}
}

func containsOpenMausBotThread(values []app.OpenMausBotRuntimeConversation, id string) bool {
	for _, value := range values {
		if value.ID == id {
			return true
		}
	}
	return false
}

func getSyntheticBotList(handler http.Handler) (int, string) {
	request := httptest.NewRequest(http.MethodGet, "http://morde.test/api/bots", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response.Code, response.Body.String()
}

func stopTestManagerChildren(manager *OpenMausBotManager) {
	manager.mu.Lock()
	instances := make([]*openMausBotManagedInstance, 0, len(manager.instances))
	for _, instance := range manager.instances {
		instances = append(instances, instance)
	}
	manager.mu.Unlock()
	for _, instance := range instances {
		instance.mu.Lock()
		process, done := instance.process, instance.done
		instance.mu.Unlock()
		stopOpenMausBotChild(process, done)
	}
}

func listenerPort(address string) (int, error) {
	_, portText, err := net.SplitHostPort(address)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(portText)
}
