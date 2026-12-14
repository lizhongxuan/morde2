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
	OpenMausBotRoutineModelCapabilityPrefix = "morde-routine-model-cap-v1."
	OpenMausBotRoutineModelCapabilityScope  = "chat.completions"
)

// OpenMausBotRoutineModelCapability grants model access for one persisted
// OpenMausBot routine run. The database stores a digest of the bearer only.
type OpenMausBotRoutineModelCapability struct {
	TurnID                string
	OwnerID               string
	BotID                 string
	RuntimeBotID          string
	RoutineID             string
	RoutineRunID          string
	RuntimeConversationID string
	RuntimeExecutionID    string
	Scope                 string
	ExpiresAt             time.Time
}

type OpenMausBotRoutineModelCapabilityStore interface {
	CreateOpenMausBotRoutineModelCapability(context.Context, OpenMausBotRoutineModelCapability, []byte) (OpenMausBotRoutineModelCapability, error)
	GetOpenMausBotRoutineModelCapability(context.Context, []byte) (OpenMausBotRoutineModelCapability, error)
	BindOpenMausBotRoutineModelExecution(context.Context, OpenMausBotRoutineModelCapability, string) (OpenMausBotRoutineModelCapability, error)
	RevokeOpenMausBotRoutineModelCapability(context.Context, []byte) error
}

type OpenMausBotRoutineModelCapabilityService struct {
	store OpenMausBotRoutineModelCapabilityStore
}

func NewOpenMausBotRoutineModelCapabilityService(store OpenMausBotRoutineModelCapabilityStore) (*OpenMausBotRoutineModelCapabilityService, error) {
	if store == nil {
		return nil, errors.New("openmausbot routine model capability store is required")
	}
	return &OpenMausBotRoutineModelCapabilityService{store: store}, nil
}

// Issue creates a short-lived bearer for one owner/Bot/routine-run/thread
// tuple. The caller must first verify the current runtime run and thread.
func (s *OpenMausBotRoutineModelCapabilityService) Issue(ctx context.Context, ownerID, botID, runtimeBotID, routineID, runID, runtimeConversationID string) (string, error) {
	if s == nil || s.store == nil || ctx == nil || !domain.ValidUserID(ownerID) || !domain.ValidBotProfileID(botID) ||
		!domain.ValidBotProfileID(runtimeBotID) || !validOpenMausBotRoutineID(routineID) || boundedOpenMausBotTaskID(runID, 128) == "" ||
		!validOpenMausBotThreadID(runtimeConversationID) {
		return "", errors.New("openmausbot routine model capability scope is invalid")
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return "", errors.New("openmausbot routine model capability could not be generated")
	}
	token := OpenMausBotRoutineModelCapabilityPrefix + base64.RawURLEncoding.EncodeToString(secret[:])
	digest := sha256.Sum256([]byte(token))
	requested := OpenMausBotRoutineModelCapability{
		OwnerID: ownerID, BotID: botID, RuntimeBotID: runtimeBotID, RoutineID: routineID,
		RoutineRunID: runID, RuntimeConversationID: runtimeConversationID, Scope: OpenMausBotRoutineModelCapabilityScope,
	}
	stored, err := s.store.CreateOpenMausBotRoutineModelCapability(ctx, requested, digest[:])
	if err != nil || !validOpenMausBotRoutineModelCapability(stored) ||
		stored.OwnerID != ownerID || stored.BotID != botID || stored.RuntimeBotID != runtimeBotID ||
		stored.RoutineID != routineID || stored.RoutineRunID != runID ||
		stored.RuntimeConversationID != runtimeConversationID || stored.RuntimeExecutionID != "" {
		return "", errors.New("openmausbot routine model capability could not be reserved")
	}
	return token, nil
}

