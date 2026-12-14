package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"morde/server/internal/domain"
)

const (
	OpenMausBotModelCapabilityPrefix = "morde-model-cap-v1."
	OpenMausBotModelCapabilityScope  = "chat.completions"
)

// OpenMausBotModelCapability is a database-backed authorization for one
// personal Bot send. It is not a user session or client credential.
type OpenMausBotModelCapability struct {
	TurnID                string
	RenewalGeneration     int64
	OwnerID               string
	BotID                 string
	RuntimeBotID          string
	ConversationID        string
	RuntimeConversationID string
	SendID                string
	RuntimeMessageID      string
	RuntimeExecutionID    string
	Scope                 string
	ExpiresAt             time.Time
}

type OpenMausBotModelCapabilityStore interface {
	CreateOpenMausBotModelCapability(context.Context, OpenMausBotModelCapability, []byte) (OpenMausBotModelCapability, error)
	CreateOpenMausBotModelCapabilityForDispatch(context.Context, OpenMausBotModelCapability, []byte, OpenMausBotMessageDispatchClaim) (OpenMausBotModelCapability, error)
	ConfirmOpenMausBotModelCapabilityBusy(context.Context, []byte, OpenMausBotMessageDelivery, string, time.Time) (OpenMausBotMessageDelivery, error)
	GetOpenMausBotModelCapability(context.Context, []byte) (OpenMausBotModelCapability, error)
	BindOpenMausBotModelExecution(context.Context, OpenMausBotModelCapability, string, string) (OpenMausBotModelCapability, error)
	RevokeOpenMausBotModelCapability(context.Context, []byte) error
	RevokeOpenMausBotModelSend(context.Context, string, string, string, string) error
}

type OpenMausBotModelCapabilityService struct {
	store OpenMausBotModelCapabilityStore
}

func NewOpenMausBotModelCapabilityService(store OpenMausBotModelCapabilityStore) (*OpenMausBotModelCapabilityService, error) {
	if store == nil {
		return nil, errors.New("OpenMausBot model capability store is required")
	}
	return &OpenMausBotModelCapabilityService{store: store}, nil
}

// Issue persists only a digest. An ambiguous send is never reissued a new
// bearer automatically, because the original may already be running upstream.
func (s *OpenMausBotModelCapabilityService) Issue(ctx context.Context, ownerID, botID, runtimeBotID, conversationID, runtimeConversationID, sendID string) (string, error) {
	if s == nil || s.store == nil || ctx == nil || !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) ||
		!domain.ValidBotProfileID(runtimeBotID) || !domain.ValidConversationID(conversationID) ||
		!validOpenMausBotThreadID(runtimeConversationID) || !validOpenMausBotMessageSendID(sendID) {
		return "", errors.New("OpenMausBot model capability scope is invalid")
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", errors.New("OpenMausBot model capability could not be generated")
	}
	token := OpenMausBotModelCapabilityPrefix + base64.RawURLEncoding.EncodeToString(secret[:])
	digest := sha256.Sum256([]byte(token))
	requested := OpenMausBotModelCapability{OwnerID: ownerID, BotID: botID, RuntimeBotID: runtimeBotID,
		ConversationID: conversationID, RuntimeConversationID: runtimeConversationID, SendID: sendID, Scope: OpenMausBotModelCapabilityScope}
	stored, err := s.store.CreateOpenMausBotModelCapability(ctx, requested, digest[:])
	if err != nil || !validOpenMausBotModelCapability(stored) || stored.OwnerID != ownerID || stored.BotID != botID ||
		stored.RuntimeBotID != runtimeBotID || stored.ConversationID != conversationID ||
		stored.RuntimeConversationID != runtimeConversationID || stored.SendID != sendID {
		return "", errors.New("OpenMausBot model capability could not be reserved")
	}
	return token, nil
}

