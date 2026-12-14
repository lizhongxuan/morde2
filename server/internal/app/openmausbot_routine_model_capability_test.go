package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

type openMausBotRoutineCapabilityStoreStub struct {
	entries map[string]OpenMausBotRoutineModelCapability
	revoked map[string]bool
}

func newOpenMausBotRoutineCapabilityStoreStub() *openMausBotRoutineCapabilityStoreStub {
	return &openMausBotRoutineCapabilityStoreStub{
		entries: make(map[string]OpenMausBotRoutineModelCapability), revoked: make(map[string]bool),
	}
}

func (s *openMausBotRoutineCapabilityStoreStub) CreateOpenMausBotRoutineModelCapability(_ context.Context,
	value OpenMausBotRoutineModelCapability, digest []byte) (OpenMausBotRoutineModelCapability, error) {
	if len(digest) != sha256.Size {
		return OpenMausBotRoutineModelCapability{}, errors.New("invalid digest")
	}
	if _, exists := s.entries[string(digest)]; exists {
		return OpenMausBotRoutineModelCapability{}, errors.New("duplicate capability")
	}
	key := string(digest)
	value.TurnID = fmt.Sprintf("00000000-0000-4000-8000-%012x", len(s.entries)+1)
	value.ExpiresAt = time.Now().Add(30 * time.Minute)
	s.entries[key] = value
	return value, nil
}

func (s *openMausBotRoutineCapabilityStoreStub) GetOpenMausBotRoutineModelCapability(_ context.Context,
	digest []byte) (OpenMausBotRoutineModelCapability, error) {
	value, ok := s.entries[string(digest)]
	if !ok || s.revoked[string(digest)] || !value.ExpiresAt.After(time.Now()) {
		return OpenMausBotRoutineModelCapability{}, errors.New("capability unavailable")
	}
	return value, nil
}

func (s *openMausBotRoutineCapabilityStoreStub) BindOpenMausBotRoutineModelExecution(_ context.Context,
	value OpenMausBotRoutineModelCapability, runtimeExecutionID string) (OpenMausBotRoutineModelCapability, error) {
	for key, stored := range s.entries {
		if stored.TurnID != value.TurnID {
			continue
		}
		if s.revoked[key] || !stored.ExpiresAt.After(time.Now()) ||
			stored.RuntimeExecutionID != "" && stored.RuntimeExecutionID != runtimeExecutionID {
			return OpenMausBotRoutineModelCapability{}, errors.New("capability unavailable")
		}
		stored.RuntimeExecutionID = runtimeExecutionID
		s.entries[key] = stored
		return stored, nil
	}
	return OpenMausBotRoutineModelCapability{}, errors.New("capability unavailable")
}

func (s *openMausBotRoutineCapabilityStoreStub) RevokeOpenMausBotRoutineModelCapability(_ context.Context, digest []byte) error {
	key := string(digest)
	if _, ok := s.entries[key]; !ok {
		return nil
	}
	s.revoked[key] = true
	return nil
}

