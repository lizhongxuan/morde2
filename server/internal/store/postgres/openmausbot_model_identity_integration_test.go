package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/zap"

	"morde/server/internal/api"
	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

type syntheticOpenMausBotExecutionVerifier struct{}

func (syntheticOpenMausBotExecutionVerifier) OpenMausBotModelExecution(context.Context, app.OpenMausBotModelCapability) (string, string, error) {
	return "message_12345678", "execution_12345678", nil
}

func TestPostgresModelLedgerRejectsUnregisteredSession(t *testing.T) {
	ctx := context.Background()
	store, principal, reservation := modelUsageFixture(t)
	if err := store.ReserveModelCall(ctx, reservation); err != nil {
		t.Fatalf("valid client credential must reserve model budget: %v", err)
	}
	missingTokenID, err := domain.NewTokenID()
	if err != nil {
		t.Fatal(err)
	}
	principal.Kind = identity.KindSession
	principal.TokenID = missingTokenID
	principal.ClientInstallationID = ""
	reservation.Principal = principal
	reservation.CallID = "unregistered-session-model-001"
	digest := sha256.Sum256([]byte("unregistered session"))
	reservation.RequestDigest = digest[:]
	if err := store.ReserveModelCall(ctx, reservation); domain.CodeOf(err) != domain.CodeUnauthenticated {
		t.Fatalf("unregistered session reservation = %v, want unauthenticated", err)
	}
	var rows int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM model_call_ledger WHERE owner_id=$1 AND call_id=$2`, reservation.OwnerID, reservation.CallID).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("unregistered session left %d ledger rows, error %v", rows, err)
	}
}

// This runs only when CH_TEST_DATABASE_URL is set, using the existing fixture's
// freshly migrated temporary database and an in-memory synthetic model client.
func TestPostgresOpenMausBotModelCapabilityUsesAuthorizedBudget(t *testing.T) {
	ctx := context.Background()
	store, credentials, _, owner := clientLoginFixture(t)
	if _, err := store.pool.Exec(ctx, `UPDATE users SET role='admin' WHERE id=$1`, owner.ID); err != nil {
		t.Fatal(err)
	}
	login, err := credentials.Login(ctx, owner.Name, "client-password-123", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	principal, err := credentials.VerifySession(ctx, login.Credential)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `INSERT INTO model_account_budgets(owner_id,token_limit,max_concurrent) VALUES ($1,50000,1)`, owner.ID); err != nil {
		t.Fatal(err)
	}
	sealer, err := app.NewSealer(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	model := &meteredProbeModel{usage: app.ModelUsage{Known: true, InputTokens: 8, OutputTokens: 4}}
	models, err := app.NewModelConnectionService(store, sealer, model, []string{"model.example"})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := models.Create(ctx, principal, app.ModelConnectionCommand{
		Name: "synthetic model", BaseURL: "https://model.example/v1", ModelName: "test-model", APIKey: "synthetic-key", Shared: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var version time.Time
	if err := store.pool.QueryRow(ctx, `UPDATE model_connections SET capability_text=true,checked_at=now() WHERE id=$1 RETURNING updated_at`, connection.ID).Scan(&version); err != nil {
		t.Fatal(err)
	}
	gateway, err := app.NewModelGatewayService(store, models, model)
	if err != nil {
		t.Fatal(err)
	}
	capabilities, err := app.NewOpenMausBotModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	router, err := api.New(api.Deps{
		Hosts: unusedWorkspaceSyncHostService{}, TLSAuthorizer: unusedWorkspaceSyncTLSAuthorizer{},
		Verifier: credentials, Auth: clientLoginHTTPAuth{credentials: credentials}, Admin: clientLoginHTTPAdmin{},
		ModelGateway: gateway, OpenMausBotModelCapabilities: capabilities,
		OpenMausBotModelExecutions: syntheticOpenMausBotExecutionVerifier{}, MCPDisabled: true,
	}, api.Options{
		Logger: zap.NewNop(), Metrics: prometheus.NewRegistry(), APIMaxBodyBytes: 1 << 20, MCPMaxBodyBytes: 1 << 20,
		SessionTTL: 12 * time.Hour, HostScheme: "https", PortalDomain: "portal.example.test",
		HostSuffix: "example-hosts.test", PreviewPortMin: 1024,
		PortalFiles: fstest.MapFS{"admin/index.html": &fstest.MapFile{Data: []byte("<html>admin</html>")}},
	})
	if err != nil {
		t.Fatal(err)
	}

	const botID = "bot_0123456789abcdef0123456789abcdef"
	const conversationID = "c1234567"
	const threadID = "thread_12345678"
	const clientMessageID = "bot-model-message-001"
	const messageKey = "bot-model-idempotency-001"
	const messageText = "synthetic request"
	botHash := sha256.Sum256([]byte("synthetic bot"))
	if _, _, err := store.ReserveOpenMausBot(ctx, owner.ID, botID, "bot-model-create-001", botHash[:], "Synthetic Bot", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetOpenMausBotState(ctx, owner.ID, botID, app.OpenMausBotActive); err != nil {
		t.Fatal(err)
	}
	conversationHash := sha256.Sum256([]byte("synthetic conversation"))
	if _, _, err := store.ReserveOpenMausBotConversation(ctx, owner.ID, botID, conversationID, "bot-model-conversation-001", conversationHash[:], "Synthetic conversation"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ActivateOpenMausBotConversation(ctx, owner.ID, botID, conversationID, threadID, "Synthetic conversation"); err != nil {
		t.Fatal(err)
	}
	messagePayload, err := json.Marshal(struct {
		ClientMessageID string `json:"client_message_id"`
		IdempotencyKey  string `json:"idempotency_key"`
		Text            string `json:"text"`
	}{clientMessageID, messageKey, messageText})
	if err != nil {
		t.Fatal(err)
	}
	messageHash := sha256.Sum256(messagePayload)
	sendID := openMausBotMessageSendID(owner.ID, botID, conversationID, clientMessageID)
	if _, _, err := store.ReserveOpenMausBotMessage(ctx, owner.ID, botID, conversationID, clientMessageID, messageKey, sendID, messageText, messageHash[:]); err != nil {
		t.Fatal(err)
	}
	token, err := capabilities.Issue(ctx, owner.ID, botID, botID, conversationID, threadID, sendID)
	if err != nil {
		t.Fatal(err)
	}
	capability, err := capabilities.Verify(ctx, token)
	if err != nil || capability.OwnerID != owner.ID || capability.BotID != botID || capability.ConversationID != conversationID {
		t.Fatalf("synthetic Bot capability is not bound to the expected turn: %v", err)
	}

	request := func(callID, extra string) *http.Request {
		body := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"synthetic request"}]%s}`, connection.ID, extra)
		req := httptest.NewRequest(http.MethodPost, "/api/model/v1/chat/completions", strings.NewReader(body))
		req.Host = "portal.example.test"
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Origin", "https://portal.example.test")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", callID)
		return req
	}

	// The same model, database and budget succeed with a real synthetic login.
	control := request("bot-model-session-control-001", `,"max_tokens":100`)
	control.AddCookie(&http.Cookie{Name: "ch_portal", Value: login.Credential})
	controlResponse := httptest.NewRecorder()
	router.ServeHTTP(controlResponse, control)
	if controlResponse.Code != http.StatusOK || model.calls != 1 {
		t.Fatalf("session control failed: HTTP %d, provider calls %d, body %s", controlResponse.Code, model.calls, controlResponse.Body.String())
	}

	// A capability for an authorized Bot turn should also pass the real model
	// gateway and ledger.
	botRequest := request("bot-model-capability-001", `,"max_tokens":100`)
	botRequest.Header.Set("Authorization", "Bearer "+token)
	botResponse := httptest.NewRecorder()
	router.ServeHTTP(botResponse, botRequest)
	if botResponse.Code != http.StatusOK {
		var turnRows int
		if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM openmausbot_model_turns WHERE owner_id=$1 AND id=$2::uuid`, owner.ID, capability.TurnID).Scan(&turnRows); err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256([]byte("synthetic ledger diagnosis"))
		ledgerErr := store.ReserveModelCall(ctx, app.ModelCallReservation{
			Source: app.ModelCallOpenMausBot, OpenMausBot: &capability, OwnerID: owner.ID,
			ModelID: connection.ID, ProviderModel: "test-model", ConnectionVersion: version,
			CallID: "bot-model-ledger-diagnosis-001", RequestDigest: digest[:], ReservedTokens: 10,
		})
		t.Fatalf("Bot capability: HTTP %d, provider calls %d, matching turn rows %d, direct ledger error %v (code %s), body %s",
			botResponse.Code, model.calls, turnRows, ledgerErr, domain.CodeOf(ledgerErr), botResponse.Body.String())
	}
	if model.calls != 2 {
		t.Fatalf("Bot capability made %d provider calls, want two including control", model.calls)
	}
	var state string
	var inputTokens, outputTokens int64
	callDigest := sha256.Sum256([]byte(capability.TurnID + "\x00bot-model-capability-001"))
	callID := fmt.Sprintf("omb_%x", callDigest)
	if err := store.pool.QueryRow(ctx, `SELECT state,input_tokens,output_tokens FROM model_call_ledger WHERE owner_id=$1 AND source='openmausbot' AND call_id=$2`, owner.ID, callID).Scan(&state, &inputTokens, &outputTokens); err != nil || state != "settled" || inputTokens != 8 || outputTokens != 4 {
		t.Fatalf("Bot model ledger = %q %d/%d, error %v", state, inputTokens, outputTokens, err)
	}
	// Both the control and the Bot spent 12 tokens. Derive the input hold
	// from the first reservation so this test follows the gateway estimator.
	var inputHold int64
	if err := store.pool.QueryRow(ctx, `SELECT reserved_tokens-100 FROM model_call_ledger
WHERE owner_id=$1 AND source='openmausbot' AND call_id=$2`, owner.ID, callID).Scan(&inputHold); err != nil || inputHold <= 0 {
		t.Fatalf("input hold = %d, err=%v", inputHold, err)
	}
	setBudget := func(remaining int64) {
		t.Helper()
		if _, err := store.pool.Exec(ctx, `UPDATE model_account_budgets SET token_limit=$2 WHERE owner_id=$1`, owner.ID, remaining+24); err != nil {
			t.Fatal(err)
		}
	}
	check := func(key, extra string, wantStatus, wantCalls int) {
		t.Helper()
		req := request(key, extra)
		req.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != wantStatus || model.calls != wantCalls {
			t.Fatalf("%s: HTTP %d calls=%d, want HTTP %d calls=%d", key, response.Code, model.calls, wantStatus, wantCalls)
		}
	}
	if _, err := store.pool.Exec(ctx, `UPDATE model_connections
SET max_output_tokens=128,max_output_override_tokens=128,max_output_source='override' WHERE id=$1`, connection.ID); err != nil {
		t.Fatal(err)
	}
	check("bot-over-model-cap", `,"max_tokens":129`, http.StatusBadRequest, 2)
	setBudget(inputHold)
	check("bot-input-only-budget", "", http.StatusTooManyRequests, 2)
	setBudget(inputHold + 4)
	check("bot-false-project", `,"project_id":"j1234567"`, http.StatusBadRequest, 2)
	check("bot-explicit-over", `,"max_tokens":5`, http.StatusTooManyRequests, 2)
	check("bot-completion-over", `,"max_completion_tokens":5`, http.StatusTooManyRequests, 2)
	check("bot-adaptive-default", "", http.StatusOK, 3)
	check("bot-after-spending", "", http.StatusTooManyRequests, 3)
	setBudget(50000)
	check("bot-adaptive-default", "", http.StatusConflict, 3)
	// Simulate a long pause without sleeping through the capability lifetime.
	if _, err := store.pool.Exec(ctx, `UPDATE openmausbot_model_turns
SET created_at=now()-interval '31 minutes',expires_at=now()-interval '1 minute'
WHERE id=$1 AND owner_id=$2`, capability.TurnID, owner.ID); err != nil {
		t.Fatal(err)
	}
	check("bot-expired-turn", `,"stream":true`, http.StatusUnauthorized, 3)
	var rows, fitted, projects int
	if err := store.pool.QueryRow(ctx, `SELECT count(*),
 count(*) FILTER (WHERE reserved_tokens=$2 AND state='settled' AND input_tokens=8 AND output_tokens=4 AND openmausbot_turn_id=$3),
 (SELECT count(*) FROM project_budget_ledger WHERE actor_id=$1)
FROM model_call_ledger WHERE owner_id=$1 AND source='openmausbot'`, owner.ID, inputHold+4, capability.TurnID).
		Scan(&rows, &fitted, &projects); err != nil || rows != 2 || fitted != 1 || projects != 0 {
		t.Fatalf("Bot reservations=%d exact holds=%d project charges=%d err=%v", rows, fitted, projects, err)
	}
}

func createSyntheticOpenMausBotTurn(t *testing.T, store *Store, ownerID string) (string, string, string, string) {
	t.Helper()
	ctx := context.Background()
	const botID = "bot_0123456789abcdef0123456789abcdef"
	const conversationID = "c1234567"
	const threadID = "thread_12345678"
	const clientMessageID = "capability-message-001"
	const messageKey = "capability-key-0001"
	const messageText = "synthetic capability test"
	botHash := sha256.Sum256([]byte("synthetic bot"))
	if _, _, err := store.ReserveOpenMausBot(ctx, ownerID, botID, "capability-bot-create-001", botHash[:], "Synthetic Bot", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetOpenMausBotState(ctx, ownerID, botID, app.OpenMausBotActive); err != nil {
		t.Fatal(err)
	}
	conversationHash := sha256.Sum256([]byte("synthetic conversation"))
	if _, _, err := store.ReserveOpenMausBotConversation(ctx, ownerID, botID, conversationID, "capability-conversation-001", conversationHash[:], "Synthetic conversation"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ActivateOpenMausBotConversation(ctx, ownerID, botID, conversationID, threadID, "Synthetic conversation"); err != nil {
		t.Fatal(err)
	}
	sendID := openMausBotMessageSendID(ownerID, botID, conversationID, clientMessageID)
	hash := openMausBotMessageRequestHash(clientMessageID, messageKey, messageText)
	if _, _, err := store.ReserveOpenMausBotMessage(ctx, ownerID, botID, conversationID, clientMessageID, messageKey, sendID, messageText, hash); err != nil {
		t.Fatal(err)
	}
	return botID, conversationID, threadID, sendID
}

func TestPostgresOpenMausBotTurnFencesStopBeforeDispatch(t *testing.T) {
	ctx := context.Background()
	store, principal, reservation := modelUsageFixture(t)
	botID, conversationID, threadID, sendID := createSyntheticOpenMausBotTurn(t, store, principal.UserID)
	service, err := app.NewOpenMausBotModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	token, err := service.Issue(ctx, principal.UserID, botID, botID, conversationID, threadID, sendID)
	if err != nil {
		t.Fatal(err)
	}
	capability, err := service.Bind(ctx, token, "message_12345678", "execution_12345678")
	if err != nil {
		t.Fatal(err)
	}
	// A fresh service instance must use the persisted authorization, not memory.
	restarted, err := app.NewOpenMausBotModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	if current, err := restarted.Verify(ctx, token); err != nil || current.TurnID != capability.TurnID ||
		current.RuntimeMessageID != capability.RuntimeMessageID || current.RuntimeExecutionID != capability.RuntimeExecutionID {
		t.Fatalf("persisted authorization after restart: %+v, %v", current, err)
	}
	if _, err := restarted.Bind(ctx, token, "message_12345678", "execution_other_123"); err == nil {
		t.Fatal("new upstream generation took over an existing authorization")
	}
	reservation.Source = app.ModelCallOpenMausBot
	reservation.Principal = identity.Principal{}
	reservation.OpenMausBot = &capability
	reservation.CallID = "bot-stop-fence-model-001"
	if err := store.ReserveModelCall(ctx, reservation); err != nil {
		t.Fatalf("model call while delivery is sending: %v", err)
	}
	if err := service.RevokeSend(ctx, principal.UserID, botID, conversationID, sendID); err != nil {
		t.Fatal(err)
	}
	if err := store.BeginModelCallDispatch(ctx, reservation); domain.CodeOf(err) != domain.CodeUnauthenticated {
		t.Fatalf("revoked turn reached dispatch: %v", err)
	}
	if err := store.AbandonModelCallReservation(ctx, reservation); err != nil {
		t.Fatalf("release revoked, undispatched reservation: %v", err)
	}
	if _, err := restarted.Verify(ctx, token); err == nil {
		t.Fatal("revocation did not survive a service restart")
	}
}

func TestPostgresOpenMausBotTurnRejectsCrossScopeAndDisabledOwner(t *testing.T) {
	ctx := context.Background()
	store, principal, reservation := modelUsageFixture(t)
	botID, conversationID, threadID, sendID := createSyntheticOpenMausBotTurn(t, store, principal.UserID)
	service, err := app.NewOpenMausBotModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	token, err := service.Issue(ctx, principal.UserID, botID, botID, conversationID, threadID, sendID)
	if err != nil {
		t.Fatal(err)
	}
	capability, err := service.Bind(ctx, token, "message_12345678", "execution_12345678")
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*app.OpenMausBotModelCapability){
		func(value *app.OpenMausBotModelCapability) { value.BotID = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" },
		func(value *app.OpenMausBotModelCapability) { value.ConversationID = "c7654321" },
		func(value *app.OpenMausBotModelCapability) { value.RuntimeConversationID = "another_thread_123" },
		func(value *app.OpenMausBotModelCapability) { value.SendID = "morde_" + strings.Repeat("b", 64) },
		func(value *app.OpenMausBotModelCapability) { value.RuntimeExecutionID = "execution_other_123" },
	} {
		altered := capability
		mutate(&altered)
		reservation.Source, reservation.Principal, reservation.OpenMausBot = app.ModelCallOpenMausBot, identity.Principal{}, &altered
		if err := store.ReserveModelCall(ctx, reservation); domain.CodeOf(err) != domain.CodeUnauthenticated {
			t.Fatalf("cross-scope model authorization accepted: %v", err)
		}
	}
	reservation.OpenMausBot, reservation.ProjectID = &capability, "j1234567"
	if err := store.ReserveModelCall(ctx, reservation); domain.CodeOf(err) != domain.CodeUnauthenticated {
		t.Fatalf("personal Bot acquired a project charge: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE users SET status='disabled' WHERE id=$1`, principal.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Verify(ctx, token); err == nil {
		t.Fatal("disabled owner retained model authorization")
	}
}

