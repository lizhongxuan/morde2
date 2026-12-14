package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

type openMausBotCapabilityStoreStub struct {
	mu      sync.Mutex
	entries map[string]OpenMausBotModelCapability
	stopped map[string]bool
	busy    map[string]bool
	issued  map[string]bool
	onBusy  func(OpenMausBotMessageDelivery, string, time.Time) error
	expires time.Time
}

func newOpenMausBotCapabilityStoreStub() *openMausBotCapabilityStoreStub {
	return &openMausBotCapabilityStoreStub{entries: make(map[string]OpenMausBotModelCapability), stopped: make(map[string]bool),
		busy: make(map[string]bool), issued: make(map[string]bool)}
}

func (s *openMausBotCapabilityStoreStub) CreateOpenMausBotModelCapability(_ context.Context, value OpenMausBotModelCapability, digest []byte) (OpenMausBotModelCapability, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := value.OwnerID + "/" + value.SendID
	if s.stopped[key] {
		return OpenMausBotModelCapability{}, errors.New("stopped")
	}
	for _, entry := range s.entries {
		if entry.OwnerID == value.OwnerID && entry.SendID == value.SendID {
			return OpenMausBotModelCapability{}, errors.New("already exists")
		}
	}
	value.TurnID = fmt.Sprintf("00000000-0000-4000-8000-%012x", len(s.entries)+1)
	value.ExpiresAt = time.Now().Add(30 * time.Minute)
	if !s.expires.IsZero() {
		value.ExpiresAt = s.expires
	}
	s.entries[string(digest)] = value
	return value, nil
}

func (s *openMausBotCapabilityStoreStub) CreateOpenMausBotModelCapabilityForDispatch(_ context.Context,
	value OpenMausBotModelCapability, digest []byte, claim OpenMausBotMessageDispatchClaim) (OpenMausBotModelCapability, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := value.OwnerID + "/" + value.SendID
	claimKey := key + "/" + claim.LeaseToken
	if s.stopped[key] || claim.ReconcileOnly || claim.Delivery.OwnerID != value.OwnerID || claim.Delivery.BotID != value.BotID ||
		claim.Delivery.ConversationID != value.ConversationID || claim.Delivery.SendID != value.SendID ||
		claim.Delivery.State != OpenMausBotMessageQueued || claim.Delivery.DispatchState != OpenMausBotMessageDispatchClaimed ||
		claim.Delivery.DispatchLeaseToken != claim.LeaseToken || !claim.Delivery.DispatchLeaseExpiresAt.After(time.Now()) || s.issued[claimKey] {
		return OpenMausBotModelCapability{}, errors.New("claim unavailable")
	}
	var existing OpenMausBotModelCapability
	var existingDigest string
	for oldDigest, entry := range s.entries {
		if entry.OwnerID == value.OwnerID && entry.SendID == value.SendID {
			existing, existingDigest = entry, oldDigest
			break
		}
	}
	if existingDigest != "" {
		if existing.RuntimeMessageID != "" || existing.RuntimeExecutionID != "" ||
			(claim.Delivery.DispatchAttempts > 0 && !s.busy[key]) {
			return OpenMausBotModelCapability{}, errors.New("turn cannot be rotated")
		}
		delete(s.entries, existingDigest)
		value.TurnID = existing.TurnID
	} else {
		value.TurnID = fmt.Sprintf("00000000-0000-4000-8000-%012x", len(s.entries)+1)
	}
	value.ExpiresAt = time.Now().Add(30 * time.Minute)
	if !s.expires.IsZero() {
		value.ExpiresAt = s.expires
	}
	s.entries[string(digest)] = value
	s.issued[claimKey] = true
	return value, nil
}

