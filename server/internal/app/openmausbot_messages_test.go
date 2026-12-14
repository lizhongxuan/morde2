package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"morde/server/internal/domain"
)

type openMausBotMessageStoreStub struct {
	*openMausBotStoreStub
	byIdempotency map[string]string
	byMessageID   map[string]string
	deliveries    map[string]openMausBotMessageStoreEntry
	pageSendIDs   [][]string
}

func newOpenMausBotMessageStoreStub() *openMausBotMessageStoreStub {
	return &openMausBotMessageStoreStub{openMausBotStoreStub: newOpenMausBotStoreStub(), byIdempotency: map[string]string{},
		byMessageID: map[string]string{}, deliveries: map[string]openMausBotMessageStoreEntry{}}
}

func (s *openMausBotMessageStoreStub) ReserveOpenMausBotMessage(_ context.Context, ownerID, botID, conversationID, clientMessageID,
	idempotencyKey, sendID, content string, requestHash []byte) (OpenMausBotMessageDelivery, bool, error) {
	scope := ownerID + "/" + botID + "/" + conversationID
	idem := scope + "/key/" + idempotencyKey
	message := scope + "/message/" + clientMessageID
	byKey, keyExists := s.byIdempotency[idem]
	byClientID, messageExists := s.byMessageID[message]
	if keyExists || messageExists {
		if keyExists && messageExists && byKey != byClientID {
			return OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeConflict, "message identity conflicts")
		}
		key := byKey
		if !keyExists {
			key = byClientID
		}
		existing := s.deliveries[key]
		if !bytes.Equal(existing.RequestHashForTest, requestHash) {
			return OpenMausBotMessageDelivery{}, false, domain.NewError(domain.CodeConflict, "message idempotency key was reused")
		}
		return existing.OpenMausBotMessageDelivery, true, nil
	}
	key := scope + "/" + clientMessageID
	blocked := false
	for _, entry := range s.deliveries {
		value := entry.OpenMausBotMessageDelivery
		if value.OwnerID == ownerID && value.BotID == botID && value.ConversationID == conversationID &&
			(value.DispatchState == OpenMausBotMessageDispatchDirect || value.DispatchState == OpenMausBotMessageDispatchPending ||
				value.DispatchState == OpenMausBotMessageDispatchClaimed || value.DispatchState == OpenMausBotMessageDispatchSending ||
				value.DispatchState == OpenMausBotMessageDispatchUnknown || value.DispatchState == OpenMausBotMessageDispatchReconciling) {
			blocked = true
			break
		}
	}
	state, dispatchState, queued := OpenMausBotMessageSending, OpenMausBotMessageDispatchDirect, false
	if blocked {
		state, dispatchState, queued = OpenMausBotMessageQueued, OpenMausBotMessageDispatchPending, true
	}
	delivery := OpenMausBotMessageDelivery{OwnerID: ownerID, BotID: botID, ConversationID: conversationID,
		ClientMessageID: clientMessageID, IdempotencyKey: idempotencyKey, SendID: sendID, Content: content,
		State: state, Queued: queued, DispatchState: dispatchState, CreatedAt: time.Now(), UpdatedAt: time.Now(), NextDispatchAt: time.Now()}
	s.byIdempotency[idem], s.byMessageID[message] = key, key
	s.deliveries[key] = openMausBotMessageStoreEntry{OpenMausBotMessageDelivery: delivery, RequestHashForTest: append([]byte(nil), requestHash...)}
	return delivery, false, nil
}

func (s *openMausBotMessageStoreStub) SetOpenMausBotMessageState(_ context.Context, ownerID, botID, conversationID, clientMessageID string,
	state OpenMausBotMessageState, runtimeMessageID, queueID string) (OpenMausBotMessageDelivery, error) {
	key := ownerID + "/" + botID + "/" + conversationID + "/" + clientMessageID
	entry, found := s.deliveries[key]
	if !found {
		return OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeNotFound, "message not found")
	}
	if entry.State == OpenMausBotMessageAccepted &&
		(state == OpenMausBotMessageQueued || state == OpenMausBotMessageUnknown || state == OpenMausBotMessageRejected) {
		if entry.RuntimeMessageID != "" && runtimeMessageID != "" && entry.RuntimeMessageID != runtimeMessageID {
			return OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeConflict, "runtime message identity conflicts")
		}
		if entry.QueueID != "" && queueID != "" && entry.QueueID != queueID {
			return OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeConflict, "queue identity conflicts")
		}
		return entry.OpenMausBotMessageDelivery, nil
	}
	entry.State, entry.Queued, entry.RuntimeMessageID, entry.QueueID, entry.UpdatedAt = state, state == OpenMausBotMessageQueued, runtimeMessageID, queueID, time.Now()
	entry.DispatchLeaseToken, entry.DispatchLeaseExpiresAt = "", time.Time{}
	entry.DispatchState = OpenMausBotMessageDispatchDone
	entry.NextDispatchAt = time.Now()
	switch state {
	case OpenMausBotMessageSending:
		entry.DispatchState = OpenMausBotMessageDispatchDirect
	case OpenMausBotMessageQueued:
		if queueID == "" {
			entry.DispatchState = OpenMausBotMessageDispatchPending
			entry.NextDispatchAt = time.Now().Add(time.Second)
		}
	case OpenMausBotMessageUnknown:
		entry.DispatchState = OpenMausBotMessageDispatchUnknown
		entry.NextDispatchAt = time.Now().Add(15 * time.Second)
	}
	s.deliveries[key] = entry
	return entry.OpenMausBotMessageDelivery, nil
}

func (s *openMausBotMessageStoreStub) ListOpenMausBotMessageDeliveries(_ context.Context, ownerID, botID, conversationID string) ([]OpenMausBotMessageDelivery, error) {
	values := make([]OpenMausBotMessageDelivery, 0)
	for _, entry := range s.deliveries {
		value := entry.OpenMausBotMessageDelivery
		if value.OwnerID == ownerID && value.BotID == botID && value.ConversationID == conversationID {
			values = append(values, value)
		}
	}
	return values, nil
}

func (s *openMausBotMessageStoreStub) ListOpenMausBotMessageDeliveriesForPage(_ context.Context, ownerID, botID, conversationID string,
	sendIDs []string) ([]OpenMausBotMessageDelivery, error) {
	s.pageSendIDs = append(s.pageSendIDs, append([]string(nil), sendIDs...))
	wanted := make(map[string]struct{}, len(sendIDs))
	for _, sendID := range sendIDs {
		wanted[sendID] = struct{}{}
	}
	values := make([]OpenMausBotMessageDelivery, 0, len(sendIDs))
	for _, entry := range s.deliveries {
		value := entry.OpenMausBotMessageDelivery
		if value.OwnerID == ownerID && value.BotID == botID && value.ConversationID == conversationID {
			active := value.State == OpenMausBotMessageQueued || value.State == OpenMausBotMessageSending || value.State == OpenMausBotMessageUnknown
			if _, found := wanted[value.SendID]; found || active {
				values = append(values, value)
			}
		}
	}
	return values, nil
}

