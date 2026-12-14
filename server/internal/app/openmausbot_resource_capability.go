package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"morde/server/internal/domain"
)

const (
	OpenMausBotResourceCapabilityPrefix = "morde-resource-cap-v1."
	OpenMausBotResourceCapabilityScope  = "resource.operation"
)

// OpenMausBotResourceCapability is a server-side binding for one dispatched
// message. The bearer is opaque; only its digest is persisted.
type OpenMausBotResourceCapability struct {
	ID                    string
	OwnerID               string
	BotID                 string
	RuntimeBotID          string
	ConversationID        string
	RuntimeConversationID string
	SendID                string
	ModelTurnID           string
	RuntimeMessageID      string
	RuntimeExecutionID    string
	Scope                 string
	ExpiresAt             time.Time
	RevokedAt             *time.Time
}

type OpenMausBotResourceCapabilityStore interface {
	CreateOpenMausBotResourceCapabilityForSend(context.Context, OpenMausBotResourceCapability, []byte, []byte) (OpenMausBotResourceCapability, error)
	CreateOpenMausBotResourceCapabilityForDispatch(context.Context, OpenMausBotResourceCapability, []byte, []byte, OpenMausBotMessageDispatchClaim) (OpenMausBotResourceCapability, error)
	GetOpenMausBotResourceCapability(context.Context, []byte) (OpenMausBotResourceCapability, error)
	RevokeOpenMausBotResourceCapabilityForSend(context.Context, string, string, string, string) error
}

type OpenMausBotResourceCapabilityService struct {
	store OpenMausBotResourceCapabilityStore
}

func NewOpenMausBotResourceCapabilityService(store OpenMausBotResourceCapabilityStore) (*OpenMausBotResourceCapabilityService, error) {
	if store == nil {
		return nil, errors.New("OpenMausBot resource capability store is required")
	}
	return &OpenMausBotResourceCapabilityService{store: store}, nil
}

// IssueForDispatch only issues a resource bearer for a valid claimed delivery.
// The store must atomically verify the current queue lease and active model turn.
func (s *OpenMausBotResourceCapabilityService) IssueForDispatch(ctx context.Context, claim OpenMausBotMessageDispatchClaim,
	modelCapabilityToken, runtimeBotID, runtimeConversationID string) (string, error) {
	d := claim.Delivery
	modelDigest, modelTokenValid := openMausBotCapabilityDigest(modelCapabilityToken)
	if s == nil || s.store == nil || ctx == nil || claim.ReconcileOnly || !d.Queued ||
		d.State != OpenMausBotMessageQueued || d.DispatchState != OpenMausBotMessageDispatchClaimed ||
		!validOpenMausBotDispatchLeaseToken(claim.LeaseToken) || !d.DispatchLeaseExpiresAt.After(time.Now()) ||
		!domain.ValidUserID(d.OwnerID) || !domain.ValidBotProfileID(d.BotID) || !domain.ValidBotProfileID(runtimeBotID) ||
		!domain.ValidConversationID(d.ConversationID) || !validOpenMausBotThreadID(runtimeConversationID) ||
		!modelTokenValid || !validOpenMausBotMessageSendID(d.SendID) ||
		d.SendID != openMausBotMessageSendID(d.OwnerID, d.BotID, d.ConversationID, d.ClientMessageID) {
		return "", errors.New("OpenMausBot resource dispatch claim is invalid")
	}
	requested := OpenMausBotResourceCapability{OwnerID: d.OwnerID, BotID: d.BotID, RuntimeBotID: runtimeBotID,
		ConversationID: d.ConversationID, RuntimeConversationID: runtimeConversationID, SendID: d.SendID,
		Scope: OpenMausBotResourceCapabilityScope}
	return s.issue(ctx, requested, modelDigest, &claim)
}

// IssueForSend is the immediate (non-queue) counterpart. The store must bind
// the supplied model bearer to the currently sending delivery atomically.
func (s *OpenMausBotResourceCapabilityService) IssueForSend(ctx context.Context, delivery OpenMausBotMessageDelivery,
	modelCapabilityToken, runtimeBotID, runtimeConversationID string) (string, error) {
	modelDigest, modelTokenValid := openMausBotCapabilityDigest(modelCapabilityToken)
	if s == nil || s.store == nil || ctx == nil || !modelTokenValid || delivery.Queued ||
		delivery.State != OpenMausBotMessageSending || delivery.DispatchState != OpenMausBotMessageDispatchDirect ||
		!domain.ValidUserID(delivery.OwnerID) || !domain.ValidBotProfileID(delivery.BotID) ||
		!domain.ValidBotProfileID(runtimeBotID) || !domain.ValidConversationID(delivery.ConversationID) ||
		!validOpenMausBotThreadID(runtimeConversationID) || !validOpenMausBotMessageSendID(delivery.SendID) ||
		delivery.SendID != openMausBotMessageSendID(delivery.OwnerID, delivery.BotID, delivery.ConversationID, delivery.ClientMessageID) {
		return "", errors.New("OpenMausBot resource send is invalid")
	}
	return s.issue(ctx, OpenMausBotResourceCapability{OwnerID: delivery.OwnerID, BotID: delivery.BotID,
		RuntimeBotID: runtimeBotID, ConversationID: delivery.ConversationID, RuntimeConversationID: runtimeConversationID,
		SendID: delivery.SendID, Scope: OpenMausBotResourceCapabilityScope}, modelDigest, nil)
}

