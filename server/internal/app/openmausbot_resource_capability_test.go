package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"
	"time"

	"morde/server/internal/domain"
)

type resourceCapabilityStoreStub struct {
	value       OpenMausBotResourceCapability
	digest      []byte
	modelDigest []byte
	revoked     bool
}

func (s *resourceCapabilityStoreStub) CreateOpenMausBotResourceCapabilityForSend(_ context.Context, v OpenMausBotResourceCapability, digest, modelDigest []byte) (OpenMausBotResourceCapability, error) {
	s.value, s.digest, s.modelDigest = v, append([]byte(nil), digest...), append([]byte(nil), modelDigest...)
	s.value.ID, s.value.ModelTurnID = "turn-cap-id", "model-turn-id"
	s.value.RuntimeMessageID, s.value.RuntimeExecutionID = "message-123", "execution-123"
	s.value.ExpiresAt = time.Now().Add(time.Minute)
	return s.value, nil
}

func (s *resourceCapabilityStoreStub) CreateOpenMausBotResourceCapabilityForDispatch(context.Context, OpenMausBotResourceCapability, []byte, []byte, OpenMausBotMessageDispatchClaim) (OpenMausBotResourceCapability, error) {
	return OpenMausBotResourceCapability{}, errors.New("unexpected dispatch issuance")
}

func (s *resourceCapabilityStoreStub) GetOpenMausBotResourceCapability(_ context.Context, digest []byte) (OpenMausBotResourceCapability, error) {
	if s.revoked || len(s.digest) != 32 || !equalResourceCapabilityDigest(s.digest, digest) {
		return OpenMausBotResourceCapability{}, domain.NewError(domain.CodeUnauthenticated, "missing")
	}
	return s.value, nil
}

func (s *resourceCapabilityStoreStub) RevokeOpenMausBotResourceCapabilityForSend(context.Context, string, string, string, string) error {
	s.revoked = true
	return nil
}

func equalResourceCapabilityDigest(left, right []byte) bool {
	return len(left) == 32 && len(right) == 32 && string(left) == string(right)
}

func TestOpenMausBotResourceCapabilityUsesIndependentOpaqueDigestAndExecutionBinding(t *testing.T) {
	store := &resourceCapabilityStoreStub{}
	service, err := NewOpenMausBotResourceCapabilityService(store)
	if err != nil {
		t.Fatal(err)
	}
	modelToken := OpenMausBotModelCapabilityPrefix + strings.Repeat("a", 43)
	delivery := OpenMausBotMessageDelivery{OwnerID: "u1234567", BotID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ConversationID: "c1234567",
		ClientMessageID: "client-message-123", SendID: openMausBotMessageSendID("u1234567", "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "c1234567", "client-message-123"), State: OpenMausBotMessageSending,
		DispatchState: OpenMausBotMessageDispatchDirect}
	token, err := service.IssueForSend(context.Background(), delivery, modelToken, "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "thread-123")
	if err != nil {
		t.Fatal(err)
	}
	if token == modelToken || !strings.HasPrefix(token, OpenMausBotResourceCapabilityPrefix) {
		t.Fatalf("resource token = %q", token)
	}
	wantModelDigest := sha256.Sum256([]byte(modelToken))
	if string(store.modelDigest) != string(wantModelDigest[:]) {
		t.Fatal("model capability digest was not bound")
	}
	wantResourceDigest := sha256.Sum256([]byte(token))
	if string(store.digest) != string(wantResourceDigest[:]) {
		t.Fatal("resource token was not reduced to its digest")
	}
	capability, err := service.Verify(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	if capability.OwnerID != delivery.OwnerID || capability.SendID != delivery.SendID || capability.ModelTurnID != "model-turn-id" || capability.RuntimeExecutionID == "" {
		t.Fatalf("unexpected capability binding: %+v", capability)
	}
	store.value.RuntimeExecutionID = ""
	if _, err := service.Verify(context.Background(), token); err == nil {
		t.Fatal("unbound model execution was accepted")
	}
}

func TestOpenMausBotResourceCapabilityRejectsInvalidScopeAndRevocation(t *testing.T) {
	store := &resourceCapabilityStoreStub{}
	service, _ := NewOpenMausBotResourceCapabilityService(store)
	delivery := OpenMausBotMessageDelivery{OwnerID: "u1234567", BotID: "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ConversationID: "c1234567",
		ClientMessageID: "client-message-123", SendID: openMausBotMessageSendID("u1234567", "bot_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "c1234567", "client-message-123"), State: OpenMausBotMessageSending,
		DispatchState: OpenMausBotMessageDispatchDirect}
	if _, err := service.IssueForSend(context.Background(), delivery, "bad", "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "thread-123"); err == nil {
		t.Fatal("invalid model capability accepted")
	}
	delivery.State = OpenMausBotMessageQueued
	if _, err := service.IssueForSend(context.Background(), delivery, OpenMausBotModelCapabilityPrefix+strings.Repeat("a", 43), "bot_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "thread-123"); err == nil {
		t.Fatal("queued delivery accepted as immediate send")
	}
}