func (s *openMausBotMessageStoreStub) ReconcileOpenMausBotMessageAccepted(_ context.Context, ownerID, botID, conversationID,
	clientMessageID, sendID, runtimeMessageID, transcriptText string) (OpenMausBotMessageDelivery, error) {
	key := ownerID + "/" + botID + "/" + conversationID + "/" + clientMessageID
	entry, found := s.deliveries[key]
	if !found || entry.SendID != sendID {
		return OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeNotFound, "message delivery not found")
	}
	if entry.State == OpenMausBotMessageAccepted && entry.RuntimeMessageID == runtimeMessageID {
		if entry.Content != transcriptText {
			return OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeConflict, "transcript text conflicts with accepted message")
		}
		return entry.OpenMausBotMessageDelivery, nil
	}
	if entry.Content != transcriptText {
		return entry.OpenMausBotMessageDelivery, nil
	}
	allowedState := entry.State == OpenMausBotMessageSending || entry.State == OpenMausBotMessageUnknown ||
		entry.State == OpenMausBotMessageQueued || (entry.State == OpenMausBotMessageAccepted && entry.RuntimeMessageID == "")
	if !allowedState {
		return OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeConflict, "message delivery state conflicts")
	}
	if entry.RuntimeMessageID != "" && entry.RuntimeMessageID != runtimeMessageID {
		return OpenMausBotMessageDelivery{}, domain.NewError(domain.CodeConflict, "runtime message identity conflicts")
	}
	entry.State, entry.Queued, entry.RuntimeMessageID, entry.UpdatedAt = OpenMausBotMessageAccepted, false, runtimeMessageID, time.Now()
	entry.DispatchState, entry.DispatchLeaseToken, entry.DispatchLeaseExpiresAt = OpenMausBotMessageDispatchDone, "", time.Time{}
	s.deliveries[key] = entry
	return entry.OpenMausBotMessageDelivery, nil
}

func (s *openMausBotMessageStoreStub) ClaimNextOpenMausBotMessage(_ context.Context, leaseToken string, leaseDuration time.Duration) (OpenMausBotMessageDispatchClaim, bool, error) {
	entries := make([]openMausBotMessageStoreEntry, 0, len(s.deliveries))
	for _, entry := range s.deliveries {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].CreatedAt.Equal(entries[j].CreatedAt) {
			return entries[i].ClientMessageID < entries[j].ClientMessageID
		}
		return entries[i].CreatedAt.Before(entries[j].CreatedAt)
	})
	now := time.Now()
	for _, candidate := range entries {
		value := candidate.OpenMausBotMessageDelivery
		if value.DispatchLeaseToken != "" && value.DispatchLeaseExpiresAt.After(now) {
			continue
		}
		reconcileOnly := false
		eligible := false
		switch value.DispatchState {
		case OpenMausBotMessageDispatchPending:
			eligible = !value.NextDispatchAt.After(now)
		case OpenMausBotMessageDispatchUnknown:
			eligible, reconcileOnly = !value.NextDispatchAt.After(now), true
		case OpenMausBotMessageDispatchClaimed:
			eligible = !value.DispatchLeaseExpiresAt.After(now)
		case OpenMausBotMessageDispatchSending, OpenMausBotMessageDispatchReconciling:
			eligible, reconcileOnly = !value.DispatchLeaseExpiresAt.After(now), true
		case OpenMausBotMessageDispatchDirect:
			eligible, reconcileOnly = now.Sub(value.UpdatedAt) >= 2*time.Minute, true
		}
		if !eligible {
			continue
		}
		blocked := false
		for _, earlier := range entries {
			if earlier.OwnerID != value.OwnerID || earlier.BotID != value.BotID || earlier.ConversationID != value.ConversationID {
				continue
			}
			if earlier.CreatedAt.Before(value.CreatedAt) && (earlier.DispatchState == OpenMausBotMessageDispatchDirect ||
				earlier.DispatchState == OpenMausBotMessageDispatchPending || earlier.DispatchState == OpenMausBotMessageDispatchClaimed ||
				earlier.DispatchState == OpenMausBotMessageDispatchSending || earlier.DispatchState == OpenMausBotMessageDispatchUnknown ||
				earlier.DispatchState == OpenMausBotMessageDispatchReconciling) {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}
		key := value.OwnerID + "/" + value.BotID + "/" + value.ConversationID + "/" + value.ClientMessageID
		entry := s.deliveries[key]
		entry.DispatchLeaseToken = leaseToken
		entry.DispatchLeaseExpiresAt = now.Add(leaseDuration)
		entry.UpdatedAt = now
		if reconcileOnly {
			entry.State, entry.Queued, entry.DispatchState = OpenMausBotMessageUnknown, false, OpenMausBotMessageDispatchReconciling
		} else {
			entry.State, entry.Queued, entry.DispatchState = OpenMausBotMessageQueued, true, OpenMausBotMessageDispatchClaimed
		}
		s.deliveries[key] = entry
		return OpenMausBotMessageDispatchClaim{Delivery: entry.OpenMausBotMessageDelivery,
			LeaseToken: leaseToken, ReconcileOnly: reconcileOnly}, true, nil
	}
	return OpenMausBotMessageDispatchClaim{}, false, nil
}

func (s *openMausBotMessageStoreStub) BeginOpenMausBotMessageDispatch(_ context.Context, claim OpenMausBotMessageDispatchClaim) (bool, error) {
	key := claim.Delivery.OwnerID + "/" + claim.Delivery.BotID + "/" + claim.Delivery.ConversationID + "/" + claim.Delivery.ClientMessageID
	entry, found := s.deliveries[key]
	if !found || entry.DispatchLeaseToken != claim.LeaseToken || entry.DispatchState != OpenMausBotMessageDispatchClaimed ||
		!entry.DispatchLeaseExpiresAt.After(time.Now()) {
		return false, nil
	}
	entry.State, entry.Queued, entry.DispatchState = OpenMausBotMessageSending, false, OpenMausBotMessageDispatchSending
	entry.DispatchAttempts++
	entry.UpdatedAt = time.Now()
	s.deliveries[key] = entry
	return true, nil
}

func (s *openMausBotMessageStoreStub) CompleteOpenMausBotMessageDispatch(_ context.Context, claim OpenMausBotMessageDispatchClaim,
	disposition OpenMausBotMessageDispatchDisposition, runtimeMessageID, queueID string, nextDispatchAt time.Time) (OpenMausBotMessageDelivery, bool, error) {
	key := claim.Delivery.OwnerID + "/" + claim.Delivery.BotID + "/" + claim.Delivery.ConversationID + "/" + claim.Delivery.ClientMessageID
	entry, found := s.deliveries[key]
	if !found || entry.DispatchLeaseToken != claim.LeaseToken {
		return OpenMausBotMessageDelivery{}, false, nil
	}
	entry.DispatchLeaseToken, entry.DispatchLeaseExpiresAt = "", time.Time{}
	entry.RuntimeMessageID, entry.QueueID, entry.UpdatedAt = runtimeMessageID, queueID, time.Now()
	entry.NextDispatchAt = nextDispatchAt
	switch disposition {
	case OpenMausBotMessageDispositionAccepted:
		entry.State, entry.Queued, entry.DispatchState = OpenMausBotMessageAccepted, false, OpenMausBotMessageDispatchDone
	case OpenMausBotMessageDispositionRuntimeQueued:
		entry.State, entry.Queued, entry.DispatchState = OpenMausBotMessageQueued, true, OpenMausBotMessageDispatchDone
	case OpenMausBotMessageDispositionBusy, OpenMausBotMessageDispositionRetry:
		entry.State, entry.Queued, entry.DispatchState = OpenMausBotMessageQueued, true, OpenMausBotMessageDispatchPending
	case OpenMausBotMessageDispositionUnknown:
		entry.State, entry.Queued, entry.DispatchState = OpenMausBotMessageUnknown, false, OpenMausBotMessageDispatchUnknown
	default:
		entry.State, entry.Queued, entry.DispatchState = OpenMausBotMessageRejected, false, OpenMausBotMessageDispatchDone
	}
	s.deliveries[key] = entry
	return entry.OpenMausBotMessageDelivery, true, nil
}

func (s *openMausBotMessageStoreStub) ReleaseOpenMausBotMessageDispatch(_ context.Context, claim OpenMausBotMessageDispatchClaim, nextDispatchAt time.Time) (bool, error) {
	key := claim.Delivery.OwnerID + "/" + claim.Delivery.BotID + "/" + claim.Delivery.ConversationID + "/" + claim.Delivery.ClientMessageID
	entry, found := s.deliveries[key]
	if !found || entry.DispatchLeaseToken != claim.LeaseToken {
		return false, nil
	}
	entry.DispatchLeaseToken, entry.DispatchLeaseExpiresAt, entry.NextDispatchAt = "", time.Time{}, nextDispatchAt
	entry.UpdatedAt = time.Now()
	if claim.ReconcileOnly {
		entry.State, entry.Queued, entry.DispatchState = OpenMausBotMessageUnknown, false, OpenMausBotMessageDispatchUnknown
	} else {
		entry.State, entry.Queued, entry.DispatchState = OpenMausBotMessageQueued, true, OpenMausBotMessageDispatchPending
	}
	s.deliveries[key] = entry
	return true, nil
}