func validOpenMausBotRoutineModelCapability(value OpenMausBotRoutineModelCapability) bool {
	return domain.ValidServiceInstanceID(value.TurnID) && domain.ValidUserID(value.OwnerID) &&
		domain.ValidBotProfileID(value.BotID) && domain.ValidBotProfileID(value.RuntimeBotID) &&
		validOpenMausBotRoutineID(value.RoutineID) && boundedOpenMausBotTaskID(value.RoutineRunID, 128) != "" &&
		validOpenMausBotThreadID(value.RuntimeConversationID) && value.Scope == OpenMausBotRoutineModelCapabilityScope &&
		value.ExpiresAt.After(time.Now()) &&
		(value.RuntimeExecutionID == "" || validOpenMausBotThreadID(value.RuntimeExecutionID))
}

func openMausBotRoutineModelCapabilityDigest(token string) ([]byte, bool) {
	if len(token) != len(OpenMausBotRoutineModelCapabilityPrefix)+43 ||
		!strings.HasPrefix(token, OpenMausBotRoutineModelCapabilityPrefix) {
		return nil, false
	}
	secret, err := base64.RawURLEncoding.DecodeString(token[len(OpenMausBotRoutineModelCapabilityPrefix):])
	if err != nil || len(secret) != 32 {
		return nil, false
	}
	digest := sha256.Sum256([]byte(token))
	return digest[:], true
}

// Verify returns only a live, non-revoked authorization. Store errors fail
// closed and are exposed as the same invalid-capability result.
func (s *OpenMausBotRoutineModelCapabilityService) Verify(ctx context.Context, token string) (OpenMausBotRoutineModelCapability, error) {
	digest, valid := openMausBotRoutineModelCapabilityDigest(token)
	if s == nil || s.store == nil || ctx == nil || !valid {
		return OpenMausBotRoutineModelCapability{}, errors.New("openmausbot routine model capability is invalid")
	}
	capability, err := s.store.GetOpenMausBotRoutineModelCapability(ctx, digest)
	if err != nil || !validOpenMausBotRoutineModelCapability(capability) {
		return OpenMausBotRoutineModelCapability{}, errors.New("openmausbot routine model capability is invalid")
	}
	return capability, nil
}

// Bind pins the capability to one runtime execution. Repeating the same bind
// is safe; rebinding it to a different execution fails closed.
func (s *OpenMausBotRoutineModelCapabilityService) Bind(ctx context.Context, token, runtimeExecutionID string) (OpenMausBotRoutineModelCapability, error) {
	if !validOpenMausBotThreadID(runtimeExecutionID) {
		return OpenMausBotRoutineModelCapability{}, errors.New("openmausbot routine model execution is invalid")
	}
	value, err := s.Verify(ctx, token)
	if err != nil {
		return OpenMausBotRoutineModelCapability{}, err
	}
	bound, err := s.store.BindOpenMausBotRoutineModelExecution(ctx, value, runtimeExecutionID)
	if err != nil || !validOpenMausBotRoutineModelCapability(bound) ||
		bound.TurnID != value.TurnID || bound.OwnerID != value.OwnerID || bound.BotID != value.BotID ||
		bound.RuntimeBotID != value.RuntimeBotID || bound.RoutineID != value.RoutineID ||
		bound.RoutineRunID != value.RoutineRunID || bound.RuntimeConversationID != value.RuntimeConversationID ||
		bound.RuntimeExecutionID != runtimeExecutionID || !bound.ExpiresAt.Equal(value.ExpiresAt) {
		return OpenMausBotRoutineModelCapability{}, errors.New("openmausbot routine model execution is unavailable")
	}
	return bound, nil
}

func (s *OpenMausBotRoutineModelCapabilityService) Revoke(ctx context.Context, token string) error {
	digest, valid := openMausBotRoutineModelCapabilityDigest(token)
	if s == nil || s.store == nil || ctx == nil || !valid {
		return errors.New("openmausbot routine model capability is invalid")
	}
	return s.store.RevokeOpenMausBotRoutineModelCapability(ctx, digest)
}
