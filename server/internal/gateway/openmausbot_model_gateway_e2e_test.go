package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"

	"morde/server/internal/api"
	"morde/server/internal/app"
	"morde/server/internal/domain/host"
	"morde/server/internal/domain/identity"
	"morde/server/internal/domain/workspace"
	"morde/server/internal/store/postgres"
)

type managedModelGatewayStub struct {
	mu       sync.Mutex
	calls    []app.ModelCall
	response app.ModelResponse
}

type managedModelCapabilityVerifierStub struct {
	token string
	value app.OpenMausBotModelCapability
}

func (s *managedModelCapabilityVerifierStub) Verify(_ context.Context, token string) (app.OpenMausBotModelCapability, error) {
	if token != s.token || token == "" {
		return app.OpenMausBotModelCapability{}, errors.New("invalid capability")
	}
	return s.value, nil
}

func (s *managedModelCapabilityVerifierStub) Bind(ctx context.Context, token, messageID, executionID string) (app.OpenMausBotModelCapability, error) {
	value, err := s.Verify(ctx, token)
	if err != nil {
		return value, err
	}
	if value.RuntimeMessageID != "" && (value.RuntimeMessageID != messageID || value.RuntimeExecutionID != executionID) {
		return app.OpenMausBotModelCapability{}, errors.New("generation changed")
	}
	value.RuntimeMessageID, value.RuntimeExecutionID = messageID, executionID
	s.value = value
	return value, nil
}

type managedModelExecutionVerifier struct {
	manager atomic.Pointer[OpenMausBotManager]
}

func (s *managedModelExecutionVerifier) OpenMausBotModelExecution(ctx context.Context, value app.OpenMausBotModelCapability) (string, string, error) {
	manager := s.manager.Load()
	if manager == nil {
		return "", "", errors.New("runtime unavailable")
	}
	return manager.OpenMausBotModelExecution(ctx, value)
}

func (s *managedModelGatewayStub) Complete(_ context.Context, call app.ModelCall) (app.ModelResponse, error) {
	s.mu.Lock()
	s.calls = append(s.calls, call)
	response := s.response
	s.mu.Unlock()
	if call.Request.OnTextDelta != nil {
		if err := call.Request.OnTextDelta(response.Text); err != nil {
			return app.ModelResponse{}, err
		}
	}
	return response, nil
}

func (*managedModelGatewayStub) CheckModelCapability(context.Context, identity.Principal, string, string, string) (app.ModelCapabilities, error) {
	return app.ModelCapabilities{Text: true, TextStream: true}, nil
}

func (s *managedModelGatewayStub) snapshot() []app.ModelCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]app.ModelCall(nil), s.calls...)
}

type managedModelGatewayHostStub struct{}

func (managedModelGatewayHostStub) Create(context.Context, identity.Principal, app.CreateHostCommand) (host.Host, error) {
	return host.Host{}, errors.New("unexpected host create")
}
func (managedModelGatewayHostStub) EnsureDefaultStopped(context.Context, identity.User) (host.Host, bool, error) {
	return host.Host{}, false, errors.New("unexpected host operation")
}
func (managedModelGatewayHostStub) List(context.Context, identity.Principal) ([]host.Host, error) {
	return nil, nil
}
func (managedModelGatewayHostStub) Get(context.Context, identity.Principal, string) (host.Host, error) {
	return host.Host{}, errors.New("unexpected host lookup")
}
func (managedModelGatewayHostStub) BindWorkspace(context.Context, identity.Principal, string, string, *int64, int64, string) (workspace.Binding, error) {
	return workspace.Binding{}, errors.New("unexpected workspace bind")
}
func (managedModelGatewayHostStub) UnbindWorkspace(context.Context, identity.Principal, string, string, int64, bool, string) (workspace.Binding, error) {
	return workspace.Binding{}, errors.New("unexpected workspace unbind")
}
func (managedModelGatewayHostStub) RetryWorkspaceSync(context.Context, identity.Principal, string, string, int64) (workspace.Binding, error) {
	return workspace.Binding{}, errors.New("unexpected workspace sync")
}
func (managedModelGatewayHostStub) Delete(context.Context, identity.Principal, app.DeleteHostCommand) (host.Host, error) {
	return host.Host{}, errors.New("unexpected host delete")
}
func (managedModelGatewayHostStub) Release(context.Context, identity.Principal, string, bool) (host.Host, error) {
	return host.Host{}, errors.New("unexpected host release")
}
func (managedModelGatewayHostStub) Restore(context.Context, identity.Principal, string) (host.Host, error) {
	return host.Host{}, errors.New("unexpected host restore")
}
func (managedModelGatewayHostStub) Renew(context.Context, identity.Principal, string) (host.Host, error) {
	return host.Host{}, errors.New("unexpected host renew")
}
func (managedModelGatewayHostStub) IssueTicket(context.Context, identity.Principal, string) (app.EnterInfo, error) {
	return app.EnterInfo{}, errors.New("unexpected host ticket")
}
func (managedModelGatewayHostStub) IssuePreviewTicket(context.Context, identity.Principal, string, int) (app.EnterInfo, error) {
	return app.EnterInfo{}, errors.New("unexpected preview ticket")
}
func (managedModelGatewayHostStub) AuthorizeTLS(context.Context, string) bool { return false }

type managedModelGatewayVerifierStub struct{}

func (managedModelGatewayVerifierStub) VerifySession(context.Context, string) (identity.Principal, error) {
	return identity.Principal{}, identity.ErrInvalidCredential
}
func (managedModelGatewayVerifierStub) VerifyAPIKey(context.Context, string) (identity.Principal, error) {
	return identity.Principal{}, identity.ErrInvalidCredential
}
func (managedModelGatewayVerifierStub) ConsumeTicket(context.Context, string) (app.Ticket, error) {
	return app.Ticket{}, identity.ErrInvalidCredential
}

type managedModelGatewayAuthStub struct{}

func (managedModelGatewayAuthStub) Register(context.Context, string, string, string, ...string) (api.UserView, error) {
	return api.UserView{}, errors.New("unexpected registration")
}
func (managedModelGatewayAuthStub) Login(context.Context, string, string, string) (api.LoginResult, error) {
	return api.LoginResult{}, errors.New("unexpected login")
}
func (managedModelGatewayAuthStub) Logout(context.Context, identity.Principal) error {
	return errors.New("unexpected logout")
}
func (managedModelGatewayAuthStub) ChangePassword(context.Context, identity.Principal, string, string) error {
	return errors.New("unexpected password update")
}
func (managedModelGatewayAuthStub) CurrentUser(context.Context, identity.Principal) (api.UserView, error) {
	return api.UserView{}, errors.New("unexpected user lookup")
}

