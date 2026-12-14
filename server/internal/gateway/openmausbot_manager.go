package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
)

const (
	openMausBotInstanceStateVersion = 1
	openMausBotHealthTimeout        = 1500 * time.Millisecond
	openMausBotStartupPoll          = 100 * time.Millisecond
	openMausBotHealthRecheck        = 5 * time.Second
)

// OpenMausBotManagerOptions configures the per-Morde-user OpenMausBot process
// manager. ProjectRoot contains scripts/start-openmausbot.mjs; DataRoot must be
// a new Morde2-only directory and is made private by the manager.
type OpenMausBotManagerOptions struct {
	ProjectRoot         string
	DataRoot            string
	NodeBinary          string
	StartupTimeout      time.Duration
	ModelGatewayURL     string
	ModelIDsForUser     func(userID string) ([]string, error)
	ModelCatalogForUser func(userID string) ([]app.OpenMausBotModelCatalogEntry, error)
}

// OpenMausBotManager starts one isolated OpenMausBot backend per Morde user.
// Each process keeps its own data, HOME, loopback ports, and bridge capability.
type OpenMausBotManager struct {
	projectRoot          string
	dataRoot             string
	launcher             string
	nodeBinary           string
	path                 string
	lang                 string
	tz                   string
	startup              time.Duration
	modelGatewayURL      string
	modelIDsForUser      func(userID string) ([]string, error)
	modelCatalogForUser  func(userID string) ([]app.OpenMausBotModelCatalogEntry, error)
	client               *http.Client
	runtimeHTTPTransport http.RoundTripper

	mu        sync.Mutex
	instances map[string]*openMausBotManagedInstance
}

type openMausBotManagedInstance struct {
	mu                sync.Mutex
	handler           http.Handler
	process           *os.Process
	state             openMausBotInstanceState
	done              <-chan struct{}
	checked           time.Time
	modelCatalog      openMausBotModelCatalog
	modelCatalogReady bool
}

type openMausBotModelCatalog struct {
	ModelIDs  []string `json:"model_ids"`
	ToolIDs   []string `json:"tool_model_ids"`
	VisionIDs []string `json:"vision_model_ids"`
}

type openMausBotInstanceState struct {
	Version     int    `json:"version"`
	Port        int    `json:"port"`
	WebhookPort int    `json:"webhook_port"`
	Capability  string `json:"capability"`
}