func TestPostgresOpenMausBotTurnConcurrentIssueAndStop(t *testing.T) {
	ctx := context.Background()
	store, principal, _ := modelUsageFixture(t)
	botID, conversationID, threadID, sendID := createSyntheticOpenMausBotTurn(t, store, principal.UserID)
	service, err := app.NewOpenMausBotModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	const attempts = 12
	start := make(chan struct{})
	tokens := make(chan string, attempts)
	var wait sync.WaitGroup
	for range attempts {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			if token, err := service.Issue(ctx, principal.UserID, botID, botID, conversationID, threadID, sendID); err == nil {
				tokens <- token
			}
		}()
	}
	close(start)
	wait.Wait()
	close(tokens)
	var issued []string
	for token := range tokens {
		issued = append(issued, token)
	}
	if len(issued) != 1 {
		t.Fatalf("concurrent issue created %d authorizations, want one", len(issued))
	}
	if err := service.RevokeSend(ctx, principal.UserID, botID, conversationID, sendID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Verify(ctx, issued[0]); err == nil {
		t.Fatal("stopped authorization remained valid")
	}
	if _, err := service.Issue(ctx, principal.UserID, botID, botID, conversationID, threadID, sendID); err == nil {
		t.Fatal("stopped send received a new authorization")
	}
}