func (s *openMausBotCapabilityStoreStub) ConfirmOpenMausBotModelCapabilityBusy(_ context.Context, digest []byte,
	delivery OpenMausBotMessageDelivery, leaseToken string, nextDispatchAt time.Time) (OpenMausBotMessageDelivery, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := delivery.OwnerID + "/" + delivery.SendID
	entry, found := s.entries[string(digest)]
	if !found || entry.OwnerID != delivery.OwnerID || entry.BotID != delivery.BotID || entry.ConversationID != delivery.ConversationID ||
		entry.SendID != delivery.SendID || entry.RuntimeMessageID != "" || entry.RuntimeExecutionID != "" || s.stopped[key] {
		return OpenMausBotMessageDelivery{}, errors.New("busy authorization unavailable")
	}
	if s.onBusy != nil {
		if err := s.onBusy(delivery, leaseToken, nextDispatchAt); err != nil {
			return OpenMausBotMessageDelivery{}, err
		}
	}
	delete(s.entries, string(digest))
	s.busy[key] = true
	delivery.State, delivery.Queued = OpenMausBotMessageQueued, true
	delivery.DispatchState = OpenMausBotMessageDispatchPending
	delivery.DispatchLeaseToken, delivery.DispatchLeaseExpiresAt = "", time.Time{}
	delivery.NextDispatchAt = nextDispatchAt
	return delivery, nil
}

func (s *openMausBotCapabilityStoreStub) GetOpenMausBotModelCapability(_ context.Context, digest []byte) (OpenMausBotModelCapability, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.entries[string(digest)]
	if !ok || s.stopped[value.OwnerID+"/"+value.SendID] {
		return OpenMausBotModelCapability{}, errors.New("not found")
	}
	return value, nil
}

func (s *openMausBotCapabilityStoreStub) BindOpenMausBotModelExecution(_ context.Context, value OpenMausBotModelCapability, messageID, executionID string) (OpenMausBotModelCapability, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, entry := range s.entries {
		if entry.TurnID != value.TurnID || s.stopped[entry.OwnerID+"/"+entry.SendID] {
			continue
		}
		if entry.RuntimeMessageID != "" && (entry.RuntimeMessageID != messageID || entry.RuntimeExecutionID != executionID) {
			return OpenMausBotModelCapability{}, errors.New("generation changed")
		}
		entry.RuntimeMessageID, entry.RuntimeExecutionID = messageID, executionID
		s.entries[key] = entry
		return entry, nil
	}
	return OpenMausBotModelCapability{}, errors.New("not found")
}

func (s *openMausBotCapabilityStoreStub) RevokeOpenMausBotModelCapability(_ context.Context, digest []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, string(digest))
	return nil
}

func (s *openMausBotCapabilityStoreStub) RevokeOpenMausBotModelSend(_ context.Context, ownerID, _, _, sendID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped[ownerID+"/"+sendID] = true
	return nil
}