// NewOpenMausBotManager validates runtime paths and the Node runtime before
// accepting requests. It does not start a Bot process or read existing state.
func NewOpenMausBotManager(options OpenMausBotManagerOptions) (*OpenMausBotManager, error) {
	if strings.TrimSpace(options.ProjectRoot) == "" || strings.TrimSpace(options.DataRoot) == "" {
		return nil, errors.New("OpenMausBot project and data roots are required")
	}
	if runtimeWindows() {
		return nil, errors.New("per-user OpenMausBot isolation requires POSIX private-directory permissions")
	}
	modelGatewayURL := strings.TrimSpace(options.ModelGatewayURL)
	if modelGatewayURL != "" {
		if err := validateOpenMausBotModelGatewayURL(modelGatewayURL); err != nil {
			return nil, fmt.Errorf("OpenMausBot Morde model gateway URL: %w", err)
		}
	}
	projectRoot, err := canonicalExistingDirectory(options.ProjectRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve OpenMausBot project root: %w", err)
	}
	launcher := filepath.Join(projectRoot, "scripts", "start-openmausbot.mjs")
	launcherInfo, err := os.Lstat(launcher)
	if err != nil {
		return nil, fmt.Errorf("OpenMausBot launcher is unavailable: %w", err)
	}
	if !launcherInfo.Mode().IsRegular() || launcherInfo.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("OpenMausBot launcher must be a regular file")
	}

	nodeBinary := strings.TrimSpace(options.NodeBinary)
	if nodeBinary == "" {
		nodeBinary, err = exec.LookPath("node")
	} else {
		nodeBinary, err = exec.LookPath(nodeBinary)
	}
	if err != nil {
		return nil, fmt.Errorf("OpenMausBot requires Node.js 24 or newer: %w", err)
	}
	nodeBinary, err = filepath.Abs(nodeBinary)
	if err != nil {
		return nil, fmt.Errorf("resolve Node.js executable: %w", err)
	}
	if err := checkNodeVersion(nodeBinary); err != nil {
		return nil, err
	}
	dataRoot, err := ensurePrivateDirectory(options.DataRoot)
	if err != nil {
		return nil, fmt.Errorf("prepare OpenMausBot data root: %w", err)
	}

	startupTimeout := options.StartupTimeout
	if startupTimeout == 0 {
		startupTimeout = 30 * time.Second
	}
	if startupTimeout < time.Second || startupTimeout > 2*time.Minute {
		return nil, errors.New("OpenMausBot startup timeout must be between 1 second and 2 minutes")
	}
	// Do not expose Portal-specific project, toolchain or temporary executable
	// directories to subprocess lookup in the managed runtime.
	path := filepath.Dir(nodeBinary) + string(os.PathListSeparator) + "/usr/bin:/bin"
	lang := os.Getenv("LANG")
	if lang == "" {
		lang = "C.UTF-8"
	}
	tz := os.Getenv("TZ")
	if tz == "" {
		tz = "UTC"
	}
	return &OpenMausBotManager{
		projectRoot:         projectRoot,
		dataRoot:            dataRoot,
		launcher:            launcher,
		nodeBinary:          nodeBinary,
		path:                path,
		lang:                lang,
		tz:                  tz,
		startup:             startupTimeout,
		modelGatewayURL:     modelGatewayURL,
		modelIDsForUser:     options.ModelIDsForUser,
		modelCatalogForUser: options.ModelCatalogForUser,
		client: &http.Client{
			Timeout: openMausBotHealthTimeout,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				// Instance capabilities must never be forwarded to a redirect target.
				return http.ErrUseLastResponse
			},
			Transport: &http.Transport{
				Proxy: nil,
				DialContext: (&net.Dialer{
					Timeout:   openMausBotHealthTimeout,
					KeepAlive: 15 * time.Second,
				}).DialContext,
				ResponseHeaderTimeout: openMausBotHealthTimeout,
				IdleConnTimeout:       30 * time.Second,
			},
		},
		instances: make(map[string]*openMausBotManagedInstance),
	}, nil
}

// HandlerForUser returns a proxy bound to one user's isolated OpenMausBot
// instance, starting that instance on first use. Startup is independent of the
// PC/iOS client request context so closing a client cannot cancel accepted work.
func (m *OpenMausBotManager) HandlerForUser(userID string) (http.Handler, error) {
	if m == nil {
		return nil, errors.New("OpenMausBot manager is unavailable")
	}
	if !domain.ValidUserID(userID) {
		return nil, domain.InvalidArgument("user_id", "user id is invalid")
	}
	key := openMausBotUserKey(userID)
	m.mu.Lock()
	instance := m.instances[key]
	if instance == nil {
		instance = &openMausBotManagedInstance{}
		m.instances[key] = instance
	}
	m.mu.Unlock()

	instance.mu.Lock()
	defer instance.mu.Unlock()
	// Load under the per-owner lock so an older concurrent read cannot
	// overwrite a newer capability update for the same running instance.
	catalog, err := m.availableModelCatalog(userID)
	if err != nil {
		return nil, err
	}
	if instance.handler != nil {
		select {
		case <-instance.done:
			instance.handler = nil
			instance.process = nil
			instance.done = nil
			instance.modelCatalogReady = false
		default:
			if err := m.verifyInstance(key, instance.state); err != nil {
				return nil, err
			}
			if time.Since(instance.checked) < openMausBotHealthRecheck {
				if err := m.syncModelCatalog(instance.state, catalog, instance); err != nil {
					return nil, err
				}
				return instance.handler, nil
			}
			if healthy, err := m.instanceHealthy(instance.state); err == nil && healthy {
				instance.checked = time.Now()
				if err := m.syncModelCatalog(instance.state, catalog, instance); err != nil {
					return nil, err
				}
				return instance.handler, nil
			}
			if instance.process != nil {
				// An unresponsive launcher can still own the data directory.
				// Do not detach it or start a second writer during shutdown.
				return nil, errors.New("OpenMausBot managed process is not responding")
			}
		}
	}
	// The instance mutex only serializes callers within this Portal. A second
	// Portal sharing the data root must wait through the health handshake too.
	unlock, err := m.lockInstanceStartup(key)
	if err != nil {
		return nil, err
	}
	defer unlock()
	state, found, err := m.readOrCreateState(key)
	if err != nil {
		return nil, err
	}
	if found && !portsAvailable(state.Port, state.WebhookPort) {
		// A listening port alone is not evidence that the launcher ever
		// initialized these directories. Check both before sending a token.
		for _, role := range []string{"data", "home"} {
			dir := filepath.Join(m.dataRoot, key, role)
			marker, err := openMausBotOwnerMarker(dir)
			if err != nil || marker != openMausBotOwnerDigest(dir, state) {
				return nil, errors.New("OpenMausBot running instance directory ownership is unverified")
			}
		}
		if healthy, healthErr := m.instanceHealthy(state); healthErr == nil && healthy {
			handler, handlerErr := NewOpenMausBotProxy(openMausBotAddress(state.Port), state.Capability)
			if handlerErr != nil {
				return nil, handlerErr
			}
			handler = m.boundProxy(handler, key, state, nil)
			instance.state, instance.handler, instance.process, instance.checked = state, handler, nil, time.Now()
			instance.done = nil // The surviving process is not owned by this Portal process.
			instance.modelCatalogReady = false
			if err := m.syncModelCatalog(state, catalog, instance); err != nil {
				return nil, err
			}
			return handler, nil
		}
		return nil, errors.New("OpenMausBot instance ports are occupied by an unverified process")
	}
	if found {
		state, err = m.rotateColdCapability(key, state)
		if err != nil {
			return nil, err
		}
	}

	// Start with no usable models. A stale runtime may start autonomous work
	// during bootstrap; do not grant it model IDs until it passes the v2 probe.
	handler, process, done, err := m.startInstance(state, key, nil)
	if err != nil {
		return nil, err
	}
	handler = m.boundProxy(handler, key, state, done)
	instance.state, instance.handler, instance.process, instance.done, instance.checked = state, handler, process, done, time.Now()
	instance.modelCatalogReady = false
	if err := m.syncModelCatalog(state, catalog, instance); err != nil {
		stopOpenMausBotChild(process, done)
		instance.handler, instance.process, instance.done = nil, nil, nil
		return nil, err
	}
	return handler, nil
}