func TestOpenMausBotRoutineModelCapabilityIsScopedBoundAndRevocable(t *testing.T) {
	store := newOpenMausBotRoutineCapabilityStoreStub()
	service, err := NewOpenMausBotRoutineModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const ownerID = "u1234567"
	const botID = "bot_0123456789abcdef0123456789abcdef"
	const routineID = "routine-main-01"
	const runID = "run-main-01"
	const runtimeThreadID = "thread_12345678"
	token, err := service.Issue(ctx, ownerID, botID, botID, routineID, runID, runtimeThreadID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, OpenMausBotRoutineModelCapabilityPrefix) ||
		len(token) != len(OpenMausBotRoutineModelCapabilityPrefix)+43 {
		t.Fatalf("issued token does not satisfy the routine capability contract (length %d)", len(token))
	}
	value, err := service.Verify(ctx, token)
	if err != nil || value.OwnerID != ownerID || value.BotID != botID || value.RuntimeBotID != botID ||
		value.RoutineID != routineID || value.RoutineRunID != runID || value.RuntimeConversationID != runtimeThreadID ||
		value.RuntimeExecutionID != "" || value.Scope != OpenMausBotRoutineModelCapabilityScope {
		t.Fatalf("verified routine capability = %+v, error = %v", value, err)
	}
	bound, err := service.Bind(ctx, token, "execution_12345678")
	if err != nil || bound.RuntimeExecutionID != "execution_12345678" || bound.TurnID != value.TurnID {
		t.Fatalf("bound routine capability = %+v, error = %v", bound, err)
	}
	if same, err := service.Bind(ctx, token, "execution_12345678"); err != nil || same.TurnID != value.TurnID {
		t.Fatalf("repeat binding to the same execution failed: capability=%+v error=%v", same, err)
	}
	if _, err := service.Bind(ctx, token, "execution_87654321"); err == nil {
		t.Fatal("routine capability was rebound to another runtime execution")
	}
	if err := service.Revoke(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Verify(ctx, token); err == nil {
		t.Fatal("revoked routine capability remained valid")
	}
}

func TestOpenMausBotRoutineModelCapabilityRejectsMalformedScopeAndToken(t *testing.T) {
	service, err := NewOpenMausBotRoutineModelCapabilityService(newOpenMausBotRoutineCapabilityStoreStub())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const ownerID = "u1234567"
	const botID = "bot_0123456789abcdef0123456789abcdef"
	for _, test := range []struct {
		name, routineID, runID, threadID string
	}{
		{name: "empty routine", routineID: "", runID: "run-main-01", threadID: "thread_12345678"},
		{name: "invalid routine", routineID: "routine/main", runID: "run-main-01", threadID: "thread_12345678"},
		{name: "empty run", routineID: "routine-main-01", runID: "", threadID: "thread_12345678"},
		{name: "invalid thread", routineID: "routine-main-01", runID: "run-main-01", threadID: "thread/123"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := service.Issue(ctx, ownerID, botID, botID, test.routineID, test.runID, test.threadID); err == nil {
				t.Fatal("invalid routine model capability scope was accepted")
			}
		})
	}
	if _, err := service.Verify(ctx, OpenMausBotRoutineModelCapabilityPrefix+strings.Repeat("a", 43)); err == nil {
		t.Fatal("unissued routine capability token verified")
	}
	if _, err := service.Bind(ctx, "malformed", "execution_12345678"); err == nil {
		t.Fatal("malformed token was bound")
	}
	token, err := service.Issue(ctx, ownerID, botID, botID, "routine-main-01", "run-main-01", "thread_12345678")
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(token))
	store := service.store.(*openMausBotRoutineCapabilityStoreStub)
	expired := store.entries[string(digest[:])]
	expired.ExpiresAt = time.Now().Add(-time.Second)
	store.entries[string(digest[:])] = expired
	if _, err := service.Verify(ctx, token); err == nil {
		t.Fatal("expired routine capability remained valid")
	}
}

func TestOpenMausBotRoutineModelCallRequiresBoundRoutineCapability(t *testing.T) {
	base := OpenMausBotRoutineModelCapability{
		TurnID: "00000000-0000-4000-8000-000000000001", OwnerID: "u1234567",
		BotID: "bot_0123456789abcdef0123456789abcdef", RuntimeBotID: "bot_0123456789abcdef0123456789abcdef",
		RoutineID: "routine-main-01", RoutineRunID: "run-main-01", RuntimeConversationID: "thread_12345678",
		RuntimeExecutionID: "execution_12345678", Scope: OpenMausBotRoutineModelCapabilityScope, ExpiresAt: time.Now().Add(time.Minute),
	}
	call := ModelCall{Source: ModelCallOpenMausBotRoutine, OpenMausBotRoutineCapability: &base,
		ModelID: "p1234567", CallID: "routine-model-call-001",
		Request: ModelRequest{Input: []ModelInput{{Type: "message", Role: "user", Text: "routine run"}}, MaxOutputTokens: 1}}
	if ownerID, _, _, err := validateModelCall(call); err != nil || ownerID != base.OwnerID {
		t.Fatalf("bound routine model call was rejected or misattributed: owner=%q error=%v", ownerID, err)
	}
	call.OpenMausBotRoutineCapability.RuntimeExecutionID = ""
	if _, _, _, err := validateModelCall(call); err == nil {
		t.Fatal("unbound routine capability was accepted by model gateway")
	}
}