func (s *openMausBotMessageStoreStub) RequestOpenMausBotMessageReconciliation(_ context.Context, ownerID, botID, conversationID, clientMessageID, sendID string) error {
	key := ownerID + "/" + botID + "/" + conversationID + "/" + clientMessageID
	entry, found := s.deliveries[key]
	if !found || entry.SendID != sendID {
		return domain.NewError(domain.CodeNotFound, "message delivery not found")
	}
	if entry.DispatchLeaseToken != "" || (entry.State != OpenMausBotMessageUnknown && entry.State != OpenMausBotMessageSending) {
		return nil
	}
	entry.State, entry.Queued, entry.DispatchState = OpenMausBotMessageUnknown, false, OpenMausBotMessageDispatchUnknown
	entry.NextDispatchAt, entry.UpdatedAt = time.Now(), time.Now()
	s.deliveries[key] = entry
	return nil
}

type openMausBotMessageStoreEntry struct {
	OpenMausBotMessageDelivery
	RequestHashForTest []byte
}

type openMausBotMessageRuntimeStub struct {
	*openMausBotRuntimeStub
	messages             []OpenMausBotRuntimeMessage
	activeSendID         *string
	seenSendIDs          map[string]OpenMausBotRuntimeSendReceipt
	sendIDs              []string
	sendErr              error
	sendErrAfterPersist  bool
	sendCalls            int
	modelCapability      string
	resourceCapabilities []string
}

type openMausBotModelCapabilityRuntimeStub struct {
	*openMausBotMessageRuntimeStub
	modelCapability string
}

func (r *openMausBotModelCapabilityRuntimeStub) SendOpenMausBotMessageWithModelCapability(ctx context.Context, ownerID, botID, threadID,
	sendID, text, capability string) (OpenMausBotRuntimeSendReceipt, error) {
	r.modelCapability = capability
	return r.SendOpenMausBotMessage(ctx, ownerID, botID, threadID, sendID, text)
}

func newOpenMausBotMessageRuntimeStub() *openMausBotMessageRuntimeStub {
	return &openMausBotMessageRuntimeStub{openMausBotRuntimeStub: newOpenMausBotRuntimeStub(), seenSendIDs: map[string]OpenMausBotRuntimeSendReceipt{}}
}

func (r *openMausBotMessageRuntimeStub) SendOpenMausBotMessageWithModelCapability(ctx context.Context, ownerID, botID, threadID,
	sendID, text, capability string) (OpenMausBotRuntimeSendReceipt, error) {
	r.modelCapability = capability
	return r.SendOpenMausBotMessage(ctx, ownerID, botID, threadID, sendID, text)
}

func (r *openMausBotMessageRuntimeStub) SendOpenMausBotMessageWithCapabilities(ctx context.Context, ownerID, botID, threadID,
	sendID, text, modelCapability, resourceCapability string) (OpenMausBotRuntimeSendReceipt, error) {
	r.modelCapability = modelCapability
	r.resourceCapabilities = append(r.resourceCapabilities, resourceCapability)
	return r.SendOpenMausBotMessage(ctx, ownerID, botID, threadID, sendID, text)
}

func (r *openMausBotMessageRuntimeStub) ListOpenMausBotMessages(_ context.Context, _, _, _, _ string, limit int) (OpenMausBotRuntimeMessagePage, error) {
	items := append([]OpenMausBotRuntimeMessage(nil), r.messages...)
	if len(items) > limit {
		items = items[len(items)-limit:]
	}
	leaf := "upstream-message-1"
	return OpenMausBotRuntimeMessagePage{Items: items, ActiveLeafID: &leaf, ActiveSendID: r.activeSendID}, nil
}

func (r *openMausBotMessageRuntimeStub) SendOpenMausBotMessage(_ context.Context, _, _, _, sendID, text string) (OpenMausBotRuntimeSendReceipt, error) {
	r.sendCalls++
	r.sendIDs = append(r.sendIDs, sendID)
	if r.sendErr != nil && !r.sendErrAfterPersist {
		return OpenMausBotRuntimeSendReceipt{}, r.sendErr
	}
	if receipt, found := r.seenSendIDs[sendID]; found {
		return receipt, nil
	}
	receipt := OpenMausBotRuntimeSendReceipt{RuntimeMessageID: fmt.Sprintf("upstream-message-%d", len(r.messages)+1)}
	payload, _ := json.Marshal(map[string]string{"id": receipt.RuntimeMessageID, "role": "user", "kind": "text", "text": text, "sendId": sendID})
	r.messages = append(r.messages, OpenMausBotRuntimeMessage{SendID: sendID, Payload: payload})
	r.seenSendIDs[sendID] = receipt
	if r.sendErrAfterPersist {
		r.sendErrAfterPersist = false
		err := r.sendErr
		r.sendErr = nil
		return OpenMausBotRuntimeSendReceipt{}, err
	}
	return receipt, nil
}

func (r *openMausBotMessageRuntimeStub) StreamOpenMausBotEvents(_ context.Context, _, _, _, cursor string, emit func(OpenMausBotRuntimeEvent) error) error {
	if err := emit(OpenMausBotRuntimeEvent{Kind: "ready", Cursor: cursor, Resync: cursor == ""}); err != nil {
		return err
	}
	return emit(OpenMausBotRuntimeEvent{Kind: "changed", Cursor: "stream:2"})
}

type openMausBotResourceCapabilityEntryStub struct {
	value   OpenMausBotResourceCapability
	revoked bool
}

type openMausBotResourceCapabilityStoreStub struct {
	entries map[string]openMausBotResourceCapabilityEntryStub
}

func newOpenMausBotResourceCapabilityStoreStub() *openMausBotResourceCapabilityStoreStub {
	return &openMausBotResourceCapabilityStoreStub{entries: map[string]openMausBotResourceCapabilityEntryStub{}}
}

func (s *openMausBotResourceCapabilityStoreStub) create(value OpenMausBotResourceCapability, digest []byte) (OpenMausBotResourceCapability, error) {
	if s.entries == nil {
		s.entries = map[string]openMausBotResourceCapabilityEntryStub{}
	}
	if len(digest) != 32 {
		return OpenMausBotResourceCapability{}, errors.New("invalid digest")
	}
	key := string(digest)
	if _, exists := s.entries[key]; exists {
		return OpenMausBotResourceCapability{}, errors.New("duplicate digest")
	}
	value.ID = fmt.Sprintf("resource-cap-%d", len(s.entries)+1)
	value.ModelTurnID = fmt.Sprintf("model-turn-%d", len(s.entries)+1)
	value.RuntimeMessageID = fmt.Sprintf("runtime-message-%d", len(s.entries)+1)
	value.RuntimeExecutionID = fmt.Sprintf("runtime-execution-%d", len(s.entries)+1)
	value.ExpiresAt = time.Now().Add(time.Minute)
	s.entries[key] = openMausBotResourceCapabilityEntryStub{value: value}
	return value, nil
}

func (s *openMausBotResourceCapabilityStoreStub) CreateOpenMausBotResourceCapabilityForSend(_ context.Context,
	value OpenMausBotResourceCapability, digest, _ []byte) (OpenMausBotResourceCapability, error) {
	return s.create(value, digest)
}