// runningStateForUser returns state only for an already attached, healthy
// instance. Background observers use it to avoid starting every owner's Bot
// process merely to poll a read-only feed.
func (m *OpenMausBotManager) runningStateForUser(userID string) (openMausBotInstanceState, bool, error) {
	if m == nil || !domain.ValidUserID(userID) {
		return openMausBotInstanceState{}, false, domain.InvalidArgument("user_id", "user id is invalid")
	}
	m.mu.Lock()
	instance := m.instances[openMausBotUserKey(userID)]
	m.mu.Unlock()
	if instance == nil {
		return openMausBotInstanceState{}, false, nil
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if instance.handler == nil {
		return openMausBotInstanceState{}, false, nil
	}
	if instance.done != nil {
		select {
		case <-instance.done:
			instance.handler = nil
			instance.process = nil
			instance.done = nil
			instance.modelCatalogReady = false
			return openMausBotInstanceState{}, false, nil
		default:
		}
	}
	if err := m.verifyInstance(openMausBotUserKey(userID), instance.state); err != nil {
		return openMausBotInstanceState{}, false, err
	}
	if time.Since(instance.checked) >= openMausBotHealthRecheck {
		healthy, err := m.instanceHealthy(instance.state)
		if err != nil {
			return openMausBotInstanceState{}, false, err
		}
		if !healthy {
			return openMausBotInstanceState{}, false, nil
		}
		instance.checked = time.Now()
	}
	return instance.state, true, nil
}

func openMausBotUserKey(userID string) string {
	digest := sha256.Sum256([]byte(userID))
	return hex.EncodeToString(digest[:])
}

func (m *OpenMausBotManager) readOrCreateState(key string) (openMausBotInstanceState, bool, error) {
	if decoded, err := hex.DecodeString(key); err != nil || len(decoded) != sha256.Size || key != strings.ToLower(key) {
		return openMausBotInstanceState{}, false, errors.New("OpenMausBot instance key is invalid")
	}
	if !privateOpenMausBotDirectory(m.dataRoot) {
		return openMausBotInstanceState{}, false, errors.New("OpenMausBot instance root is unavailable or not private")
	}
	instanceRoot := filepath.Join(m.dataRoot, key)
	if _, err := ensurePrivateDirectory(instanceRoot); err != nil {
		return openMausBotInstanceState{}, false, fmt.Errorf("prepare isolated OpenMausBot instance: %w", err)
	}
	dataDir := filepath.Join(instanceRoot, "data")
	homeDir := filepath.Join(instanceRoot, "home")
	if _, err := ensurePrivateDirectory(dataDir); err != nil {
		return openMausBotInstanceState{}, false, fmt.Errorf("prepare isolated OpenMausBot data: %w", err)
	}
	if _, err := ensurePrivateDirectory(homeDir); err != nil {
		return openMausBotInstanceState{}, false, fmt.Errorf("prepare isolated OpenMausBot HOME: %w", err)
	}
	if pathsOverlap(dataDir, homeDir) {
		return openMausBotInstanceState{}, false, errors.New("OpenMausBot data and HOME directories overlap")
	}
	statePath := filepath.Join(instanceRoot, "instance.json")
	state, found, err := readOpenMausBotState(statePath)
	if err != nil {
		return openMausBotInstanceState{}, false, fmt.Errorf("read OpenMausBot instance state: %w", err)
	}
	if found {
		if err := m.verifyInstance(key, state); err != nil {
			return openMausBotInstanceState{}, false, err
		}
		return state, true, nil
	}
	dataUsed, err := directoryHasEntries(dataDir)
	if err != nil {
		return openMausBotInstanceState{}, false, err
	}
	homeUsed, err := directoryHasEntries(homeDir)
	if err != nil {
		return openMausBotInstanceState{}, false, err
	}
	if dataUsed || homeUsed {
		return openMausBotInstanceState{}, false, errors.New("OpenMausBot data exists without instance state; refusing to reuse it")
	}
	state, err = m.newOpenMausBotInstanceState(key)
	if err != nil {
		return openMausBotInstanceState{}, false, err
	}
	if err := writeOpenMausBotState(statePath, state); err != nil {
		m.releasePortReservation(state.Port, key)
		m.releasePortReservation(state.WebhookPort, key)
		return openMausBotInstanceState{}, false, fmt.Errorf("save OpenMausBot instance state: %w", err)
	}
	return state, false, nil
}

func (m *OpenMausBotManager) startInstance(state openMausBotInstanceState, key string, modelIDs []string) (http.Handler, *os.Process, <-chan struct{}, error) {
	if !portsAvailable(state.Port, state.WebhookPort) {
		return nil, nil, nil, errors.New("OpenMausBot instance ports are occupied")
	}
	command := exec.Command(m.nodeBinary, m.launcher)
	command.Dir = m.projectRoot
	command.Env = m.commandEnvironment(state, key, modelIDs)
	command.Stdin = nil
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	if err := command.Start(); err != nil {
		return nil, nil, nil, fmt.Errorf("start isolated OpenMausBot instance: %w", err)
	}
	done := make(chan struct{})
	go func() {
		_ = command.Wait()
		close(done)
	}()

	deadline := time.Now().Add(m.startup)
	for time.Now().Before(deadline) {
		if healthy, err := m.instanceHealthy(state); err == nil && healthy {
			handler, handlerErr := NewOpenMausBotProxy(openMausBotAddress(state.Port), state.Capability)
			if handlerErr != nil {
				stopOpenMausBotChild(command.Process, done)
				return nil, nil, nil, handlerErr
			}
			return handler, command.Process, done, nil
		}
		select {
		case <-done:
			return nil, nil, nil, errors.New("OpenMausBot process exited before its authenticated health check passed")
		case <-time.After(openMausBotStartupPoll):
		}
	}
	stopOpenMausBotChild(command.Process, done)
	return nil, nil, nil, errors.New("OpenMausBot did not pass its authenticated health check before the startup deadline")
}

func (m *OpenMausBotManager) commandEnvironment(state openMausBotInstanceState, key string, modelIDs []string) []string {
	environment := []string{
		"PATH=" + m.path,
		"LANG=" + m.lang,
		"TZ=" + m.tz,
		"MORDE_OPENMAUSBOT_DATA_DIR=" + filepath.Join(m.dataRoot, key, "data"),
		"MORDE_OPENMAUSBOT_HOME=" + filepath.Join(m.dataRoot, key, "home"),
		"MORDE_OPENMAUSBOT_PORT=" + strconv.Itoa(state.Port),
		"MORDE_OPENMAUSBOT_WEBHOOK_PORT=" + strconv.Itoa(state.WebhookPort),
		"MORDE_OPENMAUSBOT_BRIDGE_TOKEN=" + state.Capability,
	}
	if m.modelGatewayURL != "" {
		environment = append(environment, "OMB_MORDE_MODEL_GATEWAY_URL="+m.modelGatewayURL,
			"OMB_MORDE_MODEL_IDS="+strings.Join(modelIDs, ","))
	}
	return environment
}

func (m *OpenMausBotManager) availableModelCatalog(userID string) (openMausBotModelCatalog, error) {
	catalog := openMausBotModelCatalog{ModelIDs: []string{}, ToolIDs: []string{}, VisionIDs: []string{}}
	var entries []app.OpenMausBotModelCatalogEntry
	var err error
	if m.modelCatalogForUser != nil {
		entries, err = m.modelCatalogForUser(userID)
	} else if m.modelIDsForUser != nil {
		var ids []string
		ids, err = m.modelIDsForUser(userID)
		for _, id := range ids {
			entries = append(entries, app.OpenMausBotModelCatalogEntry{ID: id})
		}
	}
	if err != nil {
		return catalog, fmt.Errorf("load available Morde models for OpenMausBot: %w", err)
	}
	if len(entries) > 512 {
		return catalog, errors.New("too many available Morde models for OpenMausBot")
	}
	unique := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if !domain.ValidModelConnectionID(entry.ID) {
			return catalog, errors.New("available Morde model connection ID is invalid")
		}
		if _, exists := unique[entry.ID]; exists {
			return catalog, errors.New("duplicate Morde model connection ID")
		}
		unique[entry.ID] = struct{}{}
		catalog.ModelIDs = append(catalog.ModelIDs, entry.ID)
		if entry.Tools {
			catalog.ToolIDs = append(catalog.ToolIDs, entry.ID)
		}
		if entry.Vision {
			catalog.VisionIDs = append(catalog.VisionIDs, entry.ID)
		}
	}
	sort.Strings(catalog.ModelIDs)
	sort.Strings(catalog.ToolIDs)
	sort.Strings(catalog.VisionIDs)
	return catalog, nil
}

