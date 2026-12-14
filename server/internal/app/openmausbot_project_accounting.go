package app

import (
	"context"
	"crypto/sha256"

	"morde/server/internal/domain"
	"morde/server/internal/domain/identity"
	"morde/server/internal/domain/project"
)

// OpenMausBotProjectThread is a server-side authorization snapshot, never a
// request body. The current binding is checked again for every new operation.
type OpenMausBotProjectThread struct {
	SpaceID, ProjectID, BotID, ConversationID string
	ActorID, MemberEpoch                      string
	ActorKind                                 identity.Kind
	InstanceID                                string
	Generation                                int64
	RuntimeBotID, RuntimeThreadID, ModelID    string
}

type OpenMausBotProjectCall struct {
	Thread        OpenMausBotProjectThread
	CallID        string
	BudgetVersion int64
}

type OpenMausBotProjectCallStore interface {
	ResolveOpenMausBotProjectThread(context.Context, identity.Principal, string, string, string) (OpenMausBotProjectThread, error)
	ReserveOpenMausBotProjectCall(context.Context, identity.Principal, OpenMausBotProjectThread, string, []byte, project.RateSnapshot, project.Usage) (OpenMausBotProjectCall, bool, error)
	CheckOpenMausBotProjectCall(context.Context, identity.Principal, OpenMausBotProjectCall) error
	SettleOpenMausBotProjectCall(context.Context, OpenMausBotProjectCall, *project.Usage) error
}

// OpenMausBotProjectAccounting does not send, create, or simulate upstream
// messages. It is intentionally separate from the mounted read-only service.
type OpenMausBotProjectAccounting struct {
	store OpenMausBotProjectCallStore
	rates ProjectBudgetRateProvider
}

func NewOpenMausBotProjectAccounting(store OpenMausBotProjectCallStore, rates ProjectBudgetRateProvider) (*OpenMausBotProjectAccounting, error) {
	if store == nil || rates == nil {
		return nil, domain.InvalidArgument("dependencies", "project accounting requires a store and rate provider")
	}
	return &OpenMausBotProjectAccounting{store: store, rates: rates}, nil
}

func (a *OpenMausBotProjectAccounting) Resolve(ctx context.Context, p identity.Principal, projectID, botID, conversationID string) (OpenMausBotProjectThread, error) {
	if err := validateProjectPrincipal(p); err != nil {
		return OpenMausBotProjectThread{}, err
	}
	return a.store.ResolveOpenMausBotProjectThread(ctx, p, projectID, botID, conversationID)
}

// Reserve binds the exact canonical provider request to one authorized
// speaker, model and generation. A replay returns the prior identity and MUST
// NOT dispatch again, including when the provider result is still unknown.
func (a *OpenMausBotProjectAccounting) Reserve(ctx context.Context, p identity.Principal, t OpenMausBotProjectThread, key string, request []byte, usage project.Usage) (OpenMausBotProjectCall, bool, error) {
	var empty OpenMausBotProjectCall
	if err := validateProjectPrincipal(p); err != nil {
		return empty, false, err
	}
	if t.ActorID != p.UserID || t.ActorKind != p.Kind || len(request) == 0 || !domain.ValidModelConnectionID(t.ModelID) {
		return empty, false, domain.NewError(domain.CodeForbidden, "project call identity missing")
	}
	if err := validateIdempotencyKey(key); err != nil {
		return empty, false, err
	}
	rate, err := a.rates.ProjectRateSnapshot(ctx, t.ModelID)
	if err != nil || rate.Validate() != nil || rate.ModelID != t.ModelID {
		return empty, false, domain.NewError(domain.CodeInvalidState, "project model rate unavailable")
	}
	digest := sha256.Sum256(request)
	return a.store.ReserveOpenMausBotProjectCall(ctx, p, t, key, digest[:], rate, usage)
}

// Check applies a live authorization fence. It does not itself dispatch.
func (a *OpenMausBotProjectAccounting) Check(ctx context.Context, p identity.Principal, call OpenMausBotProjectCall) error {
	if err := validateProjectPrincipal(p); err != nil {
		return err
	}
	return a.store.CheckOpenMausBotProjectCall(ctx, p, call)
}

// Settle is for a trusted provider receipt only, including after revocation.
// It cannot return content or authorize another call. A nil usage holds the
// reservation as unknown and blocks new project spending.
func (a *OpenMausBotProjectAccounting) Settle(ctx context.Context, call OpenMausBotProjectCall, usage *project.Usage) error {
	return a.store.SettleOpenMausBotProjectCall(ctx, call, usage)
}