func (s *OpenMausBotResourceCapabilityService) Verify(ctx context.Context, token string) (OpenMausBotResourceCapability, error) {
	digest, valid := openMausBotResourceCapabilityDigest(token)
	if s == nil || s.store == nil || ctx == nil || !valid {
		return OpenMausBotResourceCapability{}, errors.New("OpenMausBot resource capability is invalid")
	}
	value, err := s.store.GetOpenMausBotResourceCapability(ctx, digest)
	if err != nil || !validOpenMausBotResourceCapability(value) || value.RevokedAt != nil || !value.ExpiresAt.After(time.Now()) ||
		value.RuntimeMessageID == "" || value.RuntimeExecutionID == "" {
		return OpenMausBotResourceCapability{}, errors.New("OpenMausBot resource capability is invalid")
	}
	return value, nil
}

func (s *OpenMausBotResourceCapabilityService) issue(ctx context.Context, requested OpenMausBotResourceCapability,
	modelDigest []byte, claim *OpenMausBotMessageDispatchClaim) (string, error) {
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", errors.New("OpenMausBot resource capability could not be generated")
	}
	token := OpenMausBotResourceCapabilityPrefix + base64.RawURLEncoding.EncodeToString(secret[:])
	digest := sha256.Sum256([]byte(token))
	var stored OpenMausBotResourceCapability
	var err error
	if claim == nil {
		stored, err = s.store.CreateOpenMausBotResourceCapabilityForSend(ctx, requested, digest[:], modelDigest)
	} else {
		stored, err = s.store.CreateOpenMausBotResourceCapabilityForDispatch(ctx, requested, digest[:], modelDigest, *claim)
	}
	if err != nil || !validOpenMausBotResourceCapability(stored) || stored.OwnerID != requested.OwnerID ||
		stored.BotID != requested.BotID || stored.RuntimeBotID != requested.RuntimeBotID ||
		stored.ConversationID != requested.ConversationID || stored.RuntimeConversationID != requested.RuntimeConversationID ||
		stored.SendID != requested.SendID {
		return "", errors.New("OpenMausBot resource capability could not be reserved")
	}
	return token, nil
}

func (s *OpenMausBotResourceCapabilityService) RevokeSend(ctx context.Context, ownerID, botID, conversationID, sendID string) error {
	if s == nil || s.store == nil || ctx == nil || !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) ||
		!domain.ValidConversationID(conversationID) || !validOpenMausBotMessageSendID(sendID) {
		return errors.New("OpenMausBot resource capability scope is invalid")
	}
	return s.store.RevokeOpenMausBotResourceCapabilityForSend(ctx, ownerID, botID, conversationID, sendID)
}

func validOpenMausBotResourceCapability(value OpenMausBotResourceCapability) bool {
	return value.ID != "" && domain.ValidUserID(value.OwnerID) && domain.ValidBotProfileID(value.BotID) &&
		domain.ValidBotProfileID(value.RuntimeBotID) && domain.ValidConversationID(value.ConversationID) &&
		validOpenMausBotThreadID(value.RuntimeConversationID) && validOpenMausBotMessageSendID(value.SendID) &&
		value.Scope == OpenMausBotResourceCapabilityScope && !value.ExpiresAt.IsZero()
}

func openMausBotResourceCapabilityDigest(token string) ([]byte, bool) {
	if len(token) != len(OpenMausBotResourceCapabilityPrefix)+43 || !strings.HasPrefix(token, OpenMausBotResourceCapabilityPrefix) {
		return nil, false
	}
	secret, err := base64.RawURLEncoding.DecodeString(token[len(OpenMausBotResourceCapabilityPrefix):])
	if err != nil || len(secret) != 32 {
		return nil, false
	}
	digest := sha256.Sum256([]byte(token))
	return digest[:], true
}