func newOpenMausBotCapabilityServiceForTest(t *testing.T) *OpenMausBotModelCapabilityService {
	t.Helper()
	service, err := NewOpenMausBotModelCapabilityService(newOpenMausBotCapabilityStoreStub())
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestOpenMausBotModelCapabilityBindsPersonalTurnAndRevokes(t *testing.T) {
	service := newOpenMausBotCapabilityServiceForTest(t)
	ctx := context.Background()
	token, err := service.Issue(ctx, "u1234567", "bot_0123456789abcdef0123456789abcdef", "bot_0123456789abcdef0123456789abcdef",
		"c1234567", "thread_12345678", "morde_"+strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	if len(token) != len(OpenMausBotModelCapabilityPrefix)+43 {
		t.Fatalf("capability length = %d", len(token))
	}
	capability, err := service.Verify(ctx, token)
	if err != nil || capability.OwnerID != "u1234567" || capability.BotID != "bot_0123456789abcdef0123456789abcdef" ||
		capability.RuntimeBotID != capability.BotID || capability.ConversationID != "c1234567" ||
		capability.RuntimeConversationID != "thread_12345678" || capability.SendID == "" || capability.Scope != "chat.completions" {
		t.Fatalf("capability = %+v err=%v", capability, err)
	}
	other, err := service.Issue(ctx, "u7654321", "bot_0123456789abcdef0123456789abcdef", "bot_0123456789abcdef0123456789abcdef",
		"c1234567", "thread_12345678", "morde_"+strings.Repeat("b", 64))
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RevokeSend(ctx, "u1234567", capability.BotID, capability.ConversationID, capability.SendID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Verify(ctx, token); err == nil {
		t.Fatal("revoked turn capability remained valid")
	}
	if _, err := service.Verify(ctx, other); err != nil {
		t.Fatalf("revoking one send affected another owner: %v", err)
	}
}

func TestOpenMausBotModelCapabilityExpiresAndRejectsWrongScopeInputs(t *testing.T) {
	store := newOpenMausBotCapabilityStoreStub()
	store.expires = time.Now().Add(-time.Second)
	service, err := NewOpenMausBotModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := service.Issue(ctx, "u1234567", "bot_0123456789abcdef0123456789abcdef", "bot_0123456789abcdef0123456789abcdef",
		"c1234567", "thread_12345678", "morde_"+strings.Repeat("a", 64)); err == nil {
		t.Fatal("expired capability was issued")
	}
	if _, err := service.Issue(ctx, "u1234567", "bot_0123456789abcdef0123456789abcdef", "bot_0123456789abcdef0123456789abcdef",
		"c1234567", "thread_12345678", "invalid send id"); err == nil {
		t.Fatal("invalid send identity was accepted")
	}
}

func TestOpenMausBotDispatchCapabilityIsScopedToOneLiveLease(t *testing.T) {
	store := newOpenMausBotCapabilityStoreStub()
	service, err := NewOpenMausBotModelCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	const ownerID = "u1234567"
	const botID = "bot_0123456789abcdef0123456789abcdef"
	const conversationID = "c1234567"
	const clientMessageID = "mcap1234"
	sendID := openMausBotMessageSendID(ownerID, botID, conversationID, clientMessageID)
	claim := OpenMausBotMessageDispatchClaim{LeaseToken: strings.Repeat("a", 64), Delivery: OpenMausBotMessageDelivery{
		OwnerID: ownerID, BotID: botID, ConversationID: conversationID, ClientMessageID: clientMessageID, SendID: sendID,
		State: OpenMausBotMessageQueued, Queued: true, DispatchState: OpenMausBotMessageDispatchClaimed,
		DispatchLeaseToken: strings.Repeat("a", 64), DispatchLeaseExpiresAt: time.Now().Add(time.Minute),
	}}
	const attempts = 12
	start := make(chan struct{})
	var wait sync.WaitGroup
	var mu sync.Mutex
	var issued []string
	for range attempts {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			token, issueErr := service.IssueForDispatch(context.Background(), claim, botID, "thread_12345678")
			if issueErr == nil {
				mu.Lock()
				issued = append(issued, token)
				mu.Unlock()
			}
		}()
	}
	close(start)
	wait.Wait()
	if len(issued) != 1 {
		t.Fatalf("capabilities issued for one lease = %d, want exactly one", len(issued))
	}
	firstToken := issued[0]
	if _, err := service.Verify(context.Background(), firstToken); err != nil {
		t.Fatalf("issued capability did not verify in capability stub: %v", err)
	}

	reclaimed := claim
	reclaimed.LeaseToken = strings.Repeat("b", 64)
	reclaimed.Delivery.DispatchLeaseToken = reclaimed.LeaseToken
	reclaimed.Delivery.DispatchLeaseExpiresAt = time.Now().Add(time.Minute)
	secondToken, err := service.IssueForDispatch(context.Background(), reclaimed, botID, "thread_12345678")
	if err != nil {
		t.Fatalf("reclaiming a pre-Begin capability failed: %v", err)
	}
	if secondToken == firstToken {
		t.Fatal("reclaimed lease reused the previous capability")
	}
	if _, err := service.Verify(context.Background(), firstToken); err == nil {
		t.Fatal("reclaim left the previous capability valid")
	}
	for _, mutate := range []func(*OpenMausBotMessageDispatchClaim){
		func(value *OpenMausBotMessageDispatchClaim) { value.ReconcileOnly = true },
		func(value *OpenMausBotMessageDispatchClaim) { value.LeaseToken = strings.Repeat("c", 64) },
		func(value *OpenMausBotMessageDispatchClaim) { value.Delivery.OwnerID = "u7654321" },
		func(value *OpenMausBotMessageDispatchClaim) {
			value.Delivery.BotID = "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		},
		func(value *OpenMausBotMessageDispatchClaim) { value.Delivery.ConversationID = "c7654321" },
		func(value *OpenMausBotMessageDispatchClaim) {
			value.Delivery.DispatchLeaseExpiresAt = time.Now().Add(-time.Second)
		},
	} {
		invalid := reclaimed
		mutate(&invalid)
		if _, err := service.IssueForDispatch(context.Background(), invalid, botID, "thread_12345678"); err == nil {
			t.Fatal("invalid or read-only claim issued a capability")
		}
	}
}