func (s *openMausBotResourceCapabilityStoreStub) CreateOpenMausBotResourceCapabilityForDispatch(_ context.Context,
	value OpenMausBotResourceCapability, digest, _ []byte, claim OpenMausBotMessageDispatchClaim) (OpenMausBotResourceCapability, error) {
	if claim.ReconcileOnly || claim.Delivery.OwnerID != value.OwnerID || claim.Delivery.BotID != value.BotID ||
		claim.Delivery.ConversationID != value.ConversationID || claim.Delivery.SendID != value.SendID ||
		claim.LeaseToken == "" || claim.Delivery.DispatchLeaseToken != claim.LeaseToken {
		return OpenMausBotResourceCapability{}, errors.New("dispatch claim mismatch")
	}
	return s.create(value, digest)
}

func (s *openMausBotResourceCapabilityStoreStub) GetOpenMausBotResourceCapability(_ context.Context, digest []byte) (OpenMausBotResourceCapability, error) {
	entry, found := s.entries[string(digest)]
	if !found {
		return OpenMausBotResourceCapability{}, domain.NewError(domain.CodeNotFound, "resource capability not found")
	}
	if entry.revoked {
		revokedAt := time.Now()
		entry.value.RevokedAt = &revokedAt
	}
	return entry.value, nil
}

func (s *openMausBotResourceCapabilityStoreStub) RevokeOpenMausBotResourceCapabilityForSend(_ context.Context,
	ownerID, botID, conversationID, sendID string) error {
	for digest, entry := range s.entries {
		value := entry.value
		if value.OwnerID == ownerID && value.BotID == botID && value.ConversationID == conversationID && value.SendID == sendID {
			entry.revoked = true
			s.entries[digest] = entry
		}
	}
	return nil
}

func TestOpenMausBotMessageDeliveryRetriesWithStableIdentityAndReconciles(t *testing.T) {
	store := newOpenMausBotMessageStoreStub()
	runtime := newOpenMausBotMessageRuntimeStub()
	service, err := NewOpenMausBotServiceWithModelCapabilities(store, runtime, newOpenMausBotCapabilityServiceForTest(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Responder", IdempotencyKey: "bot-message-test-1"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(ctx, principal, CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Thread", IdempotencyKey: "conversation-message-test-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	command := SendOpenMausBotMessageCommand{BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: "mabc1234",
		IdempotencyKey: "message-key-0001", Text: "hello from Morde"}
	runtime.sendErr = errors.New("upstream connection closed before response")
	unknown, replayed, err := service.SendConversationMessage(ctx, principal, command)
	if err != nil || replayed || unknown.State != OpenMausBotMessageUnknown || runtime.sendCalls != 1 {
		t.Fatalf("uncertain send = %+v replayed=%t calls=%d err=%v", unknown, replayed, runtime.sendCalls, err)
	}
	runtime.sendErr = nil
	replayedDelivery, replayed, err := service.SendConversationMessage(ctx, principal, command)
	if err != nil || !replayed || replayedDelivery.State != OpenMausBotMessageUnknown || runtime.sendCalls != 1 {
		t.Fatalf("uncertain send was retried = %+v replayed=%t ids=%v err=%v", replayedDelivery, replayed, runtime.sendIDs, err)
	}
	if _, _, err := service.SendConversationMessage(ctx, principal, command); err != nil || runtime.sendCalls != 1 {
		t.Fatalf("uncertain replay invoked upstream again: calls=%d err=%v", runtime.sendCalls, err)
	}
	conflicting := command
	conflicting.Text = "different content"
	if _, _, err := service.SendConversationMessage(ctx, principal, conflicting); domain.CodeOf(err) != domain.CodeConflict {
		t.Fatalf("same client ID with different content error = %v", err)
	}
	page, err := service.ListConversationMessages(ctx, principal, bot.ID, conversation.ID, "", 100)
	if err != nil || len(page.Items) != 0 || len(page.Deliveries) != 1 || page.Deliveries[0].State != OpenMausBotMessageUnknown ||
		len(store.pageSendIDs) != 1 || len(store.pageSendIDs[0]) != 0 {
		t.Fatalf("reconciled messages = %+v err=%v", page, err)
	}
	if _, err := service.ListConversationMessages(ctx, openMausBotTestPrincipal("u7654321"), bot.ID, conversation.ID, "", 100); domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("cross-owner transcript read error = %v", err)
	}
}

