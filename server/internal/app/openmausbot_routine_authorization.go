package app

import (
	"context"
	"crypto/sha256"
	"errors"

	"morde/server/internal/domain"
)

type OpenMausBotRoutineScope struct {
	OwnerID, RuntimeBotID, RoutineID, RunID, ThreadID string
}

type OpenMausBotRoutineAuthorityStore interface {
	OpenMausBotRoutineModelCapabilityStore
	ListOpenMausBots(context.Context, string) ([]OpenMausBot, error)
}

type OpenMausBotRoutineExecutionRuntime interface {
	CheckRoutineAdmission(context.Context, OpenMausBotRoutineScope, string) error
	ActiveRoutineExecution(context.Context, OpenMausBotRoutineScope, [32]byte) (string, error)
}

type OpenMausBotRoutineAuthority struct {
	store   OpenMausBotRoutineAuthorityStore
	runtime OpenMausBotRoutineExecutionRuntime
	tokens  *OpenMausBotRoutineModelCapabilityService
}

func NewOpenMausBotRoutineAuthority(store OpenMausBotRoutineAuthorityStore, runtime OpenMausBotRoutineExecutionRuntime) (*OpenMausBotRoutineAuthority, error) {
	tokens, err := NewOpenMausBotRoutineModelCapabilityService(store)
	if err != nil || runtime == nil {
		return nil, errors.New("routine authorization requires a store and runtime")
	}
	return &OpenMausBotRoutineAuthority{store: store, runtime: runtime, tokens: tokens}, nil
}

func (a *OpenMausBotRoutineAuthority) Authorize(ctx context.Context, scope OpenMausBotRoutineScope, bridge string) (string, error) {
	if a == nil || !domain.ValidUserID(scope.OwnerID) || !domain.ValidBotProfileID(scope.RuntimeBotID) ||
		!validOpenMausBotRoutineID(scope.RoutineID) || !validOpenMausBotRoutineID(scope.RunID) || !validOpenMausBotThreadID(scope.ThreadID) ||
		bridge == "" || a.runtime.CheckRoutineAdmission(ctx, scope, bridge) != nil {
		return "", errors.New("routine admission is unavailable")
	}
	bots, err := a.store.ListOpenMausBots(ctx, scope.OwnerID)
	if err != nil {
		return "", err
	}
	var botID string
	for _, bot := range bots {
		if bot.OwnerID == scope.OwnerID && bot.RuntimeID == scope.RuntimeBotID && bot.State == OpenMausBotActive {
			if botID != "" {
				return "", errors.New("routine bot identity is ambiguous")
			}
			botID = bot.ID
		}
	}
	return a.tokens.Issue(ctx, scope.OwnerID, botID, scope.RuntimeBotID, scope.RoutineID, scope.RunID, scope.ThreadID)
}

func (a *OpenMausBotRoutineAuthority) BindActive(ctx context.Context, token string) (OpenMausBotRoutineModelCapability, error) {
	if a == nil {
		return OpenMausBotRoutineModelCapability{}, errors.New("routine authorization unavailable")
	}
	value, err := a.tokens.Verify(ctx, token)
	if err != nil {
		return OpenMausBotRoutineModelCapability{}, err
	}
	scope := OpenMausBotRoutineScope{OwnerID: value.OwnerID, RuntimeBotID: value.RuntimeBotID,
		RoutineID: value.RoutineID, RunID: value.RoutineRunID, ThreadID: value.RuntimeConversationID}
	executionID, err := a.runtime.ActiveRoutineExecution(ctx, scope, sha256.Sum256([]byte(token)))
	if err != nil {
		return OpenMausBotRoutineModelCapability{}, err
	}
	return a.tokens.Bind(ctx, token, executionID)
}
