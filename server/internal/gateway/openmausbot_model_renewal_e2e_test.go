package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain/identity"
	"morde/server/internal/store/postgres"
)

func (s *managedModelExecutionVerifier) CheckOpenMausBotRenewal(ctx context.Context, value app.OpenMausBotModelCapability, bridge string) error {
	if manager := s.manager.Load(); manager != nil {
		return manager.CheckOpenMausBotRenewal(ctx, value, bridge)
	}
	return errors.New("runtime unavailable")
}

type renewalProbe struct {
	captured chan renewalRequest
	release  chan struct{}
}

type renewalRequest struct {
	token, key string
	body       []byte
	status     int
}

// Hold a real, settled completion at the transport boundary. The runtime stays
// in the original generation while the test repeats its exact request.
func (p *renewalProbe) holdResponse(w http.ResponseWriter, r *http.Request, router http.Handler) {
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	record := httptest.NewRecorder()
	router.ServeHTTP(record, r)
	select {
	case p.captured <- renewalRequest{strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "),
		r.Header.Get("Idempotency-Key"), body, record.Code}:
	case <-r.Context().Done():
		return
	}
	select {
	case <-p.release:
	case <-r.Context().Done():
		return
	}
	for k, v := range record.Header() {
		w.Header()[k] = v
	}
	w.WriteHeader(record.Code)
	_, _ = w.Write(record.Body.Bytes())
}

func TestManagedOpenMausBotModelRenewalAndReplay(t *testing.T) {
	testManagedOpenMausBotPostgresModelGateway(t, managedBotScenario{renewal: &renewalProbe{
		captured: make(chan renewalRequest, 1), release: make(chan struct{}),
	}})
}