func (m *OpenMausBotManager) syncModelCatalog(state openMausBotInstanceState, catalog openMausBotModelCatalog, instance *openMausBotManagedInstance) error {
	if (m.modelIDsForUser == nil && m.modelCatalogForUser == nil) || m.modelGatewayURL == "" {
		return nil
	}
	// Never update an older runtime: it ignores capability metadata and would
	// advertise tools for text-only models. Probe on every use, including after
	// an unowned surviving process is replaced, before any catalog mutation.
	{
		request, err := http.NewRequest(http.MethodGet, openMausBotAddress(state.Port)+"/api/morde/model-catalog", nil)
		if err != nil {
			return err
		}
		request.Header.Set(OpenMausBotCapabilityHeader, state.Capability)
		response, err := m.client.Do(request)
		if err != nil {
			instance.modelCatalogReady = false
			return fmt.Errorf("verify OpenMausBot model catalog version: %w", err)
		}
		var reply struct {
			Version int `json:"catalog_version"`
		}
		decodeErr := json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&reply)
		_ = response.Body.Close()
		if response.StatusCode != http.StatusOK || decodeErr != nil || reply.Version != 2 {
			instance.modelCatalogReady = false
			return errors.New("OpenMausBot runtime does not support the required model capability catalog; update or restart the runtime")
		}
	}
	if instance.modelCatalogReady && equalOpenMausBotStrings(instance.modelCatalog.ModelIDs, catalog.ModelIDs) &&
		equalOpenMausBotStrings(instance.modelCatalog.ToolIDs, catalog.ToolIDs) && equalOpenMausBotStrings(instance.modelCatalog.VisionIDs, catalog.VisionIDs) {
		return nil
	}
	body, err := json.Marshal(catalog)
	if err != nil {
		return err
	}
	request, err := http.NewRequest(http.MethodPut, openMausBotAddress(state.Port)+"/api/morde/model-catalog", bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(OpenMausBotCapabilityHeader, state.Capability)
	response, err := m.client.Do(request)
	if err != nil {
		return fmt.Errorf("refresh OpenMausBot model catalog: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	var reply struct {
		Version int `json:"catalog_version"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&reply)
	if response.StatusCode != http.StatusOK || decodeErr != nil || reply.Version != 2 {
		instance.modelCatalogReady = false
		return fmt.Errorf("refresh OpenMausBot model catalog: incompatible runtime response (HTTP %d)", response.StatusCode)
	}
	instance.modelCatalog = catalog
	instance.modelCatalogReady = true
	return nil
}

func equalOpenMausBotStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func validateOpenMausBotModelGatewayURL(value string) error {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "http" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
		parsed.Path != "/api/model/v1" || parsed.Port() == "" {
		return errors.New("must be a loopback HTTP model gateway URL")
	}
	ip := net.ParseIP(parsed.Hostname())
	port, portErr := strconv.Atoi(parsed.Port())
	if ip == nil || !ip.IsLoopback() || portErr != nil || port < 1 || port > 65535 {
		return errors.New("must be a loopback HTTP model gateway URL")
	}
	return nil
}

func (m *OpenMausBotManager) instanceHealthy(state openMausBotInstanceState) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), openMausBotHealthTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, openMausBotAddress(state.Port)+"/api/health", nil)
	if err != nil {
		return false, err
	}
	request.Header.Set(OpenMausBotCapabilityHeader, state.Capability)
	response, err := m.client.Do(request)
	if err != nil {
		return false, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return false, nil
	}
	var status struct {
		App string `json:"app"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&status); err != nil {
		return false, err
	}
	return status.App == "openmausbot", nil
}

func openMausBotAddress(port int) string {
	return "http://127.0.0.1:" + strconv.Itoa(port)
}

func checkNodeVersion(nodeBinary string) error {
	command := exec.Command(nodeBinary, "--version")
	command.Env = []string{"PATH=" + filepath.Dir(nodeBinary) + string(os.PathListSeparator) + "/usr/bin:/bin"}
	output, err := command.Output()
	if err != nil {
		return fmt.Errorf("run OpenMausBot Node.js runtime: %w", err)
	}
	version := strings.TrimSpace(strings.TrimPrefix(string(output), "v"))
	majorText, _, _ := strings.Cut(version, ".")
	major, err := strconv.Atoi(majorText)
	if err != nil || major < 24 {
		return errors.New("OpenMausBot requires Node.js 24 or newer")
	}
	return nil
}

func (m *OpenMausBotManager) newOpenMausBotInstanceState(key string) (openMausBotInstanceState, error) {
	capabilityBytes := make([]byte, 32)
	if _, err := rand.Read(capabilityBytes); err != nil {
		return openMausBotInstanceState{}, fmt.Errorf("generate OpenMausBot bridge capability: %w", err)
	}
	port, err := m.reserveOpenMausBotPort(key, 0)
	if err != nil {
		return openMausBotInstanceState{}, err
	}
	webhookPort, err := m.reserveOpenMausBotPort(key, port)
	if err != nil {
		m.releasePortReservation(port, key)
		return openMausBotInstanceState{}, err
	}
	return openMausBotInstanceState{
		Version:     openMausBotInstanceStateVersion,
		Port:        port,
		WebhookPort: webhookPort,
		Capability:  base64.RawURLEncoding.EncodeToString(capabilityBytes),
	}, nil
}

func (m *OpenMausBotManager) reserveOpenMausBotPort(key string, excluded int) (int, error) {
	for attempt := 0; attempt < 128; attempt++ {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return 0, fmt.Errorf("allocate private OpenMausBot port: %w", err)
		}
		port := listener.Addr().(*net.TCPAddr).Port
		_ = listener.Close()
		if port < 1024 || port > 65535 || port == excluded || !portsAvailable(port) {
			continue
		}
		if err := m.claimPortReservation(port, key); err != nil {
			if errors.Is(err, os.ErrExist) || errors.Is(err, errOpenMausBotPortReserved) {
				continue
			}
			return 0, fmt.Errorf("reserve OpenMausBot port: %w", err)
		}
		if !portsAvailable(port) {
			m.releasePortReservation(port, key)
			continue
		}
		return port, nil
	}
	return 0, errors.New("could not reserve distinct OpenMausBot loopback ports")
}

