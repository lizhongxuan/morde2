package postgres

import (
	"context"
	"crypto/sha256"
	"errors"
	"sync"
	"testing"
	"time"

	"morde/server/internal/app"
	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
)

// syntheticBotSettlementProvider models the classified result produced by the
// real provider adapter. It never contacts a network or uses real credentials.
type syntheticBotSettlementProvider struct {
	mu       sync.Mutex
	calls    int
	firstErr error
	firstUse app.ModelUsage
	started  chan struct{}
	release  chan struct{}
}

func TestPostgresOpenMausBotRejectedSettlementStateMachine(t *testing.T) {
	store, principal, base := modelUsageFixture(t)
	ctx := context.Background()
	botID, conversationID, threadID, sendID := createSyntheticOpenMausBotTurn(t, store, principal.UserID)
	capabilities, err := app.NewOpenMausBotModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	token, err := capabilities.Issue(ctx, principal.UserID, botID, botID, conversationID, threadID, sendID)
	if err != nil {
		t.Fatal(err)
	}
	capability, err := capabilities.Bind(ctx, token, "message_12345678", "execution_12345678")
	if err != nil {
		t.Fatal(err)
	}
	reserve := func(callID string) {
		t.Helper()
		reservation := base
		reservation.Source, reservation.Principal, reservation.OpenMausBot = app.ModelCallOpenMausBot, identity.Principal{}, &capability
		reservation.CallID = callID
		digest := sha256.Sum256([]byte(callID))
		reservation.RequestDigest = digest[:]
		if err := store.ReserveModelCall(ctx, reservation); err != nil {
			t.Fatal(err)
		}
	}
	settlement := func(callID string) app.ModelCallSettlement {
		return app.ModelCallSettlement{Source: app.ModelCallOpenMausBot, OwnerID: principal.UserID, CallID: callID}
	}
	readState := func(callID string) string {
		t.Helper()
		var state string
		if err := store.pool.QueryRow(ctx, `SELECT state FROM model_call_ledger WHERE owner_id=$1 AND source='openmausbot' AND call_id=$2`, principal.UserID, callID).Scan(&state); err != nil {
			t.Fatal(err)
		}
		return state
	}

	const lateID = "synthetic-late-rejection"
	reserve(lateID)
	unknown := settlement(lateID)
	unknown.Unknown = true
	if err := store.SettleModelCall(ctx, unknown); err != nil {
		t.Fatal(err)
	}
	invalid := settlement(lateID)
	invalid.ProviderRejected, invalid.Usage = true, app.ModelUsage{Known: true, InputTokens: 1}
	if err := store.SettleModelCall(ctx, invalid); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("nonzero usage rejection = %v", err)
	}
	invalid.Usage = app.ModelUsage{}
	if err := store.SettleModelCall(ctx, invalid); domain.CodeOf(err) != domain.CodeInvalidArgument {
		t.Fatalf("unproven usage rejection = %v", err)
	}
	if state := readState(lateID); state != "unknown" {
		t.Fatalf("invalid rejection changed unknown to %q", state)
	}
	rejected := settlement(lateID)
	rejected.ProviderRejected, rejected.Usage = true, app.ModelUsage{Known: true}
	if err := store.SettleModelCall(ctx, rejected); err != nil {
		t.Fatalf("late confirmed rejection = %v", err)
	}
	if err := store.SettleModelCall(ctx, rejected); err != nil {
		t.Fatalf("same rejection replay = %v", err)
	}
	if state := readState(lateID); state != "rejected" {
		t.Fatalf("late confirmed rejection state = %q", state)
	}
	success := settlement(lateID)
	success.Usage = app.ModelUsage{Known: true}
	if err := store.SettleModelCall(ctx, success); domain.CodeOf(err) != domain.CodeIdempotencyConflict {
		t.Fatalf("success after rejection = %v", err)
	}
	if err := store.SettleModelCall(ctx, unknown); domain.CodeOf(err) != domain.CodeIdempotencyConflict {
		t.Fatalf("unknown after rejection = %v", err)
	}

	const successID = "synthetic-zero-success"
	reserve(successID)
	success = settlement(successID)
	success.Usage = app.ModelUsage{Known: true}
	if err := store.SettleModelCall(ctx, success); err != nil {
		t.Fatal(err)
	}
	if err := store.SettleModelCall(ctx, success); err != nil {
		t.Fatalf("same success replay = %v", err)
	}
	rejected = settlement(successID)
	rejected.ProviderRejected, rejected.Usage = true, app.ModelUsage{Known: true}
	if err := store.SettleModelCall(ctx, rejected); domain.CodeOf(err) != domain.CodeIdempotencyConflict {
		t.Fatalf("rejection after zero-usage success = %v", err)
	}
	if state := readState(successID); state != "settled" {
		t.Fatalf("success state changed to %q", state)
	}

	for _, source := range []app.ModelCallSource{app.ModelCallClient, app.ModelCallTask} {
		invalid := app.ModelCallSettlement{Source: source, OwnerID: principal.UserID, CallID: "synthetic-invalid-source", ProviderRejected: true, Usage: app.ModelUsage{Known: true}}
		if err := store.SettleModelCall(ctx, invalid); domain.CodeOf(err) != domain.CodeInvalidArgument {
			t.Fatalf("%s rejection accepted: %v", source, err)
		}
	}

	const raceID = "synthetic-rejection-race"
	reserve(raceID)
	unknown = settlement(raceID)
	unknown.Unknown = true
	rejected = settlement(raceID)
	rejected.ProviderRejected, rejected.Usage = true, app.ModelUsage{Known: true}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, value := range []app.ModelCallSettlement{unknown, rejected} {
		go func(value app.ModelCallSettlement) { <-start; results <- store.SettleModelCall(ctx, value) }(value)
	}
	close(start)
	for range 2 {
		if err := <-results; err != nil && domain.CodeOf(err) != domain.CodeIdempotencyConflict {
			t.Fatalf("concurrent settlement = %v", err)
		}
	}
	if state := readState(raceID); state != "rejected" {
		t.Fatalf("concurrent settlement final state = %q", state)
	}

	const terminalRaceID = "synthetic-terminal-race"
	reserve(terminalRaceID)
	success = settlement(terminalRaceID)
	success.Usage = app.ModelUsage{Known: true}
	rejected = settlement(terminalRaceID)
	rejected.ProviderRejected, rejected.Usage = true, app.ModelUsage{Known: true}
	type terminalResult struct {
		state string
		err   error
	}
	terminalStart := make(chan struct{})
	terminalResults := make(chan terminalResult, 2)
	for state, value := range map[string]app.ModelCallSettlement{"settled": success, "rejected": rejected} {
		go func(state string, value app.ModelCallSettlement) {
			<-terminalStart
			terminalResults <- terminalResult{state, store.SettleModelCall(ctx, value)}
		}(state, value)
	}
	close(terminalStart)
	var winningState string
	conflicts := 0
	for range 2 {
		result := <-terminalResults
		if result.err == nil {
			winningState = result.state
		} else if domain.CodeOf(result.err) == domain.CodeIdempotencyConflict {
			conflicts++
		} else {
			t.Fatalf("terminal settlement race = %v", result.err)
		}
	}
	if winningState == "" || conflicts != 1 || readState(terminalRaceID) != winningState {
		t.Fatalf("terminal race winner=%q conflicts=%d persisted=%q", winningState, conflicts, readState(terminalRaceID))
	}
}