func runModelRenewal(t *testing.T, ctx context.Context, principal identity.Principal, service *app.OpenMausBotService,
	manager *OpenMausBotManager, model *postgresSyntheticModel, bot app.OpenMausBot, conversation app.OpenMausBotConversation,
	probe *renewalProbe, router http.Handler, store *postgres.Store) {
	t.Helper()
	defer close(probe.release)
	d, _, err := service.SendConversationMessage(ctx, principal, app.SendOpenMausBotMessageCommand{
		BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: "renewal_message_1",
		IdempotencyKey: "renewal-message-key-1", Text: "Provide the synthetic answer."})
	if err != nil {
		t.Fatal(err)
	}
	var original renewalRequest
	select {
	case original = <-probe.captured:
	case <-time.After(20 * time.Second):
		t.Fatal("missing active completion")
	}
	if original.status != http.StatusOK || original.key == "" {
		t.Fatalf("initial completion status=%d", original.status)
	}
	state, _, err := manager.stateForUser(principal.UserID)
	if err != nil {
		t.Fatal(err)
	}
	renew := func(token, bridge string, status int) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/model/v1/openmausbot/renew-capability", nil)
		req.RemoteAddr = "127.0.0.1:44001"
		req.Header.Set("X-Morde-Model-Capability", token)
		req.Header.Set(OpenMausBotCapabilityHeader, bridge)
		result := httptest.NewRecorder()
		router.ServeHTTP(result, req)
		if result.Code != status {
			t.Fatalf("renewal got %d want %d", result.Code, status)
		}
		var out struct {
			Capability string `json:"capability"`
		}
		if status == 200 && (result.Header().Get("Cache-Control") != "no-store" ||
			json.Unmarshal(result.Body.Bytes(), &out) != nil || out.Capability == "" || out.Capability == token) {
			t.Fatal("invalid renewal response")
		}
		return out.Capability
	}
	replay := func(token string, body []byte, status int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/model/v1/chat/completions", bytes.NewReader(body))
		req.RemoteAddr = "127.0.0.1:44001"
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", original.key)
		result := httptest.NewRecorder()
		router.ServeHTTP(result, req)
		if result.Code != status || strings.Contains(result.Body.String(), "Synthetic PostgreSQL reply") != (status == 200) {
			t.Fatalf("replay got %d want %d", result.Code, status)
		}
	}
	update := func(query string) {
		t.Helper()
		if result, err := model.pool.Exec(ctx, query, principal.UserID); err != nil || result.RowsAffected() != 1 {
			t.Fatalf("synthetic update failed: %v", err)
		}
	}
	renew(original.token, state.Capability, 401)
	update("UPDATE openmausbot_model_turns SET expires_at=clock_timestamp()+interval '5 minutes' WHERE owner_id=$1")
	renew(original.token, "wrong-bridge", 401)
	update("UPDATE model_account_budgets SET token_limit=1 WHERE owner_id=$1")
	renew(original.token, state.Capability, 401)
	replay(original.token, original.body, 200)
	update("UPDATE model_account_budgets SET token_limit=2000000 WHERE owner_id=$1")
	next := renew(original.token, state.Capability, 200)
	renew(original.token, state.Capability, 401)
	replay(original.token, original.body, 401)
	replay(next, original.body, 200)
	replay(next, bytes.Replace(original.body, []byte("synthetic answer"), []byte("different answer"), 1), 409)
	var count, billed int
	err = model.pool.QueryRow(ctx, `SELECT count(*),sum(input_tokens+output_tokens) FROM model_call_ledger l
JOIN openmausbot_model_turns t ON l.openmausbot_turn_id=t.id
WHERE t.send_id=$1 AND t.renewal_generation=1 AND l.state='settled'
AND l.openmausbot_response_ciphertext IS NOT NULL`, d.SendID).Scan(&count, &billed)
	if err != nil || count != 1 || billed != 7 || len(model.state) != 1 {
		t.Fatalf("unexpected ledger count=%d tokens=%d provider calls=%d error=%v", count, billed, len(model.state), err)
	}
	// Simulate a gateway crash after dispatch but before a response arrived.
	var rootID string
	if err := model.pool.QueryRow(ctx, "SELECT id::text FROM openmausbot_model_turns WHERE owner_id=$1", principal.UserID).Scan(&rootID); err != nil {
		t.Fatal(err)
	}
	original.key = "lost-completion-key"
	digest := sha256.Sum256([]byte(rootID + "\x00" + original.key))
	lostID := "omb_" + hex.EncodeToString(digest[:])
	if _, err := model.pool.Exec(ctx, `INSERT INTO model_call_ledger
(owner_id,source,call_id,request_digest,model_id,provider_model,reserved_tokens,state,created_at,personal_model,openmausbot_turn_id)
SELECT owner_id,source,$2,request_digest,model_id,provider_model,reserved_tokens,'dispatched',clock_timestamp()-interval '3 minutes',
personal_model,openmausbot_turn_id FROM model_call_ledger WHERE owner_id=$1 AND state='settled'`, principal.UserID, lostID); err != nil {
		t.Fatal(err)
	}
	if marked, err := store.MarkStaleModelCallsUnknown(ctx); err != nil || marked != 1 {
		t.Fatalf("stale calls marked=%d err=%v", marked, err)
	}
	replay(next, original.body, 409)
	update("UPDATE openmausbot_model_turns SET expires_at=clock_timestamp()+interval '5 minutes' WHERE owner_id=$1")
	renew(next, state.Capability, 401)
	var held bool
	if err := model.pool.QueryRow(ctx, `SELECT state='unknown' AND reserved_tokens>0 AND openmausbot_response_ciphertext IS NULL
FROM model_call_ledger WHERE owner_id=$1 AND call_id=$2`, principal.UserID, lostID).Scan(&held); err != nil || !held || len(model.state) != 1 {
		t.Fatalf("lost model invocation was not held for reconciliation: %v", err)
	}
	t.Log("crash after dispatch moved to unknown with its original reservation; no retry or renewal")
	// Simulate a turn which started earlier, with a now-expired lease.
	update("UPDATE openmausbot_model_turns SET created_at=clock_timestamp()-interval '31 minutes',expires_at=clock_timestamp()-interval '1 minute' WHERE owner_id=$1")
	renew(next, state.Capability, 401)
	replay(next, original.body, 401)
	t.Log("active root rotated once, settled response replayed after renewal, changed payload and expired/stale credentials rejected; 1 call and 7 tokens")
}