func portsAvailable(ports ...int) bool {
	listeners := make([]net.Listener, 0, len(ports))
	defer func() {
		for _, listener := range listeners {
			_ = listener.Close()
		}
	}()
	for _, port := range ports {
		if port < 1024 || port > 65535 {
			return false
		}
		listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			return false
		}
		listeners = append(listeners, listener)
	}
	return true
}

func (m *OpenMausBotManager) claimPortReservation(port int, key string) error {
	if port < 1024 || port > 65535 || len(key) != 64 {
		return errors.New("OpenMausBot port reservation values are invalid")
	}
	reservations, err := ensurePrivateDirectory(filepath.Join(m.dataRoot, "ports"))
	if err != nil {
		return fmt.Errorf("prepare OpenMausBot port reservations: %w", err)
	}
	path := filepath.Join(reservations, strconv.Itoa(port)+".lock")
	if err := writeOpenMausBotPortReservation(path, key); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrExist) {
		return err
	}
	return verifyOpenMausBotPortReservation(path, key)
}

func writeOpenMausBotPortReservation(path, key string) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), ".openmausbot-port-*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := io.WriteString(temporary, key); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Link(temporaryPath, path)
}

func (m *OpenMausBotManager) releasePortReservation(port int, key string) {
	path := filepath.Join(m.dataRoot, "ports", strconv.Itoa(port)+".lock")
	owner, err := os.ReadFile(path)
	if err == nil && strings.TrimSpace(string(owner)) == key {
		_ = os.Remove(path)
	}
}