func TestPostgresOpenMausBotQueueCapabilityRecoversAndRotatesAfterBusy(t *testing.T) {
	ctx := context.Background()
	store, principal, _ := modelUsageFixture(t)
	botID, conversationID, threadID, firstSendID := createSyntheticOpenMausBotTurn(t, store, principal.UserID)
	const secondClientID = "capability-message-002"
	const secondIdempotencyKey = "capability-key-0002"
	const secondText = "durable queued dispatch"
	secondSendID := openMausBotMessageSendID(principal.UserID, botID, conversationID, secondClientID)
	if _, replayed, err := store.ReserveOpenMausBotMessage(ctx, principal.UserID, botID, conversationID, secondClientID,
		secondIdempotencyKey, secondSendID, secondText, openMausBotMessageRequestHash(secondClientID, secondIdempotencyKey, secondText)); err != nil || replayed {
		t.Fatalf("reserve queued message replayed=%v err=%v", replayed, err)
	}
	if _, err := store.SetOpenMausBotMessageState(ctx, principal.UserID, botID, conversationID,
		"capability-message-001", app.OpenMausBotMessageAccepted, "runtime_message_001", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE openmausbot_message_deliveries SET next_dispatch_at=clock_timestamp()
WHERE owner_id=$1 AND bot_id=$2 AND conversation_id=$3 AND send_id=$4`, principal.UserID, botID, conversationID, secondSendID); err != nil {
		t.Fatal(err)
	}
	capabilities, err := app.NewOpenMausBotModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	claimQueued := func(lease string) app.OpenMausBotMessageDispatchClaim {
		t.Helper()
		claim, found, err := store.ClaimNextOpenMausBotMessage(ctx, lease, 90*time.Second)
		if err != nil || !found || claim.ReconcileOnly || claim.Delivery.SendID != secondSendID {
			t.Fatalf("claim queue head found=%v claim=%+v err=%v", found, claim, err)
		}
		return claim
	}
	firstClaim := claimQueued(strings.Repeat("a", 64))
	if _, err := capabilities.Issue(ctx, principal.UserID, botID, botID, conversationID, threadID, secondSendID); err == nil {
		t.Fatal("ordinary direct Issue accepted a queue delivery")
	}
	firstToken, err := capabilities.IssueForDispatch(ctx, firstClaim, botID, threadID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := capabilities.Verify(ctx, firstToken); err == nil {
		t.Fatal("claimed but not begun message used its capability")
	}
	if released, err := store.ReleaseOpenMausBotMessageDispatch(ctx, firstClaim, time.Now().Add(-time.Second)); err != nil || !released {
		t.Fatalf("release pre-Begin claim released=%v err=%v", released, err)
	}
	secondClaim := claimQueued(strings.Repeat("b", 64))
	secondToken, err := capabilities.IssueForDispatch(ctx, secondClaim, botID, threadID)
	if err != nil {
		t.Fatalf("recover capability after process loss before Begin: %v", err)
	}
	if _, err := capabilities.Verify(ctx, firstToken); err == nil {
		t.Fatal("pre-Begin recovery left prior capability valid")
	}
	if _, err := capabilities.Verify(ctx, secondToken); err == nil {
		t.Fatal("recovered capability became usable before Begin")
	}
	if begun, err := store.BeginOpenMausBotMessageDispatch(ctx, secondClaim); err != nil || !begun {
		t.Fatalf("begin queued dispatch begun=%v err=%v", begun, err)
	}
	if _, err := capabilities.Verify(ctx, secondToken); err != nil {
		t.Fatalf("begun message capability did not verify: %v", err)
	}
	queued, err := capabilities.ConfirmBusy(ctx, secondToken, secondClaim.Delivery, secondClaim.LeaseToken, time.Now().Add(-time.Second))
	if err != nil || queued.State != app.OpenMausBotMessageQueued || queued.DispatchState != app.OpenMausBotMessageDispatchPending {
		t.Fatalf("atomic busy transition = %+v err=%v", queued, err)
	}
	// A lost commit acknowledgement can safely retry the same busy decision.
	repeatedBusy, err := capabilities.ConfirmBusy(ctx, secondToken, secondClaim.Delivery, secondClaim.LeaseToken, time.Now().Add(-time.Second))
	if err != nil || repeatedBusy.State != app.OpenMausBotMessageQueued || repeatedBusy.SendID != secondSendID {
		t.Fatalf("repeat busy decision = %+v err=%v", repeatedBusy, err)
	}
	if _, err := capabilities.Verify(ctx, secondToken); err == nil {
		t.Fatal("busy confirmation left prior capability active")
	}
	var turns, issued, busyConfirmed int
	if err := store.pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE dispatch_capability_issued),
count(*) FILTER (WHERE dispatch_busy_confirmed_at IS NOT NULL)
FROM openmausbot_model_turns t
JOIN openmausbot_message_deliveries d ON d.owner_id=t.owner_id AND d.bot_id=t.bot_id AND d.conversation_id=t.conversation_id AND d.send_id=t.send_id
WHERE d.owner_id=$1 AND d.send_id=$2`, principal.UserID, secondSendID).Scan(&turns, &issued, &busyConfirmed); err != nil {
		t.Fatal(err)
	}
	if turns != 1 || issued != 0 || busyConfirmed != 1 {
		t.Fatalf("busy commit turn/issued/confirmed = %d/%d/%d", turns, issued, busyConfirmed)
	}
	thirdClaim := claimQueued(strings.Repeat("c", 64))
	const contenders = 12
	start := make(chan struct{})
	tokens := make(chan string, contenders)
	var wait sync.WaitGroup
	for range contenders {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			if token, err := capabilities.IssueForDispatch(ctx, thirdClaim, botID, threadID); err == nil {
				tokens <- token
			}
		}()
	}
	close(start)
	wait.Wait()
	close(tokens)
	var rotatedTokens []string
	for token := range tokens {
		rotatedTokens = append(rotatedTokens, token)
	}
	if len(rotatedTokens) != 1 {
		t.Fatalf("concurrent capability issue winners = %d, want 1", len(rotatedTokens))
	}
	thirdToken := rotatedTokens[0]
	if _, err := capabilities.Verify(ctx, thirdToken); err == nil {
		t.Fatal("third capability became usable before Begin")
	}
	if begun, err := store.BeginOpenMausBotMessageDispatch(ctx, thirdClaim); err != nil || !begun {
		t.Fatalf("begin third dispatch begun=%v err=%v", begun, err)
	}
	if _, err := capabilities.Verify(ctx, thirdToken); err != nil {
		t.Fatalf("rotated capability did not verify after Begin: %v", err)
	}
	if err := capabilities.RevokeSend(ctx, principal.UserID, botID, conversationID, secondSendID); err != nil {
		t.Fatal(err)
	}
	if _, err := capabilities.ConfirmBusy(ctx, thirdToken, thirdClaim.Delivery, thirdClaim.LeaseToken, time.Now()); err == nil {
		t.Fatal("stop-requested delivery accepted a busy retry")
	}
	if _, err := store.SetOpenMausBotMessageState(ctx, principal.UserID, botID, conversationID,
		"capability-message-002", app.OpenMausBotMessageQueued, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE openmausbot_message_deliveries SET next_dispatch_at=clock_timestamp()
WHERE owner_id=$1 AND send_id=$2`, principal.UserID, secondSendID); err != nil {
		t.Fatal(err)
	}
	stoppedClaim := claimQueued(strings.Repeat("f", 64))
	if _, err := capabilities.IssueForDispatch(ctx, stoppedClaim, botID, threadID); domain.CodeOf(err) != domain.CodeForbidden {
		t.Fatalf("stopped message capability issue error = %v", err)
	}
	// Keep the first delivery identity in this test to ensure the queue stayed
	// isolated after promotion of the second row.
	if firstSendID == secondSendID {
		t.Fatal("synthetic queue messages unexpectedly shared a SendID")
	}
}

func TestPostgresOpenMausBotDispatchCapabilityRejectsBoundOrUsedTurn(t *testing.T) {
	for _, test := range []struct {
		name string
		use  bool
	}{
		{name: "bound"},
		{name: "model ledger", use: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			store, principal, reservation := modelUsageFixture(t)
			botID, conversationID, threadID, firstSendID := createSyntheticOpenMausBotTurn(t, store, principal.UserID)
			const clientMessageID = "capability-message-002"
			const key = "capability-key-0002"
			const content = "unsafe turn rotation"
			sendID := openMausBotMessageSendID(principal.UserID, botID, conversationID, clientMessageID)
			if _, _, err := store.ReserveOpenMausBotMessage(ctx, principal.UserID, botID, conversationID, clientMessageID, key,
				sendID, content, openMausBotMessageRequestHash(clientMessageID, key, content)); err != nil {
				t.Fatal(err)
			}
			if _, err := store.SetOpenMausBotMessageState(ctx, principal.UserID, botID, conversationID,
				"capability-message-001", app.OpenMausBotMessageAccepted, "runtime_message_001", ""); err != nil {
				t.Fatal(err)
			}
			if _, err := store.pool.Exec(ctx, `UPDATE openmausbot_message_deliveries SET next_dispatch_at=clock_timestamp()
WHERE owner_id=$1 AND send_id=$2`, principal.UserID, sendID); err != nil {
				t.Fatal(err)
			}
			claim, found, err := store.ClaimNextOpenMausBotMessage(ctx, strings.Repeat("d", 64), 90*time.Second)
			if err != nil || !found || claim.Delivery.SendID != sendID {
				t.Fatalf("claim unsafe candidate found=%v err=%v", found, err)
			}
			capabilities, err := app.NewOpenMausBotModelCapabilityService(store)
			if err != nil {
				t.Fatal(err)
			}
			token, err := capabilities.IssueForDispatch(ctx, claim, botID, threadID)
			if err != nil {
				t.Fatal(err)
			}
			if begun, err := store.BeginOpenMausBotMessageDispatch(ctx, claim); err != nil || !begun {
				t.Fatalf("begin unsafe candidate begun=%v err=%v", begun, err)
			}
			capability, err := capabilities.Bind(ctx, token, "runtime_message_002", "execution_002")
			if err != nil {
				t.Fatal(err)
			}
			if test.use {
				reservation.Source = app.ModelCallOpenMausBot
				reservation.Principal = identity.Principal{}
				reservation.OpenMausBot = &capability
				reservation.CallID = "queue-rotation-ledger-001"
				if err := store.ReserveModelCall(ctx, reservation); err != nil {
					t.Fatal(err)
				}
				if _, err := store.pool.Exec(ctx, `UPDATE openmausbot_model_turns SET runtime_message_id=NULL,runtime_execution_id=NULL
WHERE owner_id=$1 AND send_id=$2`, principal.UserID, sendID); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := store.SetOpenMausBotMessageState(ctx, principal.UserID, botID, conversationID, clientMessageID,
				app.OpenMausBotMessageQueued, "", ""); err != nil {
				t.Fatal(err)
			}
			if _, err := store.pool.Exec(ctx, `UPDATE openmausbot_message_deliveries SET next_dispatch_at=clock_timestamp()
WHERE owner_id=$1 AND send_id=$2`, principal.UserID, sendID); err != nil {
				t.Fatal(err)
			}
			unsafeClaim, found, err := store.ClaimNextOpenMausBotMessage(ctx, strings.Repeat("e", 64), 90*time.Second)
			if err != nil || !found || unsafeClaim.Delivery.SendID != sendID {
				t.Fatalf("claim unsafe rotation candidate found=%v err=%v", found, err)
			}
			if _, err := capabilities.IssueForDispatch(ctx, unsafeClaim, botID, threadID); err == nil {
				t.Fatal("bound or ledger-backed capability was rotated")
			}
			if firstSendID == sendID {
				t.Fatal("synthetic queue messages unexpectedly shared a SendID")
			}
		})
	}
}

func TestPostgresOpenMausBotTurnIssueRacesStop(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	store, principal, _ := modelUsageFixture(t)
	botID, conversationID, threadID, sendID := createSyntheticOpenMausBotTurn(t, store, principal.UserID)
	service, err := app.NewOpenMausBotModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	issued := make(chan string, 1)
	stopped := make(chan error, 1)
	go func() {
		<-start
		token, _ := service.Issue(ctx, principal.UserID, botID, botID, conversationID, threadID, sendID)
		issued <- token
	}()
	go func() {
		<-start
		stopped <- service.RevokeSend(ctx, principal.UserID, botID, conversationID, sendID)
	}()
	close(start)
	token, stopErr := <-issued, <-stopped
	if stopErr != nil {
		t.Fatalf("concurrent stop: %v", stopErr)
	}
	if token != "" {
		if _, err := service.Verify(ctx, token); err == nil {
			t.Fatal("concurrent stop left a live model capability")
		}
	}
	if _, err := service.Issue(ctx, principal.UserID, botID, botID, conversationID, threadID, sendID); err == nil {
		t.Fatal("stop allowed a later model capability")
	}
}

type concurrentOpenMausBotSendRuntime struct {
	*openMausBotServiceRuntimeFixture
	started chan string
	release chan struct{}
	calls   atomic.Int32
}

// Simulate an acknowledgement being lost after the database committed Issue.
type ambiguousOpenMausBotIssueStore struct{ *Store }

func (s ambiguousOpenMausBotIssueStore) CreateOpenMausBotModelCapability(ctx context.Context, value app.OpenMausBotModelCapability, digest []byte) (app.OpenMausBotModelCapability, error) {
	if _, err := s.Store.CreateOpenMausBotModelCapability(ctx, value, digest); err != nil {
		return app.OpenMausBotModelCapability{}, err
	}
	return app.OpenMausBotModelCapability{}, errors.New("synthetic lost commit acknowledgement")
}

func TestPostgresOpenMausBotAmbiguousIssueNeverDispatches(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	store, principal, _ := modelUsageFixture(t)
	capabilities, err := app.NewOpenMausBotModelCapabilityService(ambiguousOpenMausBotIssueStore{Store: store})
	if err != nil {
		t.Fatal(err)
	}
	runtime := &concurrentOpenMausBotSendRuntime{openMausBotServiceRuntimeFixture: newOpenMausBotServiceRuntimeFixture(), started: make(chan string, 1), release: make(chan struct{})}
	service, err := app.NewOpenMausBotServiceWithModelCapabilities(store, runtime, capabilities)
	if err != nil {
		t.Fatal(err)
	}
	bot, _, err := service.Create(ctx, principal, app.CreateOpenMausBotCommand{Name: "Synthetic Bot", IdempotencyKey: "ambiguous-bot-create-1"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(ctx, principal, app.CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Synthetic conversation", IdempotencyKey: "ambiguous-conversation-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	command := app.SendOpenMausBotMessageCommand{BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: "ambiguous_message_1",
		IdempotencyKey: "ambiguous-message-key-1", Text: "synthetic request"}
	delivery, _, err := service.SendConversationMessage(ctx, principal, command)
	if err == nil || delivery.State != app.OpenMausBotMessageRejected || runtime.calls.Load() != 0 {
		t.Fatalf("ambiguous issue dispatched or not rejected: %+v calls=%d err=%v", delivery, runtime.calls.Load(), err)
	}
	var state string
	var revoked bool
	if err := store.pool.QueryRow(ctx, `SELECT d.state,t.revoked_at IS NOT NULL FROM openmausbot_message_deliveries d
JOIN openmausbot_model_turns t ON t.owner_id=d.owner_id AND t.send_id=d.send_id
WHERE d.owner_id=$1 AND d.send_id=$2`, principal.UserID, delivery.SendID).Scan(&state, &revoked); err != nil || state != "rejected" || !revoked {
		t.Fatalf("committed capability remained active: state=%s revoked=%v err=%v", state, revoked, err)
	}
	_, replayed, err := service.SendConversationMessage(ctx, principal, command)
	if !replayed || domain.CodeOf(err) != domain.CodeConflict || runtime.calls.Load() != 0 {
		t.Fatalf("ambiguous issue replay dispatched: replay=%v calls=%d err=%v", replayed, runtime.calls.Load(), err)
	}
}

func TestPostgresOpenMausBotStaleSendingProjectsUnknownWithoutResend(t *testing.T) {
	ctx := context.Background()
	store, principal, _ := modelUsageFixture(t)
	capabilities, err := app.NewOpenMausBotModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	runtime := &concurrentOpenMausBotSendRuntime{openMausBotServiceRuntimeFixture: newOpenMausBotServiceRuntimeFixture(), started: make(chan string, 1), release: make(chan struct{})}
	service, err := app.NewOpenMausBotServiceWithModelCapabilities(store, runtime, capabilities)
	if err != nil {
		t.Fatal(err)
	}
	bot, _, err := service.Create(ctx, principal, app.CreateOpenMausBotCommand{Name: "Synthetic Bot", IdempotencyKey: "stale-bot-create-1"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(ctx, principal, app.CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Synthetic conversation", IdempotencyKey: "stale-conversation-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	command := app.SendOpenMausBotMessageCommand{BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: "stale_message_1",
		IdempotencyKey: "stale-message-key-1", Text: "synthetic request"}
	sendID := openMausBotMessageSendID(principal.UserID, bot.ID, conversation.ID, command.ClientMessageID)
	hash := openMausBotMessageRequestHash(command.ClientMessageID, command.IdempotencyKey, command.Text)
	if _, _, err := store.ReserveOpenMausBotMessage(ctx, principal.UserID, bot.ID, conversation.ID, command.ClientMessageID,
		command.IdempotencyKey, sendID, command.Text, hash); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE openmausbot_message_deliveries SET updated_at=clock_timestamp()-interval '3 minutes'
WHERE owner_id=$1 AND send_id=$2`, principal.UserID, sendID); err != nil {
		t.Fatal(err)
	}
	page, err := service.ListConversationMessages(ctx, principal, bot.ID, conversation.ID, "", 100)
	if err != nil || len(page.Deliveries) != 1 || page.Deliveries[0].State != app.OpenMausBotMessageUnknown {
		t.Fatalf("stale delivery listing = %+v, err=%v", page.Deliveries, err)
	}
	delivery, replayed, err := service.SendConversationMessage(ctx, principal, command)
	if err != nil || !replayed || delivery.State != app.OpenMausBotMessageUnknown || runtime.calls.Load() != 0 {
		t.Fatalf("stale replay = %+v replayed=%v calls=%d err=%v", delivery, replayed, runtime.calls.Load(), err)
	}
	var storedState string
	if err := store.pool.QueryRow(ctx, `SELECT state FROM openmausbot_message_deliveries WHERE owner_id=$1 AND send_id=$2`, principal.UserID, sendID).Scan(&storedState); err != nil || storedState != "unknown" {
		t.Fatalf("stale replay did not durably schedule reconciliation: state=%q err=%v", storedState, err)
	}
}