// IssueForDispatch binds capability issuance to a live queue lease. The
// capability remains unusable until BeginOpenMausBotMessageDispatch changes
// the delivery to sending.
func (s *OpenMausBotModelCapabilityService) IssueForDispatch(ctx context.Context, claim OpenMausBotMessageDispatchClaim,
	runtimeBotID, runtimeConversationID string) (string, error) {
	delivery := claim.Delivery
	if s == nil || s.store == nil || ctx == nil || claim.ReconcileOnly || !delivery.Queued ||
		delivery.State != OpenMausBotMessageQueued || delivery.DispatchState != OpenMausBotMessageDispatchClaimed ||
		!validOpenMausBotDispatchLeaseToken(claim.LeaseToken) || !delivery.DispatchLeaseExpiresAt.After(time.Now()) ||
		!domain.ValidUserID(delivery.OwnerID) || !domain.ValidBotProfileID(delivery.BotID) ||
		!domain.ValidBotProfileID(runtimeBotID) || !domain.ValidConversationID(delivery.ConversationID) ||
		!validOpenMausBotThreadID(runtimeConversationID) || !validOpenMausBotMessageSendID(delivery.SendID) ||
		delivery.SendID != openMausBotMessageSendID(delivery.OwnerID, delivery.BotID, delivery.ConversationID, delivery.ClientMessageID) {
		return "", errors.New("OpenMausBot model dispatch claim is invalid")
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", errors.New("OpenMausBot model capability could not be generated")
	}
	token := OpenMausBotModelCapabilityPrefix + base64.RawURLEncoding.EncodeToString(secret[:])
	digest := sha256.Sum256([]byte(token))
	requested := OpenMausBotModelCapability{OwnerID: delivery.OwnerID, BotID: delivery.BotID, RuntimeBotID: runtimeBotID,
		ConversationID: delivery.ConversationID, RuntimeConversationID: runtimeConversationID, SendID: delivery.SendID,
		Scope: OpenMausBotModelCapabilityScope}
	stored, err := s.store.CreateOpenMausBotModelCapabilityForDispatch(ctx, requested, digest[:], claim)
	if err != nil {
		return "", err
	}
	if !validOpenMausBotModelCapability(stored) || stored.OwnerID != requested.OwnerID ||
		stored.BotID != requested.BotID || stored.RuntimeBotID != requested.RuntimeBotID ||
		stored.ConversationID != requested.ConversationID || stored.RuntimeConversationID != requested.RuntimeConversationID ||
		stored.SendID != requested.SendID || stored.RuntimeMessageID != "" || stored.RuntimeExecutionID != "" {
		return "", errors.New("OpenMausBot model dispatch capability could not be reserved")
	}
	return token, nil
}

// ConfirmBusy atomically revokes the current unbound turn and moves its
// delivery back to Morde's durable queue after an explicit runtime busy reply.
func (s *OpenMausBotModelCapabilityService) ConfirmBusy(ctx context.Context, token string,
	delivery OpenMausBotMessageDelivery, leaseToken string, nextDispatchAt time.Time) (OpenMausBotMessageDelivery, error) {
	digest, valid := openMausBotCapabilityDigest(token)
	if s == nil || s.store == nil || ctx == nil || !valid || nextDispatchAt.IsZero() ||
		!domain.ValidUserID(delivery.OwnerID) || !domain.ValidBotProfileID(delivery.BotID) ||
		!domain.ValidConversationID(delivery.ConversationID) || !validOpenMausBotClientMessageID(delivery.ClientMessageID) ||
		delivery.SendID != openMausBotMessageSendID(delivery.OwnerID, delivery.BotID, delivery.ConversationID, delivery.ClientMessageID) ||
		(leaseToken != "" && !validOpenMausBotDispatchLeaseToken(leaseToken)) {
		return OpenMausBotMessageDelivery{}, errors.New("OpenMausBot busy result is invalid")
	}
	return s.store.ConfirmOpenMausBotModelCapabilityBusy(ctx, digest, delivery, leaseToken, nextDispatchAt)
}