func TestOpenMausBotMessageIssuesModelCapabilityOutsideMessagePayload(t *testing.T) {
	store := newOpenMausBotMessageStoreStub()
	runtime := &openMausBotModelCapabilityRuntimeStub{openMausBotMessageRuntimeStub: newOpenMausBotMessageRuntimeStub()}
	capabilities := newOpenMausBotCapabilityServiceForTest(t)
	service, err := NewOpenMausBotServiceWithModelCapabilities(store, runtime, capabilities)
	if err != nil {
		t.Fatal(err)
	}
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(context.Background(), principal, CreateOpenMausBotCommand{Name: "Responder", IdempotencyKey: "capability-bot-test"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(context.Background(), principal, CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Thread", IdempotencyKey: "capability-conversation-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	command := SendOpenMausBotMessageCommand{BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: "mcap1234",
		IdempotencyKey: "capability-message-test", Text: "hello from Morde"}
	if _, _, err := service.SendConversationMessage(context.Background(), principal, command); err != nil {
		t.Fatal(err)
	}
	capability, err := capabilities.Verify(context.Background(), runtime.modelCapability)
	if err != nil || capability.OwnerID != principal.UserID || capability.BotID != bot.ID || capability.RuntimeBotID != bot.RuntimeID ||
		capability.ConversationID != conversation.ID || capability.RuntimeConversationID != conversation.RuntimeID {
		t.Fatalf("issued capability = %+v err=%v", capability, err)
	}
	if bytes.Contains(runtime.messages[0].Payload, []byte(runtime.modelCapability)) || bytes.Contains(runtime.messages[0].Payload, []byte(OpenMausBotModelCapabilityPrefix)) {
		t.Fatalf("model capability leaked into persisted transcript payload: %s", runtime.messages[0].Payload)
	}
}

func TestOpenMausBotMessageTransportsResourceCapabilityOutOfBand(t *testing.T) {
	store := newOpenMausBotMessageStoreStub()
	runtime := newOpenMausBotMessageRuntimeStub()
	modelCapabilities := newOpenMausBotCapabilityServiceForTest(t)
	resourceCapabilities, err := NewOpenMausBotResourceCapabilityService(newOpenMausBotResourceCapabilityStoreStub())
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewOpenMausBotServiceWithCapabilities(store, runtime, modelCapabilities, resourceCapabilities)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Resource responder", IdempotencyKey: "resource-bot-test"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(ctx, principal, CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Resource thread", IdempotencyKey: "resource-conversation-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	delivery, _, err := service.SendConversationMessage(ctx, principal, SendOpenMausBotMessageCommand{
		BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: "resource_msg_1234",
		IdempotencyKey: "resource-message-test", Text: "read the selected workspace",
	})
	if err != nil || delivery.State != OpenMausBotMessageAccepted {
		t.Fatalf("send result = %+v err=%v", delivery, err)
	}
	if len(runtime.resourceCapabilities) != 1 {
		t.Fatalf("resource capabilities sent = %d, want 1", len(runtime.resourceCapabilities))
	}
	resourceToken := runtime.resourceCapabilities[0]
	if _, valid := openMausBotResourceCapabilityDigest(resourceToken); !valid || resourceToken == runtime.modelCapability {
		t.Fatalf("resource capability was not a separate opaque token: resource=%q model=%q", resourceToken, runtime.modelCapability)
	}
	capability, err := resourceCapabilities.Verify(ctx, resourceToken)
	if err != nil || capability.OwnerID != principal.UserID || capability.BotID != bot.ID ||
		capability.ConversationID != conversation.ID || capability.SendID != delivery.SendID {
		t.Fatalf("resource capability binding = %+v err=%v", capability, err)
	}
	if len(runtime.messages) != 1 || bytes.Contains(runtime.messages[0].Payload, []byte(resourceToken)) ||
		bytes.Contains(runtime.messages[0].Payload, []byte(OpenMausBotResourceCapabilityPrefix)) {
		t.Fatalf("resource capability leaked into transcript: messages=%+v", runtime.messages)
	}
}

func TestOpenMausBotBusyRevokesResourceCapabilityAndQueuedDispatchRotatesIt(t *testing.T) {
	store := newOpenMausBotMessageStoreStub()
	runtime := newOpenMausBotMessageRuntimeStub()
	modelStore := newOpenMausBotCapabilityStoreStub()
	modelStore.onBusy = func(delivery OpenMausBotMessageDelivery, _ string, next time.Time) error {
		key := delivery.OwnerID + "/" + delivery.BotID + "/" + delivery.ConversationID + "/" + delivery.ClientMessageID
		entry, found := store.deliveries[key]
		if !found {
			return errors.New("busy delivery not found")
		}
		entry.State, entry.Queued, entry.DispatchState = OpenMausBotMessageQueued, true, OpenMausBotMessageDispatchPending
		entry.DispatchLeaseToken, entry.DispatchLeaseExpiresAt = "", time.Time{}
		entry.NextDispatchAt, entry.UpdatedAt = next.Add(-time.Second), time.Now()
		store.deliveries[key] = entry
		return nil
	}
	modelCapabilities, err := NewOpenMausBotModelCapabilityService(modelStore)
	if err != nil {
		t.Fatal(err)
	}
	resourceStore := newOpenMausBotResourceCapabilityStoreStub()
	resourceCapabilities, err := NewOpenMausBotResourceCapabilityService(resourceStore)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewOpenMausBotServiceWithCapabilities(store, runtime, modelCapabilities, resourceCapabilities)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Queued resource responder", IdempotencyKey: "queued-resource-bot"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(ctx, principal, CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Queued resource thread", IdempotencyKey: "queued-resource-conversation",
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime.sendErr = ErrOpenMausBotRuntimeBusy
	queued, replayed, err := service.SendConversationMessage(ctx, principal, SendOpenMausBotMessageCommand{
		BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: "queued_resource_1234",
		IdempotencyKey: "queued-resource-message", Text: "run after the busy turn",
	})
	if err != nil || replayed || queued.State != OpenMausBotMessageQueued || len(runtime.resourceCapabilities) != 1 {
		t.Fatalf("busy send = %+v replayed=%t caps=%v err=%v", queued, replayed, runtime.resourceCapabilities, err)
	}
	firstToken := runtime.resourceCapabilities[0]
	if _, err := resourceCapabilities.Verify(ctx, firstToken); err == nil {
		t.Fatal("busy response left the first resource capability active")
	}
	runtime.sendErr = nil
	worked, err := service.DispatchNextConversationMessage(ctx)
	if err != nil || !worked {
		t.Fatalf("queued dispatch worked=%v err=%v", worked, err)
	}
	if len(runtime.resourceCapabilities) != 2 || runtime.resourceCapabilities[1] == firstToken || runtime.sendCalls != 2 {
		t.Fatalf("queued dispatch did not rotate resource capability: caps=%v sendCalls=%d", runtime.resourceCapabilities, runtime.sendCalls)
	}
	capability, err := resourceCapabilities.Verify(ctx, runtime.resourceCapabilities[1])
	if err != nil || capability.SendID != queued.SendID || capability.OwnerID != principal.UserID {
		t.Fatalf("queued resource capability = %+v err=%v", capability, err)
	}
	if _, err := resourceCapabilities.Verify(ctx, firstToken); err == nil {
		t.Fatal("rotated queue dispatch reactivated the first resource capability")
	}
}

func TestOpenMausBotBusyMessageReusesSendIdentityAfterClaimedCapabilityRotation(t *testing.T) {
	store := newOpenMausBotMessageStoreStub()
	runtime := &openMausBotModelCapabilityRuntimeStub{openMausBotMessageRuntimeStub: newOpenMausBotMessageRuntimeStub()}
	capabilityStore := newOpenMausBotCapabilityStoreStub()
	capabilityStore.onBusy = func(delivery OpenMausBotMessageDelivery, _ string, next time.Time) error {
		key := delivery.OwnerID + "/" + delivery.BotID + "/" + delivery.ConversationID + "/" + delivery.ClientMessageID
		entry, found := store.deliveries[key]
		if !found {
			return errors.New("busy delivery not found")
		}
		entry.State, entry.Queued, entry.DispatchState = OpenMausBotMessageQueued, true, OpenMausBotMessageDispatchPending
		entry.DispatchLeaseToken, entry.DispatchLeaseExpiresAt = "", time.Time{}
		entry.NextDispatchAt, entry.UpdatedAt = next.Add(-time.Second), time.Now()
		store.deliveries[key] = entry
		return nil
	}
	capabilities, err := NewOpenMausBotModelCapabilityService(capabilityStore)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewOpenMausBotServiceWithModelCapabilities(store, runtime, capabilities)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Queue responder", IdempotencyKey: "queue-capability-bot"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(ctx, principal, CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Queue thread", IdempotencyKey: "queue-capability-conversation",
	})
	if err != nil {
		t.Fatal(err)
	}
	command := SendOpenMausBotMessageCommand{BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: "mbusy1234",
		IdempotencyKey: "queue-capability-message", Text: "queue after explicit busy"}
	runtime.sendErr = ErrOpenMausBotRuntimeBusy
	queued, replayed, err := service.SendConversationMessage(ctx, principal, command)
	if err != nil || replayed || queued.State != OpenMausBotMessageQueued || queued.DispatchState != OpenMausBotMessageDispatchPending {
		t.Fatalf("busy result = %+v replayed=%v err=%v", queued, replayed, err)
	}
	firstCapability := runtime.modelCapability
	if _, err := capabilities.Verify(ctx, firstCapability); err == nil {
		t.Fatal("busy reply left the first model capability active")
	}
	runtime.sendErr = nil
	worked, err := service.DispatchNextConversationMessage(ctx)
	if err != nil || !worked {
		t.Fatalf("dispatch queued message worked=%v err=%v", worked, err)
	}
	if runtime.sendCalls != 2 || len(runtime.sendIDs) != 2 || runtime.sendIDs[0] != queued.SendID || runtime.sendIDs[1] != queued.SendID {
		t.Fatalf("dispatch changed idempotent identity: calls=%d ids=%v want=%s", runtime.sendCalls, runtime.sendIDs, queued.SendID)
	}
	if runtime.modelCapability == firstCapability {
		t.Fatal("busy retry reused its revoked capability")
	}
	if capability, err := capabilities.Verify(ctx, runtime.modelCapability); err != nil || capability.SendID != queued.SendID {
		t.Fatalf("rotated capability = %+v err=%v", capability, err)
	}
}

func TestOpenMausBotMessageCapabilityFailureIsNeverDispatched(t *testing.T) {
	store := newOpenMausBotMessageStoreStub()
	runtime := newOpenMausBotMessageRuntimeStub()
	capabilityStore := newOpenMausBotCapabilityStoreStub()
	capabilityStore.expires = time.Now().Add(-time.Second)
	capabilities, err := NewOpenMausBotModelCapabilityService(capabilityStore)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewOpenMausBotServiceWithModelCapabilities(store, runtime, capabilities)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Responder", IdempotencyKey: "issue-failure-bot"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(ctx, principal, CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Thread", IdempotencyKey: "issue-failure-conversation",
	})
	if err != nil {
		t.Fatal(err)
	}
	command := SendOpenMausBotMessageCommand{BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: "failure_12345678",
		IdempotencyKey: "issue-failure-message", Text: "test"}
	delivery, _, err := service.SendConversationMessage(ctx, principal, command)
	if err == nil || delivery.State != OpenMausBotMessageRejected || runtime.sendCalls != 0 {
		t.Fatalf("failed issuance = %+v, dispatches=%d, err=%v", delivery, runtime.sendCalls, err)
	}
	_, replay, err := service.SendConversationMessage(ctx, principal, command)
	if !replay || domain.CodeOf(err) != domain.CodeConflict || runtime.sendCalls != 0 {
		t.Fatalf("failed issuance replay dispatched: replay=%v dispatches=%d err=%v", replay, runtime.sendCalls, err)
	}
	stale := projectIndeterminateOpenMausBotDelivery(OpenMausBotMessageDelivery{State: OpenMausBotMessageSending, UpdatedAt: time.Now().Add(-3 * time.Minute)})
	if stale.State != OpenMausBotMessageUnknown {
		t.Fatalf("stale ambiguous sending state = %q", stale.State)
	}
}