func (r *concurrentOpenMausBotSendRuntime) SendOpenMausBotMessageWithModelCapability(ctx context.Context, _, _, _, _, _, capability string) (app.OpenMausBotRuntimeSendReceipt, error) {
	r.calls.Add(1)
	r.started <- capability
	select {
	case <-r.release:
		return app.OpenMausBotRuntimeSendReceipt{RuntimeMessageID: "message_12345678"}, nil
	case <-ctx.Done():
		return app.OpenMausBotRuntimeSendReceipt{}, ctx.Err()
	}
}

func (*concurrentOpenMausBotSendRuntime) SendOpenMausBotMessage(context.Context, string, string, string, string, string) (app.OpenMausBotRuntimeSendReceipt, error) {
	return app.OpenMausBotRuntimeSendReceipt{}, errors.New("unscoped send must not run")
}

func (*concurrentOpenMausBotSendRuntime) ListOpenMausBotMessages(context.Context, string, string, string, string, int) (app.OpenMausBotRuntimeMessagePage, error) {
	return app.OpenMausBotRuntimeMessagePage{}, nil
}

func (*concurrentOpenMausBotSendRuntime) StreamOpenMausBotEvents(context.Context, string, string, string, string, func(app.OpenMausBotRuntimeEvent) error) error {
	return nil
}