func validOpenMausBotDispatchLeaseToken(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

func validOpenMausBotMessageSendID(value string) bool {
	const prefix = "morde_"
	if len(value) != len(prefix)+sha256.Size*2 || !strings.HasPrefix(value, prefix) {
		return false
	}
	decoded, err := hex.DecodeString(value[len(prefix):])
	return err == nil && len(decoded) == sha256.Size
}

func validOpenMausBotModelCapability(value OpenMausBotModelCapability) bool {
	return domain.ValidServiceInstanceID(value.TurnID) && domain.ValidUserID(value.OwnerID) &&
		domain.ValidBotProfileID(value.BotID) && domain.ValidBotProfileID(value.RuntimeBotID) &&
		domain.ValidConversationID(value.ConversationID) && validOpenMausBotThreadID(value.RuntimeConversationID) &&
		validOpenMausBotMessageSendID(value.SendID) && value.Scope == OpenMausBotModelCapabilityScope &&
		value.ExpiresAt.After(time.Now()) &&
		((value.RuntimeMessageID == "" && value.RuntimeExecutionID == "") ||
			(validOpenMausBotThreadID(value.RuntimeMessageID) && validOpenMausBotThreadID(value.RuntimeExecutionID)))
}

func openMausBotCapabilityDigest(token string) ([]byte, bool) {
	if len(token) != len(OpenMausBotModelCapabilityPrefix)+43 || !strings.HasPrefix(token, OpenMausBotModelCapabilityPrefix) {
		return nil, false
	}
	secret, err := base64.RawURLEncoding.DecodeString(token[len(OpenMausBotModelCapabilityPrefix):])
	if err != nil || len(secret) != 32 {
		return nil, false
	}
	digest := sha256.Sum256([]byte(token))
	return digest[:], true
}

func (s *OpenMausBotModelCapabilityService) Verify(ctx context.Context, token string) (OpenMausBotModelCapability, error) {
	digest, valid := openMausBotCapabilityDigest(token)
	if s == nil || s.store == nil || ctx == nil || !valid {
		return OpenMausBotModelCapability{}, errors.New("OpenMausBot model capability is invalid")
	}
	capability, err := s.store.GetOpenMausBotModelCapability(ctx, digest)
	if err != nil || !validOpenMausBotModelCapability(capability) {
		return OpenMausBotModelCapability{}, errors.New("OpenMausBot model capability is invalid")
	}
	return capability, nil
}

// Bind pins the first independently verified upstream execution to this send.
// A new generation under the same send requires a new, explicitly authorized turn.
func (s *OpenMausBotModelCapabilityService) Bind(ctx context.Context, token, messageID, executionID string) (OpenMausBotModelCapability, error) {
	if !validOpenMausBotThreadID(messageID) || !validOpenMausBotThreadID(executionID) {
		return OpenMausBotModelCapability{}, errors.New("OpenMausBot model execution is invalid")
	}
	value, err := s.Verify(ctx, token)
	if err != nil {
		return OpenMausBotModelCapability{}, err
	}
	bound, err := s.store.BindOpenMausBotModelExecution(ctx, value, messageID, executionID)
	if err != nil || !validOpenMausBotModelCapability(bound) || bound.TurnID != value.TurnID ||
		bound.RuntimeMessageID != messageID || bound.RuntimeExecutionID != executionID {
		return OpenMausBotModelCapability{}, errors.New("OpenMausBot model execution is unavailable")
	}
	return bound, nil
}

func (s *OpenMausBotModelCapabilityService) Revoke(ctx context.Context, token string) error {
	digest, valid := openMausBotCapabilityDigest(token)
	if s == nil || s.store == nil || ctx == nil || !valid {
		return errors.New("OpenMausBot model capability is invalid")
	}
	return s.store.RevokeOpenMausBotModelCapability(ctx, digest)
}

// RevokeSend also fences issuance that races with stop, even if no bearer has
// yet been created for the reserved message.
func (s *OpenMausBotModelCapabilityService) RevokeSend(ctx context.Context, ownerID, botID, conversationID, sendID string) error {
	if s == nil || s.store == nil || ctx == nil || !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) ||
		!domain.ValidConversationID(conversationID) || !validOpenMausBotMessageSendID(sendID) {
		return errors.New("OpenMausBot model send is invalid")
	}
	return s.store.RevokeOpenMausBotModelSend(ctx, ownerID, botID, conversationID, sendID)
}