func readOpenMausBotState(path string) (openMausBotInstanceState, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return openMausBotInstanceState{}, false, nil
	}
	if err != nil {
		return openMausBotInstanceState{}, false, err
	}
	if runtimeWindows() || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() > 4096 {
		return openMausBotInstanceState{}, false, errors.New("instance state must be a private regular file of at most 4096 bytes")
	}
	file, err := os.Open(path)
	if err != nil {
		return openMausBotInstanceState{}, false, err
	}
	defer func() { _ = file.Close() }()
	var state openMausBotInstanceState
	decoder := json.NewDecoder(io.LimitReader(file, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return openMausBotInstanceState{}, false, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return openMausBotInstanceState{}, false, errors.New("instance state has trailing content")
	}
	if state.Version != openMausBotInstanceStateVersion || state.Port == state.WebhookPort ||
		state.Port < 1024 || state.Port > 65535 || state.WebhookPort < 1024 || state.WebhookPort > 65535 ||
		!validOpenMausBotCapability(state.Capability) {
		return openMausBotInstanceState{}, false, errors.New("instance state is invalid")
	}
	return state, true, nil
}

func writeOpenMausBotState(path string, state openMausBotInstanceState) error {
	contents, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return installOpenMausBotFile(path, contents, false)
}

func installOpenMausBotFile(path string, contents []byte, replace bool) error {
	dir := filepath.Dir(path)
	temporary, err := os.CreateTemp(dir, ".openmausbot-state-*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() { _ = os.Remove(temporaryPath) }()
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(contents); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	// Reserve new state without overwriting an existing binding. Only replace
	// a validated directory marker during a locked cold restart.
	if replace {
		err = os.Rename(temporaryPath, path)
	} else {
		err = os.Link(temporaryPath, path)
	}
	if err != nil {
		return err
	}
	return syncOpenMausBotDirectory(dir)
}

func ensurePrivateDirectory(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("path must be absolute")
	}
	if runtimeWindows() {
		return "", errors.New("private instance directory permissions are unavailable on Windows")
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("path must be a real directory")
	}
	if err := os.Chmod(path, 0o700); err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(path)
}

func canonicalExistingDirectory(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("path must be absolute")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("path must be a real directory")
	}
	return filepath.EvalSymlinks(path)
}

func pathsOverlap(first, second string) bool {
	first, _ = filepath.Abs(first)
	second, _ = filepath.Abs(second)
	return pathContains(first, second) || pathContains(second, first)
}

func pathContains(parent, child string) bool {
	relative, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(os.PathSeparator)) && !filepath.IsAbs(relative))
}

func directoryHasEntries(path string) (bool, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return false, err
	}
	return len(entries) != 0, nil
}

func stopOpenMausBotChild(process *os.Process, done <-chan struct{}) {
	if process == nil {
		return
	}
	_ = process.Signal(os.Interrupt)
	select {
	case <-done:
		return
	case <-time.After(2 * time.Second):
	}
	// The launcher forwards a second interrupt to its OpenMausBot child as a
	// forced stop; killing only the launcher could orphan the runtime process.
	_ = process.Signal(os.Interrupt)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = process.Kill()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}

func runtimeWindows() bool { return filepath.Separator == '\\' }