func TestOpenMausBotMessageCapabilityIsRevokedOnlyAfterDefinitiveRefusal(t *testing.T) {
	store := newOpenMausBotMessageStoreStub()
	runtime := &openMausBotModelCapabilityRuntimeStub{openMausBotMessageRuntimeStub: newOpenMausBotMessageRuntimeStub()}
	capabilities := newOpenMausBotCapabilityServiceForTest(t)
	service, err := NewOpenMausBotServiceWithModelCapabilities(store, runtime, capabilities)
	if err != nil {
		t.Fatal(err)
	}
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(context.Background(), principal, CreateOpenMausBotCommand{Name: "Responder", IdempotencyKey: "capability-revoke-bot"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(context.Background(), principal, CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Thread", IdempotencyKey: "capability-revoke-conversation",
	})
	if err != nil {
		t.Fatal(err)
	}
	unknownCommand := SendOpenMausBotMessageCommand{BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: "mrev1234",
		IdempotencyKey: "capability-revoke-unknown", Text: "uncertain send"}
	runtime.sendErr = errors.New("connection closed before response")
	unknown, _, err := service.SendConversationMessage(context.Background(), principal, unknownCommand)
	if err != nil || unknown.State != OpenMausBotMessageUnknown {
		t.Fatalf("uncertain send = %+v, err=%v", unknown, err)
	}
	if _, err := capabilities.Verify(context.Background(), runtime.modelCapability); err != nil {
		t.Fatalf("ambiguous send revoked a possibly accepted turn capability: %v", err)
	}
	rejectedConversation, _, err := service.CreateConversation(context.Background(), principal, CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Rejected send thread", IdempotencyKey: "capability-revoke-rejected-conversation",
	})
	if err != nil {
		t.Fatal(err)
	}

	rejectedCommand := SendOpenMausBotMessageCommand{BotID: bot.ID, ConversationID: rejectedConversation.ID, ClientMessageID: "mrev5678",
		IdempotencyKey: "capability-revoke-rejected", Text: "definitively rejected send"}
	runtime.sendErr = domain.NewError(domain.CodeForbidden, "runtime refused send")
	rejected, _, err := service.SendConversationMessage(context.Background(), principal, rejectedCommand)
	if err == nil || rejected.State != OpenMausBotMessageRejected {
		t.Fatalf("definitive refusal = %+v, err=%v", rejected, err)
	}
	if _, err := capabilities.Verify(context.Background(), runtime.modelCapability); err == nil {
		t.Fatal("definitively rejected send retained a turn capability")
	}
}

func TestOpenMausBotMessageDeliveryRecoversWhenUpstreamSavedBeforeReplyWasLost(t *testing.T) {
	store := newOpenMausBotMessageStoreStub()
	runtime := newOpenMausBotMessageRuntimeStub()
	service, err := NewOpenMausBotServiceWithModelCapabilities(store, runtime, newOpenMausBotCapabilityServiceForTest(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Responder", IdempotencyKey: "bot-message-test-2"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(ctx, principal, CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Thread", IdempotencyKey: "conversation-message-test-2",
	})
	if err != nil {
		t.Fatal(err)
	}
	command := SendOpenMausBotMessageCommand{BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: "mabc5678",
		IdempotencyKey: "message-key-0002", Text: "accepted before the response was lost"}
	runtime.sendErr = errors.New("upstream accepted the send but the response was lost")
	runtime.sendErrAfterPersist = true
	unknown, _, err := service.SendConversationMessage(ctx, principal, command)
	if err != nil || unknown.State != OpenMausBotMessageUnknown || len(runtime.messages) != 1 {
		t.Fatalf("post-admission uncertainty = %+v messages=%d err=%v", unknown, len(runtime.messages), err)
	}
	replayedDelivery, replayed, err := service.SendConversationMessage(ctx, principal, command)
	if err != nil || !replayed || replayedDelivery.State != OpenMausBotMessageUnknown || len(runtime.messages) != 1 || runtime.sendCalls != 1 {
		t.Fatalf("post-admission replay was not fenced = %+v replayed=%t messages=%d ids=%v err=%v", replayedDelivery, replayed, len(runtime.messages), runtime.sendIDs, err)
	}
	originalPayload := append(json.RawMessage(nil), runtime.messages[0].Payload...)
	var mismatchedPayload map[string]any
	if err := json.Unmarshal(originalPayload, &mismatchedPayload); err != nil {
		t.Fatal(err)
	}
	mismatchedPayload["text"] = "unrelated transcript text"
	runtime.messages[0].Payload, err = json.Marshal(mismatchedPayload)
	if err != nil {
		t.Fatal(err)
	}
	unmatched, err := service.ListConversationMessages(ctx, principal, bot.ID, conversation.ID, "", 100)
	if err != nil || len(unmatched.Deliveries) != 1 || unmatched.Deliveries[0].State != OpenMausBotMessageUnknown || runtime.sendCalls != 1 {
		t.Fatalf("different transcript text was accepted as this send: page=%+v calls=%d err=%v", unmatched, runtime.sendCalls, err)
	}
	runtime.messages[0].Payload = originalPayload
	page, err := service.ListConversationMessages(ctx, principal, bot.ID, conversation.ID, "", 100)
	if err != nil || len(page.Items) != 1 || len(page.Deliveries) != 1 || page.Deliveries[0].State != OpenMausBotMessageAccepted ||
		string(page.Items[0]) == "" || runtime.sendCalls != 1 {
		t.Fatalf("transcript evidence did not reconcile lost receipt: page=%+v calls=%d err=%v", page, runtime.sendCalls, err)
	}
	var message map[string]json.RawMessage
	if err := json.Unmarshal(page.Items[0], &message); err != nil || string(message["delivery_state"]) != `"accepted"` ||
		string(message["client_message_id"]) != `"mabc5678"` {
		t.Fatalf("reconciled transcript message = %s err=%v", page.Items[0], err)
	}
}