func (p *syntheticBotSettlementProvider) Complete(ctx context.Context, _ app.ModelRequest) (app.ModelResponse, error) {
	p.mu.Lock()
	p.calls++
	first := p.calls == 1
	p.mu.Unlock()
	if first {
		close(p.started)
		select {
		case <-p.release:
			return app.ModelResponse{Usage: p.firstUse}, p.firstErr
		case <-ctx.Done():
			return app.ModelResponse{}, ctx.Err()
		}
	}
	return app.ModelResponse{Text: "synthetic success", StopReason: "stop", Usage: app.ModelUsage{Known: true, InputTokens: 3, OutputTokens: 4}}, nil
}

func (*syntheticBotSettlementProvider) Check(context.Context, app.ModelEndpoint) (app.ModelCapabilities, error) {
	return app.ModelCapabilities{}, errors.New("unexpected model capability check")
}

func (p *syntheticBotSettlementProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func TestPostgresOpenMausBotProviderRejectionSettlement(t *testing.T) {
	tests := []struct {
		name      string
		err       error
		usage     app.ModelUsage
		wantState string
	}{
		{"429 confirmed no usage", &app.ModelClientError{Kind: app.ModelErrorRateLimited, Stage: "provider_status", ConfirmedNoUsage: true}, app.ModelUsage{}, "rejected"},
		{"503 confirmed no usage", &app.ModelClientError{Kind: app.ModelErrorUnavailable, Stage: "provider_status", ConfirmedNoUsage: true}, app.ModelUsage{}, "rejected"},
		{"400 without evidence", &app.ModelClientError{Kind: app.ModelErrorInvalidRequest, Stage: "provider_status"}, app.ModelUsage{}, "unknown"},
		{"429 without evidence", &app.ModelClientError{Kind: app.ModelErrorRateLimited, Stage: "provider_status"}, app.ModelUsage{}, "unknown"},
		{"transport failure", &app.ModelClientError{Kind: app.ModelErrorTransport}, app.ModelUsage{}, "unknown"},
		{"known nonzero usage", &app.ModelClientError{Kind: app.ModelErrorRateLimited, Stage: "provider_status", ConfirmedNoUsage: true}, app.ModelUsage{Known: true, InputTokens: 2}, "unknown"},
		{"nonzero usage without known flag", &app.ModelClientError{Kind: app.ModelErrorRateLimited, Stage: "provider_status", ConfirmedNoUsage: true}, app.ModelUsage{InputTokens: 2}, "unknown"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store, principal, _ := modelUsageFixture(t)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			sealer, err := app.NewSealer(make([]byte, 32))
			if err != nil {
				t.Fatal(err)
			}
			ciphertext, err := sealer.Seal([]byte("synthetic-key"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.pool.Exec(ctx, `UPDATE model_connections SET api_key_cipher=$1 WHERE id='p1234567'`, ciphertext); err != nil {
				t.Fatal(err)
			}
			provider := &syntheticBotSettlementProvider{firstErr: test.err, firstUse: test.usage, started: make(chan struct{}), release: make(chan struct{})}
			models, err := app.NewModelConnectionService(store, sealer, provider, []string{"model.example"})
			if err != nil {
				t.Fatal(err)
			}
			gateway, err := app.NewModelGatewayService(store, models, provider)
			if err != nil {
				t.Fatal(err)
			}
			capabilities, err := app.NewOpenMausBotModelCapabilityService(store)
			if err != nil {
				t.Fatal(err)
			}
			botID, conversationID, threadID, sendID := createSyntheticOpenMausBotTurn(t, store, principal.UserID)
			token, err := capabilities.Issue(ctx, principal.UserID, botID, botID, conversationID, threadID, sendID)
			if err != nil {
				t.Fatal(err)
			}
			capability, err := capabilities.Bind(ctx, token, "message_12345678", "execution_12345678")
			if err != nil {
				t.Fatal(err)
			}
			call := app.ModelCall{Source: app.ModelCallOpenMausBot, OpenMausBot: &capability, ModelID: "p1234567",
				CallID: "synthetic-bot-settlement-first", Request: app.ModelRequest{
					Input: []app.ModelInput{{Type: "message", Role: "user", Text: "synthetic request"}}, MaxOutputTokens: 64,
				}}
			result := make(chan error, 1)
			go func() { _, err := gateway.Complete(ctx, call); result <- err }()
			defer func() {
				select {
				case <-provider.release:
				default:
					close(provider.release)
				}
			}()
			select {
			case <-provider.started:
			case <-ctx.Done():
				t.Fatal("synthetic provider was not called")
			}
			if _, err := gateway.Complete(ctx, call); domain.CodeOf(err) != domain.CodeConflict {
				t.Fatalf("concurrent same-ID call = %v, want conflict", err)
			}
			close(provider.release)
			if err := <-result; err == nil {
				t.Fatal("provider rejection returned a successful response")
			}
			var state string
			var input, output *int64
			if err := store.pool.QueryRow(ctx, `SELECT state,input_tokens,output_tokens FROM model_call_ledger WHERE owner_id=$1 AND source='openmausbot' AND call_id=$2`, principal.UserID, call.CallID).Scan(&state, &input, &output); err != nil {
				t.Fatal(err)
			}
			if state != test.wantState || input != nil || output != nil {
				t.Errorf("provider failure ledger = %q %v/%v, want %s with no response usage", state, input, output, test.wantState)
			}
			if _, err := gateway.Complete(ctx, call); domain.CodeOf(err) != domain.CodeConflict {
				t.Fatalf("same-ID replay = %v, want conflict", err)
			}
			followup := call
			followup.CallID = "synthetic-bot-settlement-followup"
			response, err := gateway.Complete(ctx, followup)
			if test.wantState == "rejected" {
				if err != nil || response.Text != "synthetic success" || provider.callCount() != 2 {
					t.Fatalf("follow-up after confirmed zero usage = %+v, calls=%d, err=%v", response, provider.callCount(), err)
				}
			} else if domain.CodeOf(err) != domain.CodeInvalidState || provider.callCount() != 1 {
				t.Fatalf("unknown usage did not retain account gate: calls=%d err=%v", provider.callCount(), err)
			}
		})
	}
}