func TestManagedOpenMausBotModelGatewayEndToEnd(t *testing.T) {
	if os.Getenv("MORDE_OPENMAUSBOT_MODEL_GATEWAY_E2E") != "1" {
		t.Skip("set MORDE_OPENMAUSBOT_MODEL_GATEWAY_E2E=1 to exercise the local OpenMausBot child and Morde model API")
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

	capabilities := &managedModelCapabilityVerifierStub{}
	executions := &managedModelExecutionVerifier{}
	modelGateway := &managedModelGatewayStub{response: app.ModelResponse{
		Text: "Synthetic Morde reply", StopReason: "stop", Usage: app.ModelUsage{Known: true, InputTokens: 3, OutputTokens: 4},
	}}
	hostService := managedModelGatewayHostStub{}
	ginMode := gin.Mode()
	gin.SetMode(gin.ReleaseMode)
	t.Cleanup(func() { gin.SetMode(ginMode) })
	router, err := api.New(api.Deps{
		Hosts: hostService, TLSAuthorizer: hostService, Verifier: managedModelGatewayVerifierStub{},
		Auth: managedModelGatewayAuthStub{}, ModelGateway: modelGateway, OpenMausBotModelCapabilities: capabilities,
		OpenMausBotModelExecutions: executions,
		MCPDisabled:                true,
	}, api.Options{
		Logger: zap.NewNop(), Metrics: prometheus.NewRegistry(), APIMaxBodyBytes: 1 << 20, MCPMaxBodyBytes: 1 << 20,
		SessionTTL: time.Hour, HostScheme: "http", PortalDomain: "portal.example.test", HostSuffix: "hosts.invalid", PreviewPortMin: 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	modelAPI := httptest.NewServer(router)
	defer modelAPI.Close()

	const ownerID = "u1234567"
	const botID = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const modelID = "p1234567"
	manager, err := NewOpenMausBotManager(OpenMausBotManagerOptions{
		ProjectRoot: projectRoot, DataRoot: t.TempDir(), NodeBinary: nodeBinary, StartupTimeout: 45 * time.Second,
		ModelGatewayURL: modelAPI.URL + "/api/model/v1",
		ModelIDsForUser: func(userID string) ([]string, error) {
			if userID != ownerID {
				return nil, nil
			}
			return []string{modelID}, nil
		},
	})
	if err != nil {
		t.Skipf("local OpenMausBot runtime is unavailable: %v", err)
	}
	defer stopTestManagerChildren(manager)
	executions.manager.Store(manager)

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	runtimeBot, err := manager.EnsureOpenMausBot(ctx, ownerID, botID, "Synthetic gateway", "Local test")
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := manager.CreateOpenMausBotConversation(ctx, ownerID, runtimeBot.ID, "Synthetic model turn", "gateway-conversation-create-0001")
	if err != nil {
		t.Fatal(err)
	}
	sendID := "morde_" + strings.Repeat("a", 64)
	const mordeConversationID = "c1234567"
	modelCapability := app.OpenMausBotModelCapabilityPrefix + strings.Repeat("a", 43)
	capabilities.token = modelCapability
	capabilities.value = app.OpenMausBotModelCapability{TurnID: "e731686d-91bd-4fbe-83ad-e580e116ea00", OwnerID: ownerID,
		BotID: botID, RuntimeBotID: runtimeBot.ID, ConversationID: mordeConversationID, RuntimeConversationID: conversation.ID,
		SendID: sendID, Scope: app.OpenMausBotModelCapabilityScope, ExpiresAt: time.Now().Add(time.Minute)}
	receipt, err := manager.SendOpenMausBotMessageWithModelCapability(ctx, ownerID, runtimeBot.ID, conversation.ID, sendID,
		"Answer using the synthetic Morde model.", modelCapability)
	if err != nil || receipt.RuntimeMessageID == "" {
		t.Fatalf("send managed message: receipt=%+v err=%v", receipt, err)
	}

	deadline := time.Now().Add(20 * time.Second)
	var transcriptReply string
	for time.Now().Before(deadline) {
		page, err := manager.ListOpenMausBotMessages(ctx, ownerID, runtimeBot.ID, conversation.ID, "", 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, message := range page.Items {
			var value struct {
				Role string `json:"role"`
				Text string `json:"text"`
			}
			if json.Unmarshal(message.Payload, &value) == nil && value.Role == "bot" && value.Text != "" {
				transcriptReply = value.Text
				break
			}
		}
		if transcriptReply != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if transcriptReply != "Synthetic Morde reply" {
		t.Fatalf("synthetic model reply was not recorded in the OpenMausBot transcript: %q", transcriptReply)
	}
	calls := modelGateway.snapshot()
	if len(calls) != 1 || calls[0].Source != app.ModelCallOpenMausBot || calls[0].OpenMausBot == nil || calls[0].OpenMausBot.OwnerID != ownerID ||
		calls[0].Principal.UserID != "" || calls[0].ModelID != modelID || len(calls[0].CallID) < 16 {
		t.Fatalf("Morde did not receive one user-scoped, idempotent model call: %#v", calls)
	}
	verified, err := capabilities.Verify(ctx, modelCapability)
	if err != nil || verified.OwnerID != ownerID || verified.BotID != botID || verified.RuntimeBotID != runtimeBot.ID ||
		verified.ConversationID != mordeConversationID || verified.RuntimeConversationID != conversation.ID || verified.SendID != sendID {
		t.Fatalf("model call capability scope changed: capability=%+v err=%v", verified, err)
	}
	deadline = time.Now().Add(10 * time.Second)
	for {
		_, _, err = manager.OpenMausBotModelExecution(ctx, verified)
		if err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("completed upstream turn remained model-active")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

type postgresSyntheticModel struct {
	coord     *coordinationModel
	switching *inFlightModelSwitch
	routine   bool
	pool      *pgxpool.Pool
	state     chan string
	tools     chan int
	ask       bool
	afterExit chan struct{}
	actions   *desktopActions
}

type desktopActions struct {
	calls    atomic.Int32
	started  chan struct{}
	canceled chan struct{}
}

func (a *desktopActions) complete(ctx context.Context, request app.ModelRequest) (app.ModelResponse, error) {
	usage := app.ModelUsage{Known: true, InputTokens: 3, OutputTokens: 4}
	switch a.calls.Add(1) {
	case 1:
		return app.ModelResponse{ToolCalls: []app.ModelToolCall{{CallID: "synthetic-ask-1", Name: "ask_user",
			Arguments: `{"questions":[{"question":"Which scope?"}]}`}}, StopReason: "tool_calls", Usage: usage}, nil
	case 2:
		for _, item := range request.Input {
			if strings.Contains(item.Output, "SyntheticScope42") || strings.Contains(item.Text, "SyntheticScope42") {
				return app.ModelResponse{Text: "Verified answer from desktop", StopReason: "stop", Usage: usage}, nil
			}
		}
		return app.ModelResponse{}, errors.New("desktop answer missing from follow-up")
	case 3:
		close(a.started)
		select {
		case <-ctx.Done():
			close(a.canceled)
			return app.ModelResponse{}, ctx.Err()
		case <-time.After(40 * time.Second):
			return app.ModelResponse{}, errors.New("desktop stop timeout")
		}
	default:
		return app.ModelResponse{}, errors.New("unexpected model call after desktop decision")
	}
}

type diagnosticPostgresModelGateway struct {
	*app.ModelGatewayService
	errors chan error
}

func (g *diagnosticPostgresModelGateway) Complete(ctx context.Context, call app.ModelCall) (app.ModelResponse, error) {
	response, err := g.ModelGatewayService.Complete(ctx, call)
	if err != nil {
		select {
		case g.errors <- err:
		default:
		}
	}
	return response, err
}

func (m *postgresSyntheticModel) Complete(ctx context.Context, request app.ModelRequest) (app.ModelResponse, error) {
	if m.coord != nil {
		return m.coord.complete(request)
	}
	if m.routine {
		return app.ModelResponse{Text: "Synthetic routine reply", StopReason: "stop",
			Usage: app.ModelUsage{Known: true, InputTokens: 3, OutputTokens: 4}}, nil
	}
	var state string
	if err := m.pool.QueryRow(ctx, `SELECT state FROM openmausbot_message_deliveries LIMIT 1`).Scan(&state); err != nil {
		return app.ModelResponse{}, err
	}
	m.state <- state
	if m.switching != nil {
		return m.switching.complete(ctx, request)
	}
	if m.actions != nil {
		return m.actions.complete(ctx, request)
	}
	if m.afterExit != nil {
		var pending bool
		if err := m.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM openmausbot_message_deliveries
WHERE content='代码助手 · 离线交付')`).Scan(&pending); err != nil {
			return app.ModelResponse{}, err
		}
		if pending {
			select {
			case <-ctx.Done():
				return app.ModelResponse{}, ctx.Err()
			case <-m.afterExit:
			}
			return app.ModelResponse{Text: "Synthetic offline delivery", StopReason: "stop",
				Usage: app.ModelUsage{Known: true, InputTokens: 3, OutputTokens: 4}}, nil
		}
	}
	if m.tools != nil {
		m.tools <- len(request.Tools)
	}
	if m.ask {
		return app.ModelResponse{ToolCalls: []app.ModelToolCall{{CallID: "synthetic-ask-1", Name: "ask_user", Arguments: `{"questions":[{"question":"Continue?"}]}`}}, StopReason: "tool_calls", Usage: app.ModelUsage{Known: true, InputTokens: 3, OutputTokens: 4}}, nil
	}
	return app.ModelResponse{Text: "Synthetic PostgreSQL reply", StopReason: "stop", Usage: app.ModelUsage{Known: true, InputTokens: 3, OutputTokens: 4}}, nil
}

func (*postgresSyntheticModel) Check(context.Context, app.ModelEndpoint) (app.ModelCapabilities, error) {
	return app.ModelCapabilities{}, errors.New("unexpected provider probe")
}

type delayedManagedModelReceipt struct {
	*OpenMausBotManager
	release <-chan struct{}
}

type dropOpenMausBotReceiptTransport struct {
	base    http.RoundTripper
	botID   string
	mu      sync.Mutex
	dropped bool
}

func (t *dropOpenMausBotReceiptTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := t.base.RoundTrip(request)
	if err != nil || request.Method != http.MethodPost || request.URL.Path != "/api/bots/"+t.botID+"/messages" ||
		response == nil || response.StatusCode != http.StatusAccepted {
		return response, err
	}
	t.mu.Lock()
	if t.dropped {
		t.mu.Unlock()
		return response, nil
	}
	t.dropped = true
	t.mu.Unlock()
	if closeErr := response.Body.Close(); closeErr != nil {
		return nil, fmt.Errorf("close synthetic accepted receipt: %w", closeErr)
	}
	return nil, errors.New("synthetic runtime response lost after OpenMausBot accepted the message")
}

func (t *dropOpenMausBotReceiptTransport) droppedAcceptedReceipt() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.dropped
}

type managedOpenMausBotSessionVerifier struct {
	managedModelGatewayVerifierStub
	credential string
	principal  identity.Principal
}

func (v managedOpenMausBotSessionVerifier) VerifySession(_ context.Context, credential string) (identity.Principal, error) {
	if credential != v.credential {
		return identity.Principal{}, identity.ErrInvalidCredential
	}
	return v.principal, nil
}

type modelGatewayTestResponse struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (w *modelGatewayTestResponse) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *modelGatewayTestResponse) Write(body []byte) (int, error) {
	_, _ = w.body.Write(body)
	return w.ResponseWriter.Write(body)
}

func (w *modelGatewayTestResponse) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (r delayedManagedModelReceipt) SendOpenMausBotMessageWithModelCapability(ctx context.Context, ownerID, botID, threadID, sendID, text, token string) (app.OpenMausBotRuntimeSendReceipt, error) {
	receipt, err := r.OpenMausBotManager.SendOpenMausBotMessageWithModelCapability(ctx, ownerID, botID, threadID, sendID, text, token)
	select {
	case <-r.release:
		return receipt, err
	case <-ctx.Done():
		return app.OpenMausBotRuntimeSendReceipt{}, ctx.Err()
	}
}

// This opt-in test uses only a newly created database in the dedicated local
// temporary Unix-socket cluster, a fresh child data root, and a synthetic model.
func TestManagedOpenMausBotPostgresModelGatewayEndToEnd(t *testing.T) {
	testManagedOpenMausBotPostgresModelGateway(t, managedBotScenario{hasTools: true})
}

func TestManagedOpenMausBotMessageAPIRecoversAfterRuntimeRestart(t *testing.T) {
	testManagedOpenMausBotPostgresModelGateway(t, managedBotScenario{hasTools: true, apiRestartRecovery: true})
}

func TestManagedOpenMausBotDesktopEndToEnd(t *testing.T) {
	if os.Getenv("MORDE_OPENMAUSBOT_PC_E2E") != "1" {
		t.Skip("set MORDE_OPENMAUSBOT_PC_E2E=1 to exercise the local morde-pc build")
	}
	testManagedOpenMausBotPostgresModelGateway(t, managedBotScenario{desktop: true})
}

func TestManagedOpenMausBotDesktopActionsEndToEnd(t *testing.T) {
	if os.Getenv("MORDE_OPENMAUSBOT_PC_E2E") != "1" {
		t.Skip("set MORDE_OPENMAUSBOT_PC_E2E=1 to exercise desktop decisions")
	}
	testManagedOpenMausBotPostgresModelGateway(t, managedBotScenario{desktop: true, desktopActions: true, hasTools: true})
}

type managedBotScenario struct {
	switchInFlight, routine bool
	coordination            *coordinationModel
	renewal                 *renewalProbe

	hasTools, legacyCatalog, revokeDuringTurn, apiRestartRecovery, desktop, desktopActions bool
}

func testManagedOpenMausBotPostgresModelGateway(t *testing.T, scenario managedBotScenario) {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	if os.Getenv("MORDE_OPENMAUSBOT_REAL_DB_E2E") != "1" {
		t.Skip("set MORDE_OPENMAUSBOT_REAL_DB_E2E=1 for the isolated PostgreSQL runtime test")
	}
	config, err := pgxpool.ParseConfig(os.Getenv("CH_TEST_DATABASE_URL"))
	if err != nil || !strings.HasPrefix(config.ConnConfig.Host, "/tmp/morde2-model-identity-") &&
		!strings.HasPrefix(config.ConnConfig.Host, "/private/tmp/morde2-model-identity-") {
		t.Fatal("test requires a dedicated morde2-model-identity temporary Unix socket")
	}
	hasTools, legacyCatalog := scenario.hasTools, scenario.legacyCatalog
	revokeDuringTurn, apiRestartRecovery := scenario.revokeDuringTurn, scenario.apiRestartRecovery
	timeout := 90 * time.Second
	if scenario.desktop {
		timeout = 3 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	admin, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	database := "morde_runtime_test_" + hex.EncodeToString(random[:])
	if _, err := admin.Exec(ctx, `CREATE DATABASE "`+database+`"`); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, end := context.WithTimeout(context.Background(), 15*time.Second)
		defer end()
		if _, err := admin.Exec(cleanup, `DROP DATABASE "`+database+`" WITH (FORCE)`); err != nil {
			t.Errorf("drop isolated database: %v", err)
		}
	}()
	childConfig := config.Copy()
	childConfig.ConnConfig.Database = database
	pool, err := pgxpool.NewWithConfig(ctx, childConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	store := postgres.New(pool)
	sealer, err := app.NewSealer(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetOperationResultSealer(sealer); err != nil {
		t.Fatal(err)
	}
	passwordHash := "synthetic-hash"
	if scenario.desktop {
		hash, err := bcrypt.GenerateFromPassword([]byte("desktop-test-only"), bcrypt.MinCost)
		if err != nil {
			t.Fatal(err)
		}
		passwordHash = string(hash)
	}
	user, err := store.CreateUser(ctx, identity.User{ID: "u1234567", Name: "synthetic-user", PasswordHash: passwordHash,
		Role: identity.RoleUser, Status: identity.StatusPending, QuotaHosts: 3, QuotaCPUMilli: 10000, QuotaMemMiB: 20000,
		DefaultHostCPUMilli: 1000, DefaultHostMemMiB: 2048})
	if err != nil {
		t.Fatal(err)
	}
	user.Status = identity.StatusApproved
	if _, err := store.UpdateUser(ctx, "system", identity.StatusPending, user); err != nil {
		t.Fatal(err)
	}
	if scenario.desktop {
		other := user
		other.ID, other.Name, other.Status = "u7654321", "another-user", identity.StatusPending
		other.PasswordHash = passwordHash
		if _, err := store.CreateUser(ctx, other); err != nil {
			t.Fatal(err)
		}
		other.Status = identity.StatusApproved
		if _, err := store.UpdateUser(ctx, "system", identity.StatusPending, other); err != nil {
			t.Fatal(err)
		}
	} else {
		digest := sha256.Sum256([]byte("synthetic-session-token"))
		if _, err := store.CreateToken(ctx, identity.Token{ID: "t1234567", OwnerID: user.ID, Kind: identity.KindSession,
			SecretHash: digest[:], ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	ciphertext, err := sealer.Seal([]byte("synthetic-provider-key"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO model_connections(id,owner_id,name,base_url,model_name,api_key_cipher,capability_text,capability_tools,checked_at)
VALUES ('p1234567',NULL,'synthetic','https://model.example/v1','synthetic-model',$1,true,$2,now())`, ciphertext, hasTools); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO model_account_budgets(owner_id,token_limit,max_concurrent) VALUES ($1,2000000,1)`, user.ID); err != nil {
		t.Fatal(err)
	}
	model := &postgresSyntheticModel{routine: scenario.routine, pool: pool, state: make(chan string, 8), tools: make(chan int, 8), ask: revokeDuringTurn}
	if scenario.coordination != nil {
		model.coord = scenario.coordination
		if model.coord.revoke || model.coord.archive || model.coord.two {
			model.coord.started = make(chan struct{}, 2)
			model.coord.release = make(chan struct{})
		}
		if _, err := pool.Exec(ctx, "UPDATE model_account_budgets SET max_concurrent=4 WHERE owner_id=$1", user.ID); err != nil {
			t.Fatal(err)
		}
	}
	if scenario.switchInFlight {
		model.switching = &inFlightModelSwitch{started: make(chan string, 2), release: make(chan struct{})}
	}
	if scenario.desktop {
		model.afterExit = make(chan struct{})
		if scenario.desktopActions {
			model.actions = &desktopActions{started: make(chan struct{}), canceled: make(chan struct{})}
		}
	}
	models, err := app.NewModelConnectionService(store, sealer, model, []string{"model.example"})
	if err != nil {
		t.Fatal(err)
	}
	modelGateway, err := app.NewModelGatewayService(store, models, model)
	if err != nil {
		t.Fatal(err)
	}
	if err := modelGateway.SetModelResponseSealer(sealer); err != nil {
		t.Fatal(err)
	}
	diagnosticGateway := &diagnosticPostgresModelGateway{ModelGatewayService: modelGateway, errors: make(chan error, 4)}
	capabilities, err := app.NewOpenMausBotModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	executions := &managedModelExecutionVerifier{}
	coordinationAuthority, err := app.NewOpenMausBotCoordinationAuthority(store, executions)
	if err != nil {
		t.Fatal(err)
	}
	routineAuthority, err := app.NewOpenMausBotRoutineAuthority(store, executions)
	if err != nil {
		t.Fatal(err)
	}
	hosts := managedModelGatewayHostStub{}
	router, err := api.New(api.Deps{Hosts: hosts, TLSAuthorizer: hosts, Verifier: managedModelGatewayVerifierStub{},
		RoutineAuthority: routineAuthority, CoordinationAuthority: coordinationAuthority, Auth: managedModelGatewayAuthStub{}, ModelGateway: diagnosticGateway, OpenMausBotModelCapabilities: capabilities,
		OpenMausBotModelExecutions: executions, MCPDisabled: true}, api.Options{
		Logger: zap.NewNop(), Metrics: prometheus.NewRegistry(), APIMaxBodyBytes: 1 << 20, MCPMaxBodyBytes: 1 << 20,
		SessionTTL: time.Hour, HostScheme: "http", PortalDomain: "portal.example.test", HostSuffix: "hosts.invalid", PreviewPortMin: 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	modelErrors := make(chan int, 4)
	modelErrorBodies := make(chan string, 4)
	modelAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		response := &modelGatewayTestResponse{ResponseWriter: w, status: http.StatusOK}
		if scenario.renewal != nil {
			scenario.renewal.holdResponse(w, r, router)
			return
		}
		if scenario.coordination != nil && scenario.coordination.limit != nil &&
			strings.HasPrefix(r.Header.Get("Authorization"), "Bearer "+app.OpenMausBotCoordinationPrefix) {
			if _, err := pool.Exec(r.Context(), "UPDATE model_account_budgets SET token_limit=1 WHERE owner_id=$1", user.ID); err != nil {
				t.Errorf("adjust synthetic child budget: %v", err)
			}
			router.ServeHTTP(response, r)
			select {
			case scenario.coordination.limit <- response.status:
			default:
			}
			return
		}
		router.ServeHTTP(response, r)
		if response.status >= 400 {
			select {
			case modelErrors <- response.status:
			default:
			}
			select {
			case modelErrorBodies <- response.body.String():
			default:
			}
		}
	}))
	defer modelAPI.Close()
	projectRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dataRoot := t.TempDir()
	managerOptions := OpenMausBotManagerOptions{ProjectRoot: projectRoot, DataRoot: dataRoot,
		StartupTimeout: 45 * time.Second, ModelGatewayURL: modelAPI.URL + "/api/model/v1",
		ModelCatalogForUser: func(ownerID string) ([]app.OpenMausBotModelCatalogEntry, error) {
			return models.AvailableOpenMausBotModelCatalog(context.Background(), ownerID)
		}}
	manager, err := NewOpenMausBotManager(managerOptions)
	if err != nil {
		t.Fatal(err)
	}
	defer stopTestManagerChildren(manager)
	executions.manager.Store(manager)
	release := make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	service, err := app.NewOpenMausBotServiceWithModelCapabilities(store, delayedManagedModelReceipt{
		OpenMausBotManager: manager, release: release,
	}, capabilities)
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{UserID: user.ID, Role: identity.RoleUser, Kind: identity.KindSession, TokenID: "t1234567"}
	if scenario.desktop {
		if _, err := pool.Exec(ctx, `INSERT INTO model_connections(id,owner_id,name,base_url,model_name,api_key_cipher,capability_text,capability_tools,checked_at)
VALUES ('p7654321',$1,'second synthetic','https://model.example/v1','synthetic-alternate',$2,true,false,now())`, user.ID, ciphertext); err != nil {
			t.Fatal(err)
		}
		releaseOnce.Do(func() { close(release) })
		deps := api.Deps{
			OpenMausBots: service, ModelGateway: diagnosticGateway, OpenMausBotModelCapabilities: capabilities,
			OpenMausBotModelExecutions: executions, ModelConnections: models, MCPDisabled: true,
		}
		desktopAPI := managedDesktopAPI(t, ctx, store, deps)
		defer desktopAPI.Close()
		if scenario.desktopActions {
			// Synchronize on the local test provider, never on a UI timer.
			signal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				select {
				case <-r.Context().Done():
				case <-ctx.Done():
				case <-model.actions.started:
					w.WriteHeader(http.StatusNoContent)
				}
			}))
			defer signal.Close()
			runDesktopMode(t, ctx, projectRoot, desktopAPI.URL, "actions", "MORDE_TEST_MODEL_STARTED="+signal.URL)
			select {
			case <-model.actions.canceled:
			case <-time.After(10 * time.Second):
				t.Fatal("desktop stop did not cancel the target model call")
			}
			if calls := model.actions.calls.Load(); calls != 3 {
				t.Fatalf("expected three calls including a single answer and one cancellation, got %d", calls)
			}
			return
		}
		restart := func() string {
			var botID, threadID string
			if err := pool.QueryRow(ctx, `SELECT b.upstream_bot_id,c.upstream_thread_id
FROM openmausbot_message_deliveries d
JOIN openmausbot_bot_mappings b USING(owner_id,bot_id)
JOIN openmausbot_conversation_mappings c USING(owner_id,bot_id,conversation_id)
WHERE d.owner_id=$1 AND d.content='代码助手 · 离线交付'`, user.ID).Scan(&botID, &threadID); err != nil {
				t.Fatal(err)
			}
			if err := waitForManagedOpenMausBotReply(ctx, manager, user.ID, botID, threadID, "Synthetic offline delivery"); err != nil {
				t.Fatalf("no persisted answer after closing the desktop: %v", err)
			}
			desktopAPI.Close()
			stopTestManagerChildren(manager)
			next, err := NewOpenMausBotManager(managerOptions)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { stopTestManagerChildren(next) })
			executions.manager.Store(next)
			deps.OpenMausBots, err = app.NewOpenMausBotServiceWithModelCapabilities(store, next, capabilities)
			if err != nil {
				t.Fatal(err)
			}
			apiAfterRestart := managedDesktopAPI(t, ctx, store, deps)
			t.Cleanup(apiAfterRestart.Close)
			return apiAfterRestart.URL
		}
		runManagedDesktop(t, ctx, projectRoot, desktopAPI.URL, pool, user.ID, model.afterExit, restart)
		return
	}
	bot, _, err := service.Create(ctx, principal, app.CreateOpenMausBotCommand{Name: "Synthetic Bot", IdempotencyKey: "real-db-bot-create-1"})
	if err != nil {
		t.Fatal(err)
	}
	if scenario.routine {
		runManagedRoutine(t, ctx, principal, bot, store, pool, manager, managerOptions, service, capabilities, executions)
		return
	}
	if legacyCatalog {
		// Emulate an old Portal updating a new runtime: absent fields must
		// replace, not inherit, the previously enabled capabilities.
		manager.mu.Lock()
		instance := manager.instances[openMausBotUserKey(user.ID)]
		manager.mu.Unlock()
		if instance == nil {
			t.Fatal("synthetic runtime was not started")
		}
		instance.mu.Lock()
		state := instance.state
		instance.mu.Unlock()
		put := func(body string) int {
			request, err := http.NewRequest(http.MethodPut, openMausBotAddress(state.Port)+"/api/morde/model-catalog", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set(OpenMausBotCapabilityHeader, state.Capability)
			response, err := manager.client.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := response.Body.Close(); err != nil {
					t.Errorf("close synthetic catalog response: %v", err)
				}
			}()
			return response.StatusCode
		}
		if status := put(`{"model_ids":["p1234567"],"tool_model_ids":["p7654321"]}`); status != http.StatusBadRequest {
			t.Fatalf("out-of-catalog capability was accepted: %d", status)
		}
		if status := put(`{"model_ids":["p1234567"]}`); status != http.StatusOK {
			t.Fatalf("legacy catalog update failed: %d", status)
		}
	}
	conversation, _, err := service.CreateConversation(ctx, principal, app.CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Synthetic conversation", IdempotencyKey: "real-db-conversation-1"})
	if err != nil {
		t.Fatal(err)
	}
	if scenario.renewal != nil {
		releaseOnce.Do(func() { close(release) })
		runModelRenewal(t, ctx, principal, service, manager, model, bot, conversation, scenario.renewal, router, store)
		return
	}
	if scenario.coordination != nil {
		releaseOnce.Do(func() { close(release) })
		runManagedCoordination(t, ctx, service, manager, model, principal, bot, conversation, modelErrors)
		return
	}
	if scenario.switchInFlight {
		releaseOnce.Do(func() { close(release) })
		runManagedInFlightSwitch(t, ctx, service, manager, model, principal, bot, conversation, ciphertext)
		return
	}
	if apiRestartRecovery {
		runManagedOpenMausBotMessageAPIRecovery(t, ctx, user, principal, bot, conversation, store, pool, manager,
			managerOptions, service, diagnosticGateway, capabilities, executions, model, release, &releaseOnce)
		return
	}
	type sendResult struct {
		delivery app.OpenMausBotMessageDelivery
		err      error
	}
	sent := make(chan sendResult, 1)
	go func() {
		delivery, _, err := service.SendConversationMessage(ctx, principal, app.SendOpenMausBotMessageCommand{
			BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: "real_db_message_1",
			IdempotencyKey: "real-db-message-key-1", Text: "Answer using the synthetic model."})
		sent <- sendResult{delivery: delivery, err: err}
	}()
	select {
	case state := <-model.state:
		if state != "sending" {
			t.Fatalf("first provider dispatch occurred in state %q, want sending", state)
		}
	case status := <-modelErrors:
		var gatewayErr error
		select {
		case gatewayErr = <-diagnosticGateway.errors:
		default:
		}
		t.Fatalf("model gateway rejected the synthetic upstream request: HTTP %d, gateway error: %v", status, gatewayErr)
	case result := <-sent:
		t.Fatalf("Morde send ended before the provider request: %+v, err=%v", result.delivery, result.err)
	case <-ctx.Done():
		t.Fatal("first model call did not reach the synthetic provider")
	}
	if count := <-model.tools; (hasTools && !legacyCatalog && count == 0) || ((!hasTools || legacyCatalog) && count != 0) {
		t.Fatalf("synthetic model received %d tools, tools capability = %t, legacy catalog = %t", count, hasTools, legacyCatalog)
	}
	releaseOnce.Do(func() { close(release) })
	result := <-sent
	if result.err != nil || result.delivery.State != app.OpenMausBotMessageAccepted {
		t.Fatalf("Morde send result = %+v, err=%v", result.delivery, result.err)
	}
	if revokeDuringTurn {
		var requestID string
		deadline := time.Now().Add(15 * time.Second)
		for requestID == "" && time.Now().Before(deadline) {
			page, err := manager.ListOpenMausBotMessages(ctx, user.ID, bot.RuntimeID, conversation.RuntimeID, "", 100)
			if err != nil {
				t.Fatal(err)
			}
			for _, message := range page.Items {
				var value struct {
					Card struct {
						RequestID string `json:"requestId"`
					} `json:"card"`
				}
				if json.Unmarshal(message.Payload, &value) == nil && value.Card.RequestID != "" {
					requestID = value.Card.RequestID
				}
			}
			if requestID == "" {
				time.Sleep(100 * time.Millisecond)
			}
		}
		if requestID == "" {
			t.Fatal("synthetic tool question did not open")
		}
		if _, err := pool.Exec(ctx, `UPDATE model_connections SET capability_tools=false WHERE id='p1234567'`); err != nil {
			t.Fatal(err)
		}
		if _, err := manager.HandlerForUser(user.ID); err != nil {
			t.Fatalf("refresh revoked capability: %v", err)
		}
		if _, _, err := manager.RespondOpenMausBotRequest(ctx, user.ID, bot.RuntimeID, conversation.RuntimeID, requestID, "answer", "Yes"); err != nil {
			t.Fatalf("answer synthetic request: %v", err)
		}
		select {
		case status := <-modelErrors:
			var gatewayErr error
			select {
			case gatewayErr = <-diagnosticGateway.errors:
			default:
			}
			if status < 400 || gatewayErr == nil || !strings.Contains(gatewayErr.Error(), "does not support tool calls") {
				t.Fatalf("unexpected gateway rejection: status=%d err=%v", status, gatewayErr)
			}
			select {
			case body := <-modelErrorBodies:
				if !strings.Contains(body, "selected model does not support tool calls required by this conversation") || !strings.Contains(body, `"code":"unsupported"`) {
					t.Fatalf("capability reason or stable code missing from response: %s", body)
				}
			case <-time.After(time.Second):
				t.Fatal("model gateway did not return an error body")
			}
		case <-time.After(15 * time.Second):
			t.Fatal("revoked capability did not reject the next model call")
		}
		select {
		case count := <-model.tools:
			t.Fatalf("provider was called after revocation with %d tools", count)
		default:
		}
		deadline = time.Now().Add(10 * time.Second)
		seenReason := false
		for !seenReason && time.Now().Before(deadline) {
			page, err := manager.ListOpenMausBotMessages(ctx, user.ID, bot.RuntimeID, conversation.RuntimeID, "", 100)
			if err != nil {
				t.Fatal(err)
			}
			for _, message := range page.Items {
				if strings.Contains(string(message.Payload), "selected model does not support tool calls") {
					seenReason = true
				}
			}
			if !seenReason {
				time.Sleep(100 * time.Millisecond)
			}
		}
		if !seenReason {
			t.Fatal("capability reason was not recorded for the conversation")
		}
		return
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		page, err := manager.ListOpenMausBotMessages(ctx, user.ID, bot.RuntimeID, conversation.RuntimeID, "", 100)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, message := range page.Items {
			var value struct{ Role, Text string }
			if json.Unmarshal(message.Payload, &value) == nil && value.Role == "bot" && value.Text == "Synthetic PostgreSQL reply" {
				found = true
			}
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("synthetic provider response was not recorded by OpenMausBot")
		}
		time.Sleep(100 * time.Millisecond)
	}
	var state, messageID, executionID string
	var input, output int64
	if err := pool.QueryRow(ctx, `SELECT l.state,l.input_tokens,l.output_tokens,t.runtime_message_id,t.runtime_execution_id
FROM model_call_ledger l JOIN openmausbot_model_turns t ON t.id=l.openmausbot_turn_id
WHERE l.owner_id=$1 AND l.source='openmausbot'`, user.ID).Scan(&state, &input, &output, &messageID, &executionID); err != nil ||
		state != "settled" || input != 3 || output != 4 || messageID == "" || executionID == "" {
		t.Fatalf("model ledger not settled against real execution: state=%q usage=%d/%d binding=%q/%q err=%v",
			state, input, output, messageID, executionID, err)
	}
	if messageID == result.delivery.SendID {
		t.Fatalf("synthetic send and upstream message unexpectedly share identity %q", messageID)
	}
}

func runManagedOpenMausBotMessageAPIRecovery(t *testing.T, ctx context.Context, user identity.User,
	principal identity.Principal, bot app.OpenMausBot, conversation app.OpenMausBotConversation,
	store *postgres.Store, pool *pgxpool.Pool, manager *OpenMausBotManager, managerOptions OpenMausBotManagerOptions,
	service *app.OpenMausBotService, modelGateway *diagnosticPostgresModelGateway,
	capabilities *app.OpenMausBotModelCapabilityService, executions *managedModelExecutionVerifier,
	model *postgresSyntheticModel, release chan struct{}, releaseOnce *sync.Once) {
	t.Helper()
	credential := "chs_t1234567_" + strings.Repeat("A", 43)
	verifier := managedOpenMausBotSessionVerifier{credential: credential, principal: principal}
	firstAPI := managedOpenMausBotHTTPServer(t, service, modelGateway, capabilities, executions, verifier, nil)
	client := &http.Client{Timeout: 45 * time.Second}
	const messageText = "Answer using the synthetic model after restart."
	const clientMessageID = "real_db_api_restart_1"
	const idempotencyKey = "real-db-api-restart-message-1"
	messagePath := fmt.Sprintf("/api/bots/%s/conversations/%s/messages", bot.ID, conversation.ID)
	baseTransport := &http.Transport{Proxy: nil, ResponseHeaderTimeout: 10 * time.Second, IdleConnTimeout: 30 * time.Second}
	defer baseTransport.CloseIdleConnections()
	dropper := &dropOpenMausBotReceiptTransport{base: baseTransport, botID: bot.RuntimeID}
	manager.runtimeHTTPTransport = dropper
	type requestResult struct {
		status int
		body   []byte
		err    error
	}
	firstResponse := make(chan requestResult, 1)
	go func() {
		status, body, err := managedOpenMausBotAPIRequest(client, firstAPI.URL, credential, http.MethodPost,
			messagePath, idempotencyKey, messageText, clientMessageID)
		firstResponse <- requestResult{status: status, body: body, err: err}
	}()
	select {
	case state := <-model.state:
		if state != "sending" {
			t.Fatalf("first provider call occurred in delivery state %q, want sending", state)
		}
	case <-ctx.Done():
		t.Fatal("Morde HTTP message send did not reach the synthetic provider")
	}
	select {
	case count := <-model.tools:
		if count == 0 {
			t.Fatal("synthetic provider did not receive the enabled tool catalog")
		}
	case <-ctx.Done():
		t.Fatal("synthetic provider did not report the model request")
	}
	if err := waitForManagedOpenMausBotReply(ctx, manager, user.ID, bot.RuntimeID, conversation.RuntimeID, "Synthetic PostgreSQL reply"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		var settled int
		err := pool.QueryRow(ctx, `SELECT count(*) FROM model_call_ledger WHERE owner_id=$1 AND source='openmausbot' AND state='settled'`, user.ID).Scan(&settled)
		if err == nil && settled == 1 {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("synthetic model call did not settle before the runtime restart")
		}
		time.Sleep(50 * time.Millisecond)
	}
	releaseOnce.Do(func() { close(release) })
	posted := <-firstResponse
	if !dropper.droppedAcceptedReceipt() {
		t.Fatal("runtime did not accept a message before the synthetic HTTP response was lost")
	}
	if posted.err != nil || posted.status != http.StatusAccepted {
		t.Fatalf("first Morde message API response = %d %s, err=%v", posted.status, posted.body, posted.err)
	}
	var sent struct {
		ClientMessageID string                      `json:"client_message_id"`
		State           app.OpenMausBotMessageState `json:"state"`
	}
	if err := json.Unmarshal(posted.body, &sent); err != nil || sent.ClientMessageID != clientMessageID || sent.State != app.OpenMausBotMessageUnknown {
		t.Fatalf("lost runtime receipt was not preserved as unknown: response=%s err=%v", posted.body, err)
	}
	firstAPI.Close()

	// Recreate both the runtime manager and the Morde API service while keeping
	// only the isolated fixture database and the fresh synthetic runtime data.
	stopTestManagerChildren(manager)
	restartedManager, err := NewOpenMausBotManager(managerOptions)
	if err != nil {
		t.Fatal(err)
	}
	defer stopTestManagerChildren(restartedManager)
	executions.manager.Store(restartedManager)
	restartedService, err := app.NewOpenMausBotServiceWithModelCapabilities(store, restartedManager, capabilities)
	if err != nil {
		t.Fatal(err)
	}
	restartedAPI := managedOpenMausBotHTTPServer(t, restartedService, modelGateway, capabilities, executions, verifier, nil)
	defer restartedAPI.Close()
	status, body, err := managedOpenMausBotAPIRequest(client, restartedAPI.URL, credential, http.MethodGet, messagePath, "", "", "")
	if err != nil || status != http.StatusOK {
		t.Fatalf("recovered message history = %d %s, err=%v", status, body, err)
	}
	var page struct {
		Items      []json.RawMessage `json:"items"`
		Deliveries []struct {
			ClientMessageID string                      `json:"client_message_id"`
			State           app.OpenMausBotMessageState `json:"state"`
		} `json:"deliveries"`
	}
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("decode recovered history: %v; body=%s", err, body)
	}
	userCount, botCount := 0, 0
	for _, raw := range page.Items {
		var item struct {
			Role string `json:"role"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			t.Fatalf("decode projected transcript item %s: %v", raw, err)
		}
		if item.Role == "user" && item.Text == messageText {
			userCount++
		}
		if item.Role == "bot" && item.Text == "Synthetic PostgreSQL reply" {
			botCount++
		}
	}
	if userCount != 1 || botCount != 1 {
		t.Fatalf("restart reconciliation duplicated or lost transcript entries: user=%d bot=%d items=%s", userCount, botCount, body)
	}
	deliveryAccepted := false
	for _, delivery := range page.Deliveries {
		if delivery.ClientMessageID == clientMessageID && delivery.State == app.OpenMausBotMessageAccepted {
			deliveryAccepted = true
		}
	}
	if !deliveryAccepted {
		runtimePage, runtimeErr := restartedManager.ListOpenMausBotMessages(ctx, user.ID, bot.RuntimeID, conversation.RuntimeID, "", 100)
		t.Fatalf("transcript evidence did not reconcile the persisted delivery: deliveries=%+v projected=%s raw=%+v runtimeErr=%v",
			page.Deliveries, body, runtimePage.Items, runtimeErr)
	}
	status, body, err = managedOpenMausBotAPIRequest(client, restartedAPI.URL, credential, http.MethodPost,
		messagePath, idempotencyKey, messageText, clientMessageID)
	if err != nil || status != http.StatusAccepted {
		t.Fatalf("idempotent message replay = %d %s, err=%v", status, body, err)
	}
	sent = struct {
		ClientMessageID string                      `json:"client_message_id"`
		State           app.OpenMausBotMessageState `json:"state"`
	}{}
	if err := json.Unmarshal(body, &sent); err != nil || sent.ClientMessageID != clientMessageID || sent.State != app.OpenMausBotMessageAccepted {
		t.Fatalf("replay did not return the reconciled result: response=%s err=%v", body, err)
	}
	var calls int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM model_call_ledger WHERE owner_id=$1 AND source='openmausbot'`, user.ID).Scan(&calls); err != nil || calls != 1 {
		t.Fatalf("idempotent replay created another model call: count=%d err=%v", calls, err)
	}
}

func managedOpenMausBotHTTPServer(t *testing.T, service *app.OpenMausBotService,
	modelGateway api.ModelGateway, capabilities *app.OpenMausBotModelCapabilityService,
	executions *managedModelExecutionVerifier, verifier managedOpenMausBotSessionVerifier, models api.ModelConnectionManager) *httptest.Server {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	hosts := managedModelGatewayHostStub{}
	router, err := api.New(api.Deps{Hosts: hosts, TLSAuthorizer: hosts, Verifier: verifier,
		Auth: managedModelGatewayAuthStub{}, ModelGateway: modelGateway, OpenMausBotModelCapabilities: capabilities,
		OpenMausBotModelExecutions: executions, OpenMausBots: service, ModelConnections: models, MCPDisabled: true}, api.Options{
		Logger: zap.NewNop(), Metrics: prometheus.NewRegistry(), APIMaxBodyBytes: 1 << 20, MCPMaxBodyBytes: 1 << 20,
		SessionTTL: time.Hour, HostScheme: "http", PortalDomain: "portal.example.test", HostSuffix: "hosts.invalid", PreviewPortMin: 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	return httptest.NewServer(router)
}

func managedOpenMausBotAPIRequest(client *http.Client, baseURL, credential, method, path, idempotencyKey, text, clientMessageID string) (int, []byte, error) {
	var body io.Reader
	if method == http.MethodPost {
		encoded, err := json.Marshal(struct {
			ClientMessageID string `json:"client_message_id"`
			Text            string `json:"text"`
		}{ClientMessageID: clientMessageID, Text: text})
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, baseURL+path, body)
	if err != nil {
		return 0, nil, err
	}
	request.AddCookie(&http.Cookie{Name: "ch_portal", Value: credential})
	request.Header.Set("Origin", baseURL)
	if method == http.MethodPost {
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	responseBody, readErr := io.ReadAll(response.Body)
	closeErr := response.Body.Close()
	if readErr != nil {
		return response.StatusCode, nil, readErr
	}
	if closeErr != nil {
		return response.StatusCode, nil, closeErr
	}
	return response.StatusCode, responseBody, nil
}

func waitForManagedOpenMausBotReply(ctx context.Context, manager *OpenMausBotManager, ownerID, botID, conversationID, expected string) error {
	for {
		page, err := manager.ListOpenMausBotMessages(ctx, ownerID, botID, conversationID, "", 100)
		if err == nil {
			for _, message := range page.Items {
				var value struct {
					Role string `json:"role"`
					Text string `json:"text"`
				}
				if json.Unmarshal(message.Payload, &value) == nil && value.Role == "bot" && value.Text == expected {
					return nil
				}
			}
		} else if ctx.Err() != nil {
			return errors.Join(ctx.Err(), err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

type desktopAuth struct {
	managedModelGatewayAuthStub
	credentials *app.CredentialService
}

func (a desktopAuth) CurrentUser(ctx context.Context, principal identity.Principal) (api.UserView, error) {
	user, err := a.credentials.CurrentUser(ctx, principal)
	if err != nil {
		return api.UserView{}, err
	}
	return api.UserView{ID: user.ID, Name: user.Name, Role: user.Role, Status: user.Status}, nil
}

func managedDesktopAPI(t *testing.T, ctx context.Context, store *postgres.Store, deps api.Deps) *httptest.Server {
	t.Helper()
	instance, err := store.ServiceInstanceID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	audit, err := app.NewAuditService(store)
	if err != nil {
		t.Fatal(err)
	}
	hosts := managedModelGatewayHostStub{}
	credentials, err := app.NewCredentialService(store, store, store, audit, app.CredentialOptions{
		SessionTTL: time.Hour, TicketTTL: time.Minute, LoginLimit: 10, LoginWindow: time.Minute,
	}, hosts)
	if err != nil {
		t.Fatal(err)
	}
	clients, err := app.NewClientLoginService(store, credentials, nil)
	if err != nil {
		t.Fatal(err)
	}
	deps.Hosts, deps.TLSAuthorizer, deps.Verifier = hosts, hosts, credentials
	deps.Auth, deps.ClientLogin = desktopAuth{credentials: credentials}, clients
	router, err := api.New(deps, api.Options{
		Logger: zap.NewNop(), Metrics: prometheus.NewRegistry(), APIMaxBodyBytes: 1 << 20, MCPMaxBodyBytes: 1 << 20,
		ServiceInstanceID: instance, SessionTTL: time.Hour, HostScheme: "http", PortalDomain: "portal.example.test",
		HostSuffix: "hosts.invalid", PreviewPortMin: 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	return httptest.NewServer(router)
}

func runDesktopMode(t *testing.T, ctx context.Context, projectRoot, origin, mode string, extra ...string) {
	t.Helper()
	cmd := exec.CommandContext(ctx, "node", "scripts/smoke-portal-errors.cjs", "--managed-runtime", mode)
	cmd.Dir = filepath.Join(projectRoot, "clients", "desktop", "harness", "desktop")
	cmd.Env = append(append(os.Environ(), extra...), "MORDE_TEST_BOT_ORIGIN="+origin)
	output, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(output, []byte("PASS managed desktop")) {
		t.Fatalf("desktop flow %s failed (%v): %.1750s", mode, err, output)
	}
}

// Use separate desktop profiles. Both accounts authenticate through client-login.
// The model provider, cloud host and unrelated desktop peripherals stay local stubs.
func runManagedDesktop(t *testing.T, ctx context.Context, projectRoot, origin string, pool *pgxpool.Pool, owner string, afterExit chan struct{}, restart func() string) {
	t.Helper()
	release := sync.OnceFunc(func() { close(afterExit) })
	defer release()
	for _, mode := range []string{"owner", "other", "reopen"} {
		runDesktopMode(t, ctx, projectRoot, origin, mode)
		if mode == "owner" {
			// The first Electron process has exited. The server must finish the
			// accepted message without another client submitting it.
			var accepted int
			if err := pool.QueryRow(ctx, `SELECT count(*) FROM openmausbot_message_deliveries
WHERE owner_id=$1 AND state='accepted' AND content='代码助手 · 离线交付'`, owner).Scan(&accepted); err != nil || accepted != 1 {
				t.Fatalf("pending delivery at exit = %d, err=%v", accepted, err)
			}
			release()
			origin = restart()
		}
	}
	var installations, users int
	if err := pool.QueryRow(ctx, `SELECT count(*),count(DISTINCT owner_id) FROM client_installations
WHERE platform='desktop'`).Scan(&installations, &users); err != nil || installations != 3 || users != 2 {
		t.Fatalf("desktop installations=%d users=%d err=%v", installations, users, err)
	}
	var deliveries, bots, conversations, messages, accepted int
	err := pool.QueryRow(ctx, `SELECT count(*),count(DISTINCT bot_id),count(DISTINCT conversation_id),
        count(DISTINCT client_message_id),count(*) FILTER (WHERE state='accepted')
        FROM openmausbot_message_deliveries WHERE owner_id=$1`, owner).Scan(&deliveries, &bots, &conversations, &messages, &accepted)
	if err != nil || deliveries != 5 || bots != 2 || conversations != 4 || messages != 5 || accepted != 5 {
		t.Fatalf("desktop delivery mismatch: deliveries=%d bots=%d conversations=%d messages=%d accepted=%d err=%v", deliveries, bots, conversations, messages, accepted, err)
	}
	var calls, settled, turns int
	err = pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE state='settled' AND input_tokens=3 AND output_tokens=4),
        count(DISTINCT openmausbot_turn_id) FROM model_call_ledger WHERE owner_id=$1 AND source='openmausbot'`, owner).Scan(&calls, &settled, &turns)
	if err != nil || calls != 5 || settled != 5 || turns != 5 {
		t.Fatalf("desktop settlement mismatch: calls=%d settled=%d turns=%d err=%v", calls, settled, turns, err)
	}
	var matched int
	err = pool.QueryRow(ctx, `SELECT count(*) FROM model_call_ledger l
JOIN openmausbot_model_turns t ON t.id=l.openmausbot_turn_id AND t.owner_id=l.owner_id
JOIN openmausbot_message_deliveries d ON d.owner_id=t.owner_id AND d.bot_id=t.bot_id AND d.conversation_id=t.conversation_id AND d.send_id=t.send_id
WHERE l.owner_id=$1 AND l.source='openmausbot' AND
    ((d.content LIKE '研究助手 · %' AND l.model_id='p7654321') OR (d.content LIKE '代码助手 · 本地合成消息 %' AND l.model_id='p1234567') OR
     (d.content='代码助手 · 离线交付' AND l.model_id='p7654321'))`, owner).Scan(&matched)
	if err != nil || matched != 5 {
		t.Fatalf("model selection did not match the originating Bot: matched=%d err=%v", matched, err)
	}
	t.Log("2 signed-in users, 3 desktop installations, 2 Bots, 4 conversations, 5 accepted messages and 5 settled calls including delivery after exit and recovery after API and runtime restart")
}