func TestOpenMausBotMessagePageLoadsOnlyDeliveriesForReturnedMessages(t *testing.T) {
	store := newOpenMausBotMessageStoreStub()
	runtime := newOpenMausBotMessageRuntimeStub()
	service, err := NewOpenMausBotServiceWithModelCapabilities(store, runtime, newOpenMausBotCapabilityServiceForTest(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Responder", IdempotencyKey: "bounded-page-bot"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(ctx, principal, CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Thread", IdempotencyKey: "bounded-page-conversation",
	})
	if err != nil {
		t.Fatal(err)
	}
	for index, clientID := range []string{"page-msg-0001", "page-msg-0002"} {
		command := SendOpenMausBotMessageCommand{BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: clientID,
			IdempotencyKey: fmt.Sprintf("page-key-%04d", index+1), Text: "page scoped message"}
		if _, _, err := service.SendConversationMessage(ctx, principal, command); err != nil {
			t.Fatal(err)
		}
	}
	page, err := service.ListConversationMessages(ctx, principal, bot.ID, conversation.ID, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || len(page.Deliveries) != 1 || page.Deliveries[0].ClientMessageID != "page-msg-0002" ||
		len(store.pageSendIDs) != 1 || len(store.pageSendIDs[0]) != 1 || store.pageSendIDs[0][0] != runtime.messages[1].SendID {
		t.Fatalf("page query was not bounded to returned transcript rows: page=%+v requested=%v", page, store.pageSendIDs)
	}
}

func TestOpenMausBotMessagePageProjectsOnlyAnOwnedActiveClientMessage(t *testing.T) {
	store := newOpenMausBotMessageStoreStub()
	runtime := newOpenMausBotMessageRuntimeStub()
	service, err := NewOpenMausBotServiceWithModelCapabilities(store, runtime, newOpenMausBotCapabilityServiceForTest(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Responder", IdempotencyKey: "active-page-bot"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(ctx, principal, CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Thread", IdempotencyKey: "active-page-conversation",
	})
	if err != nil {
		t.Fatal(err)
	}
	for index, clientID := range []string{"active-msg-0001", "active-msg-0002"} {
		command := SendOpenMausBotMessageCommand{BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: clientID,
			IdempotencyKey: fmt.Sprintf("active-page-key-%04d", index+1), Text: "active page evidence"}
		if _, _, err := service.SendConversationMessage(ctx, principal, command); err != nil {
			t.Fatal(err)
		}
	}
	activeSendID := runtime.messages[0].SendID
	runtime.activeSendID = &activeSendID
	page, err := service.ListConversationMessages(ctx, principal, bot.ID, conversation.ID, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || len(page.Deliveries) != 2 || page.ActiveClientMessageID == nil || *page.ActiveClientMessageID != "active-msg-0001" {
		t.Fatalf("active message was not mapped outside the transcript page: page=%+v", page)
	}

	unownedSendID := "morde_ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
	runtime.activeSendID = &unownedSendID
	page, err = service.ListConversationMessages(ctx, principal, bot.ID, conversation.ID, "", 1)
	if err != nil || page.ActiveClientMessageID != nil {
		t.Fatalf("unowned runtime send id received a client message ID: page=%+v err=%v", page, err)
	}
}

func TestOpenMausBotQueuedDeliveryIsAcceptedWhenTranscriptShowsExactSendID(t *testing.T) {
	store := newOpenMausBotMessageStoreStub()
	runtime := newOpenMausBotMessageRuntimeStub()
	service, err := NewOpenMausBotServiceWithModelCapabilities(store, runtime, newOpenMausBotCapabilityServiceForTest(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Responder", IdempotencyKey: "queued-reconcile-bot"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(ctx, principal, CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Thread", IdempotencyKey: "queued-reconcile-conversation",
	})
	if err != nil {
		t.Fatal(err)
	}
	command := SendOpenMausBotMessageCommand{BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: "queue-msg-0001",
		IdempotencyKey: "queued-message-key", Text: "queued then visible"}
	delivery, _, err := service.SendConversationMessage(ctx, principal, command)
	if err != nil {
		t.Fatal(err)
	}
	key := principal.UserID + "/" + bot.ID + "/" + conversation.ID + "/" + command.ClientMessageID
	queued := store.deliveries[key]
	queued.State, queued.Queued, queued.QueueID = OpenMausBotMessageQueued, true, "queue-item-0001"
	store.deliveries[key] = queued
	page, err := service.ListConversationMessages(ctx, principal, bot.ID, conversation.ID, "", 100)
	if err != nil || len(page.Deliveries) != 1 || page.Deliveries[0].State != OpenMausBotMessageAccepted ||
		page.Deliveries[0].RuntimeMessageID != delivery.RuntimeMessageID {
		t.Fatalf("queued delivery not reconciled from transcript: page=%+v err=%v", page, err)
	}
}

func TestOpenMausBotFreshSendingWaitsButStaleSendingReconcilesFromTranscript(t *testing.T) {
	store := newOpenMausBotMessageStoreStub()
	runtime := newOpenMausBotMessageRuntimeStub()
	service, err := NewOpenMausBotServiceWithModelCapabilities(store, runtime, newOpenMausBotCapabilityServiceForTest(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	principal := openMausBotTestPrincipal("u1234567")
	bot, _, err := service.Create(ctx, principal, CreateOpenMausBotCommand{Name: "Responder", IdempotencyKey: "stale-reconcile-bot"})
	if err != nil {
		t.Fatal(err)
	}
	conversation, _, err := service.CreateConversation(ctx, principal, CreateOpenMausBotConversationCommand{
		BotID: bot.ID, Title: "Thread", IdempotencyKey: "stale-reconcile-conversation",
	})
	if err != nil {
		t.Fatal(err)
	}
	command := SendOpenMausBotMessageCommand{BotID: bot.ID, ConversationID: conversation.ID, ClientMessageID: "stale-msg-0001",
		IdempotencyKey: "stale-message-key", Text: "persisted transcript"}
	if _, _, err := service.SendConversationMessage(ctx, principal, command); err != nil {
		t.Fatal(err)
	}
	key := principal.UserID + "/" + bot.ID + "/" + conversation.ID + "/" + command.ClientMessageID
	entry := store.deliveries[key]
	entry.State, entry.Queued, entry.RuntimeMessageID, entry.UpdatedAt = OpenMausBotMessageSending, false, "", time.Now()
	store.deliveries[key] = entry

	fresh, err := service.ListConversationMessages(ctx, principal, bot.ID, conversation.ID, "", 100)
	if err != nil || len(fresh.Deliveries) != 1 || fresh.Deliveries[0].State != OpenMausBotMessageSending {
		t.Fatalf("fresh sending state was reconciled during an active send: page=%+v err=%v", fresh, err)
	}
	entry = store.deliveries[key]
	entry.UpdatedAt = time.Now().Add(-3 * time.Minute)
	store.deliveries[key] = entry
	stale, err := service.ListConversationMessages(ctx, principal, bot.ID, conversation.ID, "", 100)
	if err != nil || len(stale.Deliveries) != 1 || stale.Deliveries[0].State != OpenMausBotMessageAccepted ||
		stale.Deliveries[0].RuntimeMessageID == "" || runtime.sendCalls != 1 {
		t.Fatalf("stale sending transcript did not reconcile safely: page=%+v calls=%d err=%v", stale, runtime.sendCalls, err)
	}
}

func TestProjectOpenMausBotMessageMarksOversizedText(t *testing.T) {
	tooLong := strings.Repeat("界", 100_001)
	payload, err := json.Marshal(map[string]string{"id": "message_long_0001", "role": "bot", "kind": "text", "text": tooLong})
	if err != nil {
		t.Fatal(err)
	}
	projected, err := projectOpenMausBotMessage(payload)
	if err != nil {
		t.Fatal(err)
	}
	var message map[string]json.RawMessage
	if err := json.Unmarshal(projected, &message); err != nil {
		t.Fatal(err)
	}
	if string(message["id"]) != `"message_long_0001"` || string(message["text_truncated"]) != "true" || len(message["text"]) != 0 {
		t.Fatalf("oversized message projection = %s", projected)
	}

	payload, err = json.Marshal(map[string]string{"id": "message_limit_0001", "role": "bot", "kind": "text", "text": strings.Repeat("界", 100_000)})
	if err != nil {
		t.Fatal(err)
	}
	projected, err = projectOpenMausBotMessage(payload)
	if err != nil || !strings.Contains(string(projected), `"text"`) || strings.Contains(string(projected), `"text_truncated"`) {
		t.Fatalf("text at display limit was not preserved: %s err=%v", projected, err)
	}
}

func TestOpenMausBotMessagePageProjectsOptionCardsAndKeepsRequestStateAuthoritative(t *testing.T) {
	service, _, runtime, botID, conversationID := newOpenMausBotRequestServiceForTest(t)
	principal := openMausBotTestPrincipal("u1234567")

	ordinaryPayload, err := json.Marshal(map[string]any{
		"id": "message_12345678", "role": "bot", "kind": "options", "text": "Run command?", "at": int64(1_800_000_000_000),
		"rootSecret": "top_level_secret", "card": map[string]any{
			"requestId": "request_12345678", "requestType": "permission", "title": "Run command?", "subtitle": "git status",
			"options": []string{"Allow", "Deny"}, "tool": "Bash", "answered": "", "summaryCode": "safe.summary",
			"summaryParams": map[string]any{"code": "safe"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	questionPayload, err := json.Marshal(map[string]any{
		"id": "message_42345678", "role": "bot", "kind": "options", "text": "Choose a deployment target", "at": int64(1_800_000_000_001),
		"card": map[string]any{
			"requestId": "question_12345678", "requestType": "question", "title": "Deployment target?",
			"subtitle": "Choose one", "options": []string{"staging", "production"}, "answeredText": "",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	specialPayload, err := json.Marshal(map[string]any{
		"id": "message_22345678", "role": "bot", "kind": "options", "text": "Do not expose this special payload",
		"topSecret": "root_secret", "card": map[string]any{
			"requestId": "special_12345678", "requestType": "permission", "title": "Install?", "subtitle": "Install an extension",
			"options": []string{"Allow", "Deny"}, "tool": "extension",
			"computerAsk": map[string]any{"password": "private_card_secret", "path": "/private/workspace"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	genericPayload := json.RawMessage(`{"id":"message_32345678","role":"bot","kind":"text","text":"ordinary transcript","sendId":"upstream-send-canary","privateExtension":{"secret":"private-extension-canary"},"url":"https://private.example.test/object-canary","localDirectory":"/Users/private/local-directory-canary","attachments":[{"kind":"file","name":"report.txt","mime":"text/plain","size":123,"path":"/Users/private/attachment-path-canary","url":"file:///Users/private/attachment-url-canary"}]}`)
	runtime.messages = []OpenMausBotRuntimeMessage{
		{Payload: ordinaryPayload},
		{Payload: questionPayload},
		{Payload: specialPayload},
		{Payload: genericPayload},
	}

	page, err := service.ListConversationMessages(context.Background(), principal, botID, conversationID, "", 100)
	if err != nil || len(page.Items) != 4 {
		t.Fatalf("message page = %+v err=%v", page, err)
	}
	var ordinary map[string]json.RawMessage
	if err := json.Unmarshal(page.Items[0], &ordinary); err != nil {
		t.Fatal(err)
	}
	var ordinaryCard map[string]json.RawMessage
	if err := json.Unmarshal(ordinary["card"], &ordinaryCard); err != nil {
		t.Fatal(err)
	}
	if _, found := ordinary["rootSecret"]; found {
		t.Fatal("unknown top-level request-message field was forwarded")
	}
	if string(ordinary["text"]) != `"Run command?"` || string(ordinaryCard["requestId"]) != `"request_12345678"` ||
		string(ordinaryCard["requestType"]) != `"permission"` || string(ordinaryCard["tool"]) != `"Bash"` ||
		string(ordinaryCard["options"]) != `["Allow","Deny"]` {
		t.Fatalf("ordinary permission card was not preserved: %s", page.Items[0])
	}
	if _, found := ordinaryCard["morde_read_only"]; found {
		t.Fatalf("ordinary permission card was incorrectly marked read-only: %s", page.Items[0])
	}
	for key := range ordinaryCard {
		switch key {
		case "title", "subtitle", "options", "requestId", "requestType", "answered", "tool":
		default:
			t.Errorf("non-client card field %q was forwarded", key)
		}
	}
	request, err := service.GetConversationRequest(context.Background(), principal, botID, conversationID, "request_12345678")
	if err != nil || request.Kind != OpenMausBotRequestPermission || request.State != OpenMausBotRequestPending {
		t.Fatalf("GET request did not return the authoritative pending approval: %+v err=%v", request, err)
	}
	var question map[string]json.RawMessage
	if err := json.Unmarshal(page.Items[1], &question); err != nil {
		t.Fatal(err)
	}
	var questionCard map[string]json.RawMessage
	if err := json.Unmarshal(question["card"], &questionCard); err != nil {
		t.Fatal(err)
	}
	if string(question["text"]) != `"Choose a deployment target"` ||
		string(questionCard["requestId"]) != `"question_12345678"` || string(questionCard["requestType"]) != `"question"` ||
		string(questionCard["options"]) != `["staging","production"]` {
		t.Fatalf("ordinary question card was not preserved: %s", page.Items[1])
	}
	if _, found := questionCard["morde_read_only"]; found {
		t.Fatalf("ordinary question card was incorrectly marked read-only: %s", page.Items[1])
	}
	questionRequest, err := service.GetConversationRequest(context.Background(), principal, botID, conversationID, "question_12345678")
	if err != nil || questionRequest.Kind != OpenMausBotRequestQuestion || questionRequest.State != OpenMausBotRequestPending {
		t.Fatalf("GET request did not return the authoritative pending question: %+v err=%v", questionRequest, err)
	}
	var answeredMessage map[string]json.RawMessage
	if err := json.Unmarshal(ordinaryPayload, &answeredMessage); err != nil {
		t.Fatal(err)
	}
	var answeredCard map[string]any
	if err := json.Unmarshal(answeredMessage["card"], &answeredCard); err != nil {
		t.Fatal(err)
	}
	answeredCard["answered"] = "allow"
	answeredMessage["card"], err = json.Marshal(answeredCard)
	if err != nil {
		t.Fatal(err)
	}
	runtime.messages[0].Payload, err = json.Marshal(answeredMessage)
	if err != nil {
		t.Fatal(err)
	}
	settled, err := service.GetConversationRequest(context.Background(), principal, botID, conversationID, "request_12345678")
	if err != nil || settled.State != OpenMausBotRequestSettled || settled.Answered != "allow" {
		t.Fatalf("GET request state did not track the upstream answer: %+v err=%v", settled, err)
	}

	encodedSpecial := string(page.Items[2])
	if strings.Contains(encodedSpecial, "computerAsk") || strings.Contains(encodedSpecial, "private_card_secret") ||
		strings.Contains(encodedSpecial, "root_secret") || strings.Contains(encodedSpecial, "private/workspace") ||
		strings.Contains(encodedSpecial, "Do not expose this special payload") {
		t.Fatalf("special card content escaped its bounded projection: %s", encodedSpecial)
	}
	var special map[string]json.RawMessage
	if err := json.Unmarshal(page.Items[2], &special); err != nil {
		t.Fatal(err)
	}
	var specialCard map[string]json.RawMessage
	if err := json.Unmarshal(special["card"], &specialCard); err != nil {
		t.Fatal(err)
	}
	if string(specialCard["morde_read_only"]) != "true" {
		t.Fatalf("special request card is not marked read-only: %s", page.Items[2])
	}
	unsupported, err := service.GetConversationRequest(context.Background(), principal, botID, conversationID, "special_12345678")
	if err != nil || unsupported.State != OpenMausBotRequestReadOnly || unsupported.Kind != OpenMausBotRequestUnknown {
		t.Fatalf("GET request did not keep special card read-only: %+v err=%v", unsupported, err)
	}
	if _, err := service.RespondConversationRequest(context.Background(), principal, botID, conversationID, "special_12345678", "", "allow", ""); domain.CodeOf(err) != domain.CodeConflict || len(runtime.respondCalls) != 0 {
		t.Fatalf("special card response was not blocked before reaching upstream: calls=%d err=%v", len(runtime.respondCalls), err)
	}
	var generic map[string]json.RawMessage
	if err := json.Unmarshal(page.Items[3], &generic); err != nil {
		t.Fatal(err)
	}
	if len(generic) != 4 || string(generic["id"]) != `"message_32345678"` || string(generic["role"]) != `"bot"` ||
		string(generic["kind"]) != `"text"` || string(generic["text"]) != `"ordinary transcript"` {
		t.Fatalf("non-card transcript allowlist projection = %s", page.Items[3])
	}
	for _, canary := range []string{"upstream-send-canary", "private-extension-canary", "https://private.example.test", "/Users/private/", "file:///Users/private/", "report.txt", "localDirectory"} {
		if bytes.Contains(page.Items[3], []byte(canary)) {
			t.Fatalf("non-card transcript leaked sensitive attachment metadata %q: %s", canary, page.Items[3])
		}
	}
}