func TestPostgresOpenMausBotConcurrentMessageSendHasOneDispatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	store, principal, _ := modelUsageFixture(t)
	capabilities, err := app.NewOpenMausBotModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	runtime := &concurrentOpenMausBotSendRuntime{openMausBotServiceRuntimeFixture: newOpenMausBotServiceRuntimeFixture(), started: make(chan string, 1), release: make(chan struct{})}
	service, err := app.NewOpenMausBotServiceWithModelCapabilities(store, runtime, capabilities)
	if err != nil {
		t.Fatal(err)
	}
	bot, _, err := service.Create(ctx, principal, app.CreateOpenMausBotCommand{Name: "Synthetic Bot", IdempotencyKey: "concurrent-bot-001"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(ctx, principal, app.CreateOpenMausBotConversationCommand{BotID: bot.ID, Title: "Synthetic", IdempotencyKey: "concurrent-thread-001"})
	if err != nil {
		t.Fatal(err)
	}
	command := app.SendOpenMausBotMessageCommand{BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: "client-message-001", IdempotencyKey: "send-idempotency-001", Text: "synthetic request"}
	firstResult := make(chan error, 1)
	go func() {
		_, _, err := service.SendConversationMessage(ctx, principal, command)
		firstResult <- err
	}()
	var token string
	select {
	case token = <-runtime.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := capabilities.Verify(ctx, token); err != nil {
		t.Fatalf("first model authorization unavailable before receipt: %v", err)
	}
	const retries = 10
	var wait sync.WaitGroup
	errorsFound := make(chan string, retries)
	for range retries {
		wait.Add(1)
		go func() {
			defer wait.Done()
			delivery, replayed, err := service.SendConversationMessage(ctx, principal, command)
			if err != nil || !replayed || delivery.State != app.OpenMausBotMessageSending {
				errorsFound <- fmt.Sprintf("delivery=%+v replayed=%t err=%v", delivery, replayed, err)
			}
		}()
	}
	wait.Wait()
	close(errorsFound)
	for err := range errorsFound {
		t.Error(err)
	}
	close(runtime.release)
	if err := <-firstResult; err != nil || runtime.calls.Load() != 1 {
		t.Fatalf("first send error=%v, upstream calls=%d", err, runtime.calls.Load())
	}
}
